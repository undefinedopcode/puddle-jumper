package main

import (
	"slices"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

// Ctrl+? opens the cheat sheet: every shortcut, named, by group.
func TestShortcutCheatSheet(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	if keysOf(cmdShortcuts) != "Ctrl+Shift+?" {
		t.Fatalf("keys %q", keysOf(cmdShortcuts))
	}
	pj.command(cmdShortcuts)
	if !pj.keys.open {
		t.Fatal("not open")
	}
	help := pj.keyHelp()
	named := map[string]bool{}
	for _, h := range help {
		if h.Label == "" || h.Group == "" {
			t.Fatalf("unnamed: %+v", h)
		}
		named[h.Label] = true
	}
	if len(help) != len(shortcuts) {
		for _, s := range shortcuts {
			if !slices.ContainsFunc(help, func(h zp.ShortcutHelp) bool { return h.Key == s.Key && h.Mods == s.Mods }) {
				t.Errorf("not listed: %s", s.ID)
			}
		}
		t.Fatalf("%d of %d shortcuts listed", len(help), len(shortcuts))
	}
	for _, want := range []string{"Filter Tabs", "New Tab", "Keyboard Shortcuts", "Go to the pane on the left", "Zoom In", "Undo close"} {
		if !named[want] {
			t.Errorf("no %q", want)
		}
	}
	if help[0].Group != "Tab" || !slices.IsSortedFunc(help, func(a, b zp.ShortcutHelp) int { return groupRank(a.Group) - groupRank(b.Group) }) {
		t.Fatalf("groups out of order: %v", help[0])
	}
	pj.dispatch(zp.TextChanged{ID: "keys.search", Text: "pane"})
	if pj.keys.query != "pane" {
		t.Fatal("search")
	}
	pj.view()
	pj.dispatch(zp.Click{ID: "keys", Button: zp.ButtonLeft}) // Escape, or the backdrop
	if pj.keys.open {
		t.Fatal("not closed")
	}
	pj.command(cmdShortcuts)
	if !pj.keys.open || pj.keys.query != "" {
		t.Fatal("reopened with the last search")
	}
}

// The tab filter's tip: shown once there are four tabs, until it's
// dismissed or the filter's used; remembered.
func TestFilterTip(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	pj.change(func(s *Settings) { s.TabLayout = "thumbnails" })
	for range 3 {
		if err := pj.newTab(""); err != nil {
			t.Fatal(err)
		}
	}
	if pj.filterTipDue() {
		t.Fatal("due with three tabs")
	}
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	if !pj.filterTipDue() {
		t.Fatal("not due with four")
	}
	pj.view()
	pj.command(cmdShortcuts)
	if pj.filterTipDue() {
		t.Fatal("due under the cheat sheet")
	}
	pj.keys.open = false
	pj.dispatch(zp.Click{ID: "tip." + tipFilter + ".done", Button: zp.ButtonLeft})
	if pj.filterTipDue() || !slices.Contains(pj.file.SeenTips, tipFilter) {
		t.Fatal("Got it didn't put it away")
	}
	// Using the filter puts it away too.
	pj.change(func(s *Settings) { s.SeenTips = nil })
	if !pj.filterTipDue() {
		t.Fatal("not back")
	}
	pj.tabsEvent(zp.Click{ID: "tabfilter.open"})
	pj.tabsEvent(zp.Click{ID: "tabfilter.clear"})
	pj.tabFilter.Open = false
	if pj.filterTipDue() || !pj.tipSeen(tipFilter) {
		t.Fatal("using the filter didn't put it away")
	}
}
