package main

import (
	"context"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// A Rex session as tabs: made, split, a window added, changes made by
// another client followed, panes and windows closed, detached (the
// session staying) and attached again, then ended.
func TestRexSession(t *testing.T) {
	ep := rexTestServer(t)
	pj := testJumper(t)
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	other, err := rex.Dial(context.Background(), ep, rex.Options{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	sessions := func() int {
		r, err := other.Call(context.Background(), "session.list", nil)
		if err != nil {
			t.Fatal(err)
		}
		l, _ := r["sessions"].([]any)
		return len(l)
	}

	if err := pj.attachRex(ep.Socket, ""); err != nil {
		t.Fatal(err)
	}
	s := pj.rex[0]
	pump(t, pj, "the first window", func() bool { return len(w.tabs) == 1 && w.tabs[0].root != nil })
	one := w.tabs[0]
	if one.name != "" {
		t.Fatalf("the server's label %q kept", one.name)
	}
	p := one.root
	if !p.inRex || p.rexBlock == "" || p.term == nil || one.remote != remoteSession(s) || protocolIcon(p) != iconRex {
		t.Fatalf("pane %+v", p)
	}
	screen := &zp.TermScreen{}
	run(p.term, "echo he''llo-rex")
	screenHas(t, p.term, screen, "hello-rex")

	// A split side by side: the new pane focused.
	s.split(p, true)
	pump(t, pj, "the split", func() bool { return len(one.root.leaves()) == 2 })
	if one.root.vertical || one.root.a != p || one.focus != one.root.b {
		t.Fatalf("split: vertical %v, focus %v", one.root.vertical, one.focus == one.root.b)
	}
	if r := one.root.ratio; r < 0.45 || r > 0.55 {
		t.Fatalf("ratio %v", r)
	}

	// A new window: a tab, made the server's active one and shown.
	s.newWindow()
	pump(t, pj, "the second window", func() bool { return len(w.tabs) == 2 && w.active == 1 })
	two := w.tabs[1]

	// Another client renames a window and focuses the first.
	other.Call(context.Background(), "session.attach", rex.Object{"session_id": s.id})
	other.Call(context.Background(), "session.set_window_label", rex.Object{"session_id": s.id, "window_id": two.rexWindow, "label": "renamed"})
	pump(t, pj, "the rename", func() bool { return two.name == "renamed" })
	other.Call(context.Background(), "session.focus_window", rex.Object{"session_id": s.id, "window_id": one.rexWindow})
	pump(t, pj, "the first window shown", func() bool { return w.active == 0 })

	// Closing a pane, then a window (not the last).
	s.closePane(one, one.root.b)
	pump(t, pj, "the pane closed", func() bool { return len(one.root.leaves()) == 1 })
	s.closeTab(two)
	pump(t, pj, "the window closed", func() bool { return len(w.tabs) == 1 })

	// The last asks; Detach leaves it running.
	s.closeTab(one)
	if pj.rexClosing != one {
		t.Fatal("not asked")
	}
	pj.rexCloseEvent(zp.Click{ID: "rexclose.detach"})
	if len(w.tabs) != 0 || len(pj.rex) != 0 {
		t.Fatalf("tabs %d, sessions %d", len(w.tabs), len(pj.rex))
	}
	if sessions() != 1 {
		t.Fatal("the session went with the detach")
	}

	// Attached again, its window comes back, with its output.
	if err := pj.attachRex(ep.Socket, s.id); err != nil {
		t.Fatal(err)
	}
	s = pj.rex[0]
	pump(t, pj, "the window again", func() bool { return len(w.tabs) == 1 && w.tabs[0].root != nil })
	screenHas(t, w.tabs[0].root.term, screen, "hello-rex")

	// End Session ends it on the server.
	s.closeTab(w.tabs[0])
	pj.rexCloseEvent(zp.Click{ID: "rexclose.end"})
	pump(t, pj, "the session ended", func() bool { return len(w.tabs) == 0 && len(pj.rex) == 0 })
	if n := sessions(); n != 0 {
		t.Fatalf("%d sessions left", n)
	}
}

// A session whose last program exits ends.
func TestRexSessionExit(t *testing.T) {
	ep := rexTestServer(t)
	pj := testJumper(t)
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachRex(ep.Socket, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the window", func() bool { return len(w.tabs) == 1 && w.tabs[0].root != nil })
	run(w.tabs[0].root.term, "sleep 0.5; exit")
	pump(t, pj, "the session ended", func() bool { return len(w.tabs) == 0 && len(pj.rex) == 0 })
}
