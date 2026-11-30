package main

import (
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestTermMenu(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.cmd = []string{"sh", "-c", "i=0; while [ $i -lt 40 ]; do i=$((i+1)); echo out $i; done; printf 'P$ '; sleep 30"}
	pj.theme = &zp.DarkTheme
	pj.ct = pj.chrome()
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	tb := pj.current()
	p := tb.focus
	p.term.Resize(40, 10, 8, 16)
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(p.term.Text(), "P$") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	// A right click in the terminal opens it there; outside, it closes.
	if !pj.termMenuEvent(zp.Click{ID: p.id, Button: zp.ButtonRight, X: 30, Y: 40}) || pj.termMenuOpen == nil ||
		pj.termMenuOpen.x != 30 || pj.termMenuOpen.y != 40 {
		t.Fatalf("not opened: %+v", pj.termMenuOpen)
	}
	pj.view() // with the menu
	pj.termMenuEvent(zp.Dismiss{ID: p.id})
	if pj.termMenuOpen != nil {
		t.Fatal("not dismissed")
	}

	// Items run the pane's commands.
	pj.termMenuEvent(zp.Click{ID: p.id, Button: zp.ButtonRight})
	pj.termMenuEvent(zp.Click{ID: "tm.split-right"})
	if pj.termMenuOpen != nil || len(tb.root.leaves()) != 2 {
		t.Fatalf("split: menu %v, panes %d", pj.termMenuOpen, len(tb.root.leaves()))
	}
	pj.termMenuEvent(zp.Click{ID: p.id, Button: zp.ButtonRight})
	pj.termMenuEvent(zp.Click{ID: "tm.find"})
	if p.finding == nil {
		t.Fatal("find didn't open on the menu's pane")
	}

	// Clear Scrollback leaves the prompt.
	pj.termMenuEvent(zp.Click{ID: p.id, Button: zp.ButtonRight})
	pj.termMenuEvent(zp.Click{ID: "tm.clear"})
	deadline = time.Now().Add(3 * time.Second)
	for p.term.Text() != "P$" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := p.term.Text(); got != "P$" {
		t.Fatalf("after clearing %q", got)
	}
	if n := outputName(time.Date(2026, 12, 1, 9, 5, 7, 0, time.Local)); n != "puddlejumper-output-20261201-090507.txt" {
		t.Fatalf("name %q", n)
	}
}
