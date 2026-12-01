package main

import (
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// Focus moving to another pane gives it a new glow trigger; the first
// pane, and the focus coming back to where it was, don't.
func TestFocusGlow(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	tb := pj.current()
	first := tb.focus
	noteFocusMove(tb)
	if glowTrigger(first) != "" {
		t.Fatal("the first pane glowed")
	}
	if err := pj.split(false); err != nil {
		t.Fatal(err)
	}
	second := tb.focus
	noteFocusMove(tb)
	if second == first || glowTrigger(second) != "1" || glowTrigger(first) != "" {
		t.Fatalf("split: %q %q", glowTrigger(first), glowTrigger(second))
	}
	noteFocusMove(tb) // nothing moved (the window coming back, say)
	if glowTrigger(second) != "1" {
		t.Fatal("glowed again without a move")
	}
	tb.focus = first
	noteFocusMove(tb)
	if glowTrigger(first) != "1" || glowTrigger(second) != "1" {
		t.Fatalf("back: %q %q", glowTrigger(first), glowTrigger(second))
	}
}

// The effects settings: anything but subtle or off is full.
func TestEffectsSetting(t *testing.T) {
	s := defaultSettings()
	if s.Effects != "full" || !s.FollowReducedMotion {
		t.Fatal("defaults")
	}
	s.Effects = "dazzling"
	s.fix()
	if s.Effects != "full" {
		t.Fatal(s.Effects)
	}
}

// A bell: a glow round the pane if it's in the background, and round its
// tab's card if the tab isn't shown; none for the pane you're typing in.
func TestBellGlow(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	a := pj.current()
	if err := pj.split(false); err != nil {
		t.Fatal(err)
	}
	back, front := a.root.leaves()[0], a.focus
	pj.ringBell(a, front)
	if front.bellN != 0 || a.bellN != 0 {
		t.Fatal("the focused pane glowed")
	}
	pj.ringBell(a, back)
	if back.bellN != 1 || a.bellN != 0 {
		t.Fatalf("background pane %d, card %d", back.bellN, a.bellN)
	}
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	pj.ringBell(a, front) // its tab isn't shown now
	if front.bellN != 1 || a.bellN != 1 {
		t.Fatalf("hidden tab: pane %d, card %d", front.bellN, a.bellN)
	}
}

// A program starting to wait on you pulses its card and pane, once each
// time it starts.
func TestWaitPulse(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	tb := pj.current()
	p := tb.focus
	noteBlocked(tb)
	if tb.blockN != 0 {
		t.Fatal("pulsed with nothing waiting")
	}
	p.setStatus(zp.TerminalStatus{State: zp.TermStatusBlocked, App: "claude"})
	noteBlocked(tb)
	noteBlocked(tb)
	if tb.blockN != 1 || p.blockN != 1 {
		t.Fatalf("card %d pane %d", tb.blockN, p.blockN)
	}
	p.setStatus(zp.TerminalStatus{State: zp.TermStatusWorking, App: "claude"})
	noteBlocked(tb)
	p.setStatus(zp.TerminalStatus{State: zp.TermStatusBlocked, App: "claude"})
	noteBlocked(tb)
	if tb.blockN != 2 {
		t.Fatalf("again: %d", tb.blockN)
	}
}

// The new effects settings' defaults, and tabs crossfading only with
// effects on.
func TestPolishSettings(t *testing.T) {
	home(t)
	pj := testJumper(t)
	s := pj.settings
	if !s.DimInactive || s.DesatInactive || !s.CrossfadeTabs {
		t.Fatalf("defaults %v %v %v", s.DimInactive, s.DesatInactive, s.CrossfadeTabs)
	}
	if pj.crossfadeTabs() != 200*time.Millisecond {
		t.Fatal(pj.crossfadeTabs())
	}
	pj.settings.Effects = "off"
	if pj.crossfadeTabs() != 0 {
		t.Fatal("crossfades with effects off")
	}
	pj.settings.Effects, pj.settings.CrossfadeTabs = "full", false
	if pj.crossfadeTabs() != 0 {
		t.Fatal("crossfades when off")
	}
}
