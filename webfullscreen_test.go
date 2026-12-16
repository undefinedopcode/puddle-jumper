package main

import (
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestWebFullscreen(t *testing.T) {
	pj := webJumper(t)
	pj.openWebTab("https://e.com/a")
	tb := pj.current()
	p := tb.focus
	loaded(t, p)
	if pj.webFullView() != nil {
		t.Fatal("fullscreen before asked")
	}
	// The page asks: its pane goes over the window, which fills the screen.
	if !pj.webEvent(zp.WebFullscreen{ID: p.id, On: true}) || pj.full.pane != p || !pj.full.setFS {
		t.Fatalf("not fullscreen: %+v", pj.full)
	}
	if pj.webFullView() == nil || pj.view() == nil {
		t.Fatal("no fullscreen view")
	}
	// The page leaves: back as it was.
	pj.webEvent(zp.WebFullscreen{ID: p.id, On: false})
	if pj.full.pane != nil || pj.full.setFS || pj.webFullView() != nil {
		t.Fatalf("still fullscreen: %+v", pj.full)
	}
	// The window leaves fullscreen another way: the page is let go too.
	pj.webEvent(zp.WebFullscreen{ID: p.id, On: true})
	pj.webEvent(zp.WindowState{Fullscreen: true})
	pj.webEvent(zp.WindowState{Fullscreen: false})
	if pj.full.pane != nil || pj.full.setFS {
		t.Fatalf("window left, page didn't: %+v", pj.full)
	}
	// A window already fullscreen stays so when the page leaves.
	pj.webEvent(zp.WindowState{Fullscreen: true})
	pj.webEvent(zp.WebFullscreen{ID: p.id, On: true})
	if pj.full.setFS {
		t.Fatal("set a fullscreen window fullscreen")
	}
	// Its pane closed: over. (Another tab keeps the window.)
	pj.openWebTab("https://e.com/b")
	pj.closePane(tb, p)
	if pj.webFullView() != nil || pj.full.pane != nil {
		t.Fatal("closed pane still fullscreen")
	}
}
