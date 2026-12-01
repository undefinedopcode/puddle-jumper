package main

import (
	"testing"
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
