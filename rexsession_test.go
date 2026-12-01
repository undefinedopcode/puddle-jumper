package main

import (
	"context"
	"testing"
	"time"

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
	pj.theme = &zp.DarkTheme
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

	// Dragging the divider moves the server's; the split keeps its pane
	// (its ID) through the views that follow.
	split := one.root
	if _, err := other.Call(context.Background(), "session.attach", rex.Object{"session_id": s.id}); err != nil {
		t.Fatal(err)
	}
	pj.handle(zp.SplitChanged{ID: split.id, Ratio: 0.3})
	pump(t, pj, "the server's ratio", func() bool { return serverRatio(t, other, s.id, one.rexWindow) == float64(float32(0.3)) })
	s.fetchView()
	pump(t, pj, "a view", func() bool { return !s.viewing })
	if one.root != split || split.ratio != 0.3 {
		t.Fatalf("split replaced (%v), ratio %v", one.root != split, split.ratio)
	}

	// A new window: a tab, made the server's active one and shown.
	s.newWindow()
	pump(t, pj, "the second window", func() bool { return len(w.tabs) == 2 && w.active == 1 })
	two := w.tabs[1]

	// Another client renames a window and focuses the first.
	other.Call(context.Background(), "session.set_window_label", rex.Object{"session_id": s.id, "window_id": two.rexWindow, "label": "renamed"})
	pump(t, pj, "the rename", func() bool { return two.name == "renamed" })
	other.Call(context.Background(), "session.focus_window", rex.Object{"session_id": s.id, "window_id": one.rexWindow})
	pump(t, pj, "the first window shown", func() bool { return w.active == 0 })

	// Focus from elsewhere switches to the tab's workspace.
	elsewhere := &workspace{id: "w2", name: "Elsewhere"}
	pj.spaces = append(pj.spaces, elsewhere)
	pj.switchTo(1)
	other.Call(context.Background(), "session.focus_window", rex.Object{"session_id": s.id, "window_id": two.rexWindow})
	pump(t, pj, "the workspace switched", func() bool { return pj.cur == 0 && w.active == 1 })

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

// serverRatio is the ratio of a window's top split, as the server has it.
func serverRatio(t *testing.T, c *rex.Conn, session, window string) float64 {
	v, err := c.Call(context.Background(), "session.view", rex.Object{"session_id": session})
	if err != nil {
		t.Fatal(err)
	}
	ws, _ := v["windows"].([]any)
	for _, wv := range ws {
		w, _ := wv.(map[string]any)
		if w["window_id"] != window {
			continue
		}
		sp, _ := tiledLayout(w)["split"].(map[string]any)
		r, _ := sp["ratio"].(float64)
		return float64(float32(r))
	}
	return 0
}

// Zoom, float (moved by its title bar), dock, swap, move a pane to
// another window, undo a close, and move a window to another session.
func TestRexPanes(t *testing.T) {
	ep := rexTestServer(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachRex(ep.Socket, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the window", func() bool { return len(w.tabs) == 1 && w.tabs[0].root != nil })
	s := pj.rex[0]
	one := w.tabs[0]
	rw := s.windows[one.rexWindow]
	a := one.root
	s.split(a, true)
	pump(t, pj, "the split", func() bool { return len(one.root.leaves()) == 2 })
	b := one.root.leaves()[1]
	pj.dispatch(zp.Sized{ID: one.id + ".area", W: 1000, H: 600}) // as the view reports it
	if rw.area != [2]float32{1000, 600} {
		t.Fatalf("area %v", rw.area)
	}
	draws := func() { pj.view() }

	// Zoomed: the window shows it alone; then put back.
	pj.focus(one, a)
	pj.command(cmdZoomPane)
	pump(t, pj, "the zoom", func() bool { return rw.zoom == a })
	draws()
	pj.command(cmdZoomPane)
	pump(t, pj, "the unzoom", func() bool { return rw.zoom == nil })

	// Floated: over the window, still found in the tab; its title bar
	// moves it, on the server too.
	pj.focus(one, b)
	pj.command(cmdFloatPane)
	pump(t, pj, "the float", func() bool { return len(rw.floats) == 1 && b.rexLayer != "" })
	if one.root.find(b.id) == nil || !one.root.layers || rw.tiled != a {
		t.Fatalf("float: found %v, layers %v", one.root.find(b.id) != nil, one.root.layers)
	}
	draws()
	f := rw.floats[0]
	was := f.bounds
	pj.dispatch(zp.Drag{ID: b.id + ".float-move", Phase: zp.DragStart})
	pj.dispatch(zp.Drag{ID: b.id + ".float-move", Phase: zp.DragMove, DX: -50, DY: 30})
	pj.dispatch(zp.Drag{ID: b.id + ".float-move", Phase: zp.DragEnd, DX: -100, DY: 60})
	// Kept in the window: a pane as tall as it can't go down.
	want := [4]float32{was[0] - 0.1, min(was[1]+0.1, 1-was[3]), was[2], was[3]}
	if f.bounds != want {
		t.Fatalf("bounds %v, want %v", f.bounds, want)
	}
	f.moved = time.Time{} // the server's from now on
	pump(t, pj, "the server's bounds", func() bool {
		s.fetchView()
		return len(rw.floats) == 1 && near(rw.floats[0].bounds, want)
	})

	// Docked back beside a.
	pj.focus(one, b)
	pj.command(cmdFloatPane)
	pump(t, pj, "the dock", func() bool { return len(rw.floats) == 0 && len(one.root.leaves()) == 2 && !one.root.layers })

	// Swapped.
	pj.focus(one, a)
	pj.command(cmdSwapPane)
	pump(t, pj, "the swap", func() bool { return one.root.leaves()[0] == b })

	// Moved into a new window.
	s.newWindow()
	pump(t, pj, "the second window", func() bool { return len(w.tabs) == 2 && w.tabs[1].root != nil })
	two := w.tabs[1]
	pj.show(0)
	pj.focus(one, a)
	pj.command("rex.move." + two.rexWindow)
	pump(t, pj, "the move", func() bool { return len(two.root.leaves()) == 2 && len(one.root.leaves()) == 1 })

	// Closed, then brought back.
	if pj.undoable() != nil {
		t.Fatal("undo offered before a close")
	}
	s.closePane(two, a)
	pump(t, pj, "the close", func() bool { return len(two.root.leaves()) == 1 })
	if pj.undoable() != s {
		t.Fatal("no undo")
	}
	pj.command(cmdUndoClose)
	pump(t, pj, "the undo", func() bool { return len(two.root.leaves()) == 2 })

	// Moved to another session (not attached here): it's attached to, and
	// the window shown there.
	other, err := rex.Dial(context.Background(), ep, rex.Options{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	r, err := other.Call(context.Background(), "session.create", rex.Object{"label": "elsewhere",
		"initial_windows": []any{rex.Object{"layout": rexShell()}}})
	if err != nil {
		t.Fatal(err)
	}
	to, _ := r["session_id"].(string)
	moved := two.rexWindow
	s.transferWindow(two, to)
	pump(t, pj, "the window in the other session", func() bool {
		cur := pj.current()
		return len(pj.rex) == 2 && cur != nil && cur.rexWindow == moved && rexOf(cur) == pj.rex[1]
	})
	if len(s.windows) != 1 || len(pj.rex[1].windows) != 2 {
		t.Fatalf("windows %d here, %d there", len(s.windows), len(pj.rex[1].windows))
	}
}

func near(a, b [4]float32) bool {
	for i := range a {
		if d := a[i] - b[i]; d > 0.001 || d < -0.001 {
			return false
		}
	}
	return true
}
