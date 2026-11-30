package main

import (
	"path/filepath"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestCardMenu(t *testing.T) {
	d := home(t)
	t.Setenv("XDG_STATE_HOME", filepath.Join(d, "state"))
	pj := testJumper(t)
	a := pj.newSpace("A", "", "")
	for range 3 {
		if err := pj.newTab(""); err != nil {
			t.Fatal(err)
		}
	}
	b := pj.newSpace("B", "", "")
	t1, t2, t3 := a.tabs[0], a.tabs[1], a.tabs[2]
	pj.show(2)
	open := func(tb *tab) {
		if !pj.cardEvent(zp.Click{ID: tb.id + ".card", Button: zp.ButtonRight, X: 10, Y: 20}) || pj.cardMenuOpen == nil {
			t.Fatal("menu not opened")
		}
	}

	// Rename, kept in the session.
	open(t1)
	pj.cardEvent(zp.Click{ID: "cm.rename"})
	pj.cardEvent(zp.TextChanged{ID: "rename.text", Text: "  build  "})
	pj.cardEvent(zp.Submit{ID: "rename.text"})
	if t1.name != "build" || pj.renaming != nil || pj.session().Workspaces[0].Tabs[0].Title != "build" {
		t.Fatalf("rename: %q", t1.name)
	}

	// Move the shown tab to B: A shows the one before it.
	open(t3)
	pj.cardEvent(zp.Click{ID: "cm.move." + b.id})
	if len(a.tabs) != 2 || len(b.tabs) != 1 || b.tabs[0] != t3 || a.active != 1 {
		t.Fatalf("move: A %d (active %d), B %d", len(a.tabs), a.active, len(b.tabs))
	}

	// To a new workspace, from the dialog.
	open(t2)
	pj.cardEvent(zp.Click{ID: "cm.move.new"})
	pj.spaceEvent(zp.TextChanged{ID: "ws.name", Text: "C"})
	pj.spaceEvent(zp.Submit{ID: "ws.name"})
	c := pj.spaces[len(pj.spaces)-1]
	if c.name != "C" || len(c.tabs) != 1 || c.tabs[0] != t2 || pj.space() != c || len(a.tabs) != 1 {
		t.Fatalf("move to new: %q with %d tabs", c.name, len(c.tabs))
	}

	// Close Other Tabs.
	pj.switchTo(0)
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	open(t1)
	pj.cardEvent(zp.Click{ID: "cm.others"})
	if len(a.tabs) != 1 || a.tabs[0] != t1 {
		t.Fatalf("close others: %d left", len(a.tabs))
	}
	if pj.cardMenuOpen != nil {
		t.Fatal("menu still open")
	}
}

func TestZoom(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.newSpace("A", "", "")
	pj.settings.FontSize, pj.file.FontSize = 14, 14
	pj.command(cmdZoomIn)
	pj.command(cmdZoomIn)
	if pj.settings.FontSize != 15 {
		t.Fatalf("zoomed in to %v", pj.settings.FontSize)
	}
	s, _, err := loadSettings()
	if err != nil || s.FontSize != 15 {
		t.Fatalf("not saved: %v %v", s.FontSize, err)
	}
	for range 100 {
		pj.command(cmdZoomOut)
	}
	if pj.settings.FontSize != 8 {
		t.Fatalf("zoomed out to %v", pj.settings.FontSize)
	}
	pj.command(cmdZoomReset)
	if pj.settings.FontSize != defaultSettings().FontSize {
		t.Fatalf("reset to %v", pj.settings.FontSize)
	}
}

// A middle click on a card (or a strip tab: the same ID) closes its tab;
// Ctrl+Shift+Q is Quit.
func TestMiddleClickCloses(t *testing.T) {
	home(t)
	pj := testJumper(t)
	a := pj.newSpace("A", "", "")
	for range 2 {
		if err := pj.newTab(""); err != nil {
			t.Fatal(err)
		}
	}
	first := a.tabs[0]
	if !pj.cardEvent(zp.Click{ID: first.id + ".card", Button: zp.ButtonMiddle}) {
		t.Fatal("not the card's")
	}
	if len(a.tabs) != 1 || a.tabs[0] == first {
		t.Fatalf("tabs left %d", len(a.tabs))
	}
	if keysOf(cmdQuit) != "Ctrl+Shift+Q" {
		t.Fatalf("quit is %q", keysOf(cmdQuit))
	}
}
