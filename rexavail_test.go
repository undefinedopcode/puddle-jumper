package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

func TestBlockDownText(t *testing.T) {
	for _, c := range []struct {
		a             map[string]any
		title, detail string
		starting      bool
	}{
		{map[string]any{"state": "unavailable", "reason": "plugin_failed", "message": "the plugin failed to start"}, "The plugin failed to start", "log says why", false},
		{map[string]any{"state": "unavailable", "reason": "plugin_crashed", "message": "the plugin crashed", "retry_at": "2027-01-01T00:00:00Z"}, "The plugin crashed", "try it again shortly", false},
		{map[string]any{"state": "unavailable", "reason": "creator_missing", "message": "é\nmore"}, "É", "comes back", false},
		{map[string]any{"state": "starting", "reason": "plugin_starting", "message": "the plugin is starting"}, "The plugin is starting", "", true},
		{map[string]any{}, "This block is unavailable", "", false},
	} {
		s := &rexSession{pj: &jumper{posts: make(chan func(), 4)}}
		s.setAvailability("b", c.a)
		d := s.down["b"]
		title, detail := d.text()
		if title != c.title || !strings.Contains(detail, c.detail) || (c.detail == "") != (detail == "") || d.starting() != c.starting {
			t.Errorf("%v: %q %q %v", c.a, title, detail, d.starting())
		}
		if s.downNow("b") != nil {
			t.Error("said at once")
		}
		d.since = time.Now().Add(-time.Second)
		s.setAvailability("b", c.a) // told again, by a view: as long as before
		if s.downNow("b") == nil {
			t.Error("not said")
		}
		if s.setAvailability("b", nil); s.downNow("b") != nil {
			t.Error("said of a block that's back")
		}
	}
}

// A plugin's block: drawn, its pane saying why while its plugin is down,
// and drawn again when it's back, also in a pane first opened meanwhile.
func TestRexPluginBlock(t *testing.T) {
	const note = `local T = rex.block_type{ name = "demo.note.page", title = "Note" }
function T:draw(f) f:print(1, 1, "drawn ", f.width, "x", f.height) end`
	ep, dir := rexTestServerWith(t, map[string]string{"init.lua": `rex.plugin{name="note",module="note"}`, "note.lua": note})
	pj := testJumper(t)
	pj.posts = make(chan func(), 256)
	pj.theme = &zp.DarkTheme
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	attach := func(id string, panes int) *rexSession {
		t.Helper()
		if err := pj.attachRex(ep.Socket, id); err != nil {
			t.Fatal(err)
		}
		s := pj.rex[0]
		pump(t, pj, "the window", func() bool { return len(w.tabs) == 1 && w.tabs[0].root != nil && len(w.tabs[0].root.leaves()) == panes })
		return s
	}
	s := attach("", 1)
	if !s.conn.Has(rex.RevAvailability) {
		t.Skip("this atlantis has no plugins")
	}
	made := false
	for end := time.Now().Add(5 * time.Second); !made; time.Sleep(50 * time.Millisecond) { // the plugin starts
		_, err := s.conn.Call(context.Background(), "session.new_split", rex.Object{"session_id": s.id, "anchor_id": w.tabs[0].root.rexBlock,
			"direction": "horizontal", "side": "after", "layout": rex.Object{"block": rex.Object{"flavor": "demo.note.page"}}})
		if made = err == nil; !made && time.Now().After(end) {
			t.Skipf("this atlantis runs no plugins: %v", err)
		}
	}
	pump(t, pj, "the block's pane", func() bool { return len(w.tabs[0].root.leaves()) == 2 })
	p := w.tabs[0].root.b
	block := p.rexBlock
	reload := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "note.lua"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("atlantis", "-S", ep.Socket, "config", "reload").CombinedOutput(); err != nil {
			t.Fatalf("reload: %v %s", err, out)
		}
	}
	shows := func(text string) {
		t.Helper()
		screen := &zp.TermScreen{}
		pump(t, pj, text, func() bool { p.term.Update(screen); return strings.Contains(rowText(screen, 0), text) })
	}
	down := func() {
		t.Helper()
		pump(t, pj, "the note", func() bool { d := s.downNow(block); return d != nil && d.reason == "plugin_failed" })
	}
	p.term.Resize(40, 9, 8, 16)
	shows("drawn 40x9")

	reload(`error("no good")`)
	down()
	reload(note)
	shows("drawn 40x9")
	pump(t, pj, "the note gone", func() bool { return s.down[block] == nil })

	// Attached to while it's down: its stream is refused until it's back.
	reload(`error("no good")`)
	down()
	id := s.id
	s.detach()
	s = attach(id, 2)
	p = w.tabs[0].root.b
	p.term.Resize(50, 7, 8, 16)
	down()
	if st := s.streams[block]; st.Opened() != 0 || st.Err() != nil {
		t.Fatalf("its stream: opened %d, %v", st.Opened(), st.Err())
	}
	reload(note)
	shows("drawn 50x7")
	pump(t, pj, "the note gone", func() bool { return s.down[block] == nil })
}

func rowText(s *zp.TermScreen, y int) string {
	var b strings.Builder
	if y < s.Rows {
		for _, c := range s.Row(y) {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}
