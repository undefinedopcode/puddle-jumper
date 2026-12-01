package main

import (
	"context"
	"strings"
	"sync"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// The server's actions: run from the palette (their result in the status
// bar), queuing the app's actions, asking a question; and another client
// asking this app to run one of its own.
func TestRexActions(t *testing.T) {
	srv := newRexServer(t,
		"rex.action{name = 'greet', title = 'Greet', category = 'Demo', run = function() return 'hello' end}",
		"rex.action{name = 'queue', title = 'Queue', category = 'Demo', run = function() rex.client.queue('client.tab.rename', {title = 'Queued'}) end}",
		"rex.action{name = 'ask', title = 'Ask', category = 'Demo', run = function()",
		"  local v = rex.ui.pick{title = 'Which?', items = {{id = 'a', title = 'Apple'}, {id = 'b', title = 'Banana', icon = 'star'}}}",
		"  rex.client.queue('client.clipboard.set', {text = 'picked ' .. tostring(v)})",
		"end}",
	)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	var mu sync.Mutex
	var copied, opened []string
	var notes []desktop.Notification
	pj.copyTo = func(s string) { mu.Lock(); copied = append(copied, s); mu.Unlock() }
	pj.browser = func(u string) error { mu.Lock(); opened = append(opened, u); mu.Unlock(); return nil }
	pj.notify = func(n desktop.Notification) { mu.Lock(); notes = append(notes, n); mu.Unlock() }
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachRex(srv.sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the keymap", func() bool { return len(w.tabs) == 1 && pj.rex[0].keymap.loaded && w.tabs[0].root.rexBlock != "" })
	s := pj.rex[0]
	pj.show(0)
	run := func(title string) {
		t.Helper()
		for _, e := range pj.palEntries() {
			if e.title == title {
				if e.category != "Demo" {
					t.Fatalf("%s's category %q", title, e.category)
				}
				e.run()
				return
			}
		}
		t.Fatalf("no %q in the palette", title)
	}

	run("Greet")
	pump(t, pj, "the result", func() bool { return pj.statusMsg == "Greet: hello" })

	run("Queue")
	pump(t, pj, "the queued rename", func() bool { return tabTitle(w.tabs[0]) == "Queued" })

	// A question: a pick, answered here.
	run("Ask")
	pump(t, pj, "the prompt", func() bool { return pj.prompt != nil })
	if p := pj.prompt; p.title != "Which?" || len(p.items) != 2 || p.items[1].icon != "star" {
		t.Fatalf("prompt %+v", p)
	}
	pj.promptView() // its icons load
	pj.dispatch(zp.TextChanged{ID: "rexprompt.query", Text: "ban"})
	if m := pj.prompt.matching(); len(m) != 1 || m[0] != 1 {
		t.Fatalf("filtered %v", m)
	}
	pj.dispatch(zp.Submit{ID: "rexprompt.query"}) // the first match
	pump(t, pj, "the answer's effect", func() bool { mu.Lock(); defer mu.Unlock(); return len(copied) == 1 })
	if copied[0] != "picked b" || pj.prompt != nil {
		t.Fatalf("copied %q", copied)
	}
	if !strings.HasPrefix(pj.statusMsg, "Copied to the clipboard by") {
		t.Fatalf("status %q", pj.statusMsg)
	}

	// Another client asks this one to run its actions.
	c, err := rex.Dial(context.Background(), clientEP(srv.sock), rex.Options{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	perform := func(action string, args rex.Object) error {
		done := make(chan error, 1)
		go func() {
			_, err := c.Call(context.Background(), "client.perform", rex.Object{"client_id": s.clientID, "action": action, "args": args})
			done <- err
		}()
		var err error
		pump(t, pj, action+" performed", func() bool {
			select {
			case err = <-done:
				return true
			default:
				return false
			}
		})
		return err
	}
	if err := perform("client.notify", rex.Object{"title": "Hi", "body": "there"}); err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0].Title, "Hi — ") || notes[0].Body != "there" {
		t.Fatalf("notes %+v", notes)
	}
	if err := perform("client.notify", rex.Object{"title": "Again"}); err == nil || !strings.Contains(err.Error(), "one a second") {
		t.Fatalf("a second notification at once: %v", err)
	}
	if err := perform("client.url.open", rex.Object{"url": "https://example.com/x"}); err != nil || len(opened) != 1 {
		t.Fatalf("url.open: %v, %q", err, opened)
	}
	if err := perform("client.url.open", rex.Object{"url": "ssh://example.com"}); err == nil {
		t.Fatal("an ssh link was opened")
	}
	if err := perform("client.tab.goto", rex.Object{"index": -1}); err != nil {
		t.Fatal(err)
	}
	if err := perform("client.no.such", nil); err == nil {
		t.Fatal("an unknown action ran")
	}
	if err := perform("client.colorscheme.set", rex.Object{"name": "no such scheme"}); err == nil {
		t.Fatal("an unknown scheme was set")
	}
}
