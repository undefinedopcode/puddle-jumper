package main

import (
	"context"
	"strings"
	"sync"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Another client takes a block and sizes it: the pane follows, showing
// that size; typing takes it back. A program's clipboard writes go on
// the clipboard while the app's in use, small ones at once and large ones
// read in chunks.
func TestRexOwners(t *testing.T) {
	srv := newRexServer(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	var mu sync.Mutex
	var copied []string
	pj.copyTo = func(s string) { mu.Lock(); copied = append(copied, s); mu.Unlock() }
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachRex(srv.sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the window", func() bool { return len(w.tabs) == 1 && w.tabs[0].root != nil && w.tabs[0].root.rexBlock != "" })
	s := pj.rex[0]
	p := w.tabs[0].root
	block := p.rexBlock
	// A new session's block is no one's: asked for, it's this client's.
	pump(t, pj, "owning the block", func() bool { return s.owners[block] == s.clientID && s.clientID != "" })

	// Another client takes it and sizes it.
	c, err := rex.Dial(context.Background(), clientEP(srv.sock), rex.Options{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()
	if _, err := c.Call(ctx, "session.attach", rex.Object{"session_id": s.id}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call(ctx, "session.own_block", rex.Object{"session_id": s.id, "block_ids": []any{block}, "mode": "take"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Call(ctx, "com.superlogical.terminal.resize", rex.Object{"session_id": s.id, "block_id": block,
		"args": rex.Object{"columns": 50, "rows": 10, "width": 500, "height": 200}}); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "following", func() bool { return s.following(block) && p.rexScreen == [2]int{50, 10} })
	if n := s.followNote(p); n != "Following another client · 50×10" {
		t.Fatalf("note %q", n)
	}
	pj.show(0)
	pj.view()

	// Typing takes it back.
	pj.dispatch(zp.TerminalTyped{ID: p.id})
	pump(t, pj, "taken back", func() bool { return !s.following(block) })

	// Clipboard writes, while the app's in use.
	pj.winFocused = true
	run(p.term, `printf '\033]52;c;%s\007' "$(printf hello | base64)"`)
	big := strings.Repeat("x", 70000)
	run(p.term, `printf '\033]52;c;%s\007' "$(head -c 70000 /dev/zero | tr '\0' x | base64 | tr -d '\n')"`)
	pump(t, pj, "the clipboard writes", func() bool { mu.Lock(); defer mu.Unlock(); return len(copied) == 2 })
	if copied[0] != "hello" || copied[1] != big {
		t.Fatalf("copied %q, and %d bytes", copied[0], len(copied[1]))
	}
	// Not in use: left alone.
	pj.winFocused = false
	run(p.term, `printf '\033]52;c;%s\007' "$(printf nope | base64)"; echo do''ne`)
	screenHas(t, p.term, &zp.TermScreen{}, "done")
	pump(t, pj, "the write's event", func() bool { return true })
	if len(copied) != 2 {
		t.Fatalf("copied while not in use: %q", copied[2:])
	}
}
