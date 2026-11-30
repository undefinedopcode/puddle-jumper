package main

import (
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestProgramStatus(t *testing.T) {
	a, b := &pane{}, &pane{}
	tb := &tab{root: &pane{a: a, b: b}, focus: a}
	if tabStatus(tb) != nil {
		t.Fatal("status with no records")
	}
	a.setStatus(zp.TerminalStatus{Record: "build", State: zp.TermStatusWorking, Progress: 40})
	if r := tabStatus(tb); r == nil || statusLabel(r) != "Working 40%" {
		t.Fatalf("working: %+v", r)
	}
	// A program needing the user, in the other pane, comes first.
	b.setStatus(zp.TerminalStatus{State: zp.TermStatusBlocked, Kind: zp.TermNeedsPermission, App: "claude"})
	if r := tabStatus(tb); statusLabel(r) != "Needs approval" || statusColour(r, zp.Hex("#fff")) != zp.Hex("#e8a317") {
		t.Fatalf("blocked: %+v", r)
	}
	// Done shows until the user types there.
	b.setStatus(zp.TerminalStatus{State: zp.TermStatusDone})
	a.setStatus(zp.TerminalStatus{Record: "build", State: zp.TermStatusClear})
	if r := tabStatus(tb); statusLabel(r) != "Done" || !b.wantsTyping() {
		t.Fatalf("done: %+v", r)
	}
	b.markSeen()
	if r := tabStatus(tb); r != nil || b.wantsTyping() {
		t.Fatalf("seen: %+v", r)
	}
	// Clearing a record takes those under it.
	a.setStatus(zp.TerminalStatus{Record: "x", State: zp.TermStatusWorking})
	a.setStatus(zp.TerminalStatus{Record: "x/y", State: zp.TermStatusWorking})
	a.setStatus(zp.TerminalStatus{Record: "x", State: zp.TermStatusClear})
	if len(a.status) != 0 {
		t.Fatalf("left %d records", len(a.status))
	}
}

func TestInbox(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	a := pj.space()
	pj.newSpace("B", "", "")
	pj.switchTo(1)
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	if len(pj.inbox()) != 0 {
		t.Fatal("inbox not empty")
	}
	// Working doesn't need you; blocked does, wherever it is.
	a.tabs[0].focus.setStatus(zp.TerminalStatus{State: zp.TermStatusWorking})
	if len(pj.inbox()) != 0 {
		t.Fatal("working is in the inbox")
	}
	a.tabs[0].focus.setStatus(zp.TerminalStatus{State: zp.TermStatusBlocked, Kind: zp.TermNeedsAnswer})
	in := pj.inbox()
	if len(in) != 1 || in[0].tab != a.tabs[0] {
		t.Fatalf("inbox %+v", in)
	}
	pj.toolbarEvent(zp.Click{ID: "inbox." + a.tabs[0].id})
	if pj.space() != a || pj.current() != a.tabs[0] {
		t.Fatal("not taken to the tab")
	}
}
