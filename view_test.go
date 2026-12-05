package main

import (
	"slices"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestChromeColours(t *testing.T) {
	for _, cs := range []zp.ColorScheme{
		{Name: "Ubuntu", Background: zp.Hex("#300a24"), Foreground: zp.Hex("#eeeeec")},
		{Name: "light", Background: zp.Hex("#fdf6e3"), Foreground: zp.Hex("#586e75")},
	} {
		c := chromeOf(&zp.DarkTheme, cs)
		if c.Titlebar != cs.Background || c.Window == cs.Background || c.Surface == c.Window {
			t.Errorf("%s: titlebar %v, window %v, surface %v", cs.Name, c.Titlebar, c.Window, c.Surface)
		}
		// Readable: text on a card nearly as the scheme has it, dim text
		// less so but at least 3:1.
		if r := c.Text.Contrast(c.Surface); r < min(7, 0.85*cs.Foreground.Contrast(cs.Background)) {
			t.Errorf("%s: text on a card %.1f:1", cs.Name, r)
		}
		if r := c.TextDim.Contrast(c.Window); r < 3 || r >= c.Text.Contrast(c.Window) {
			t.Errorf("%s: dim text %.1f:1", cs.Name, r)
		}
		if c.Accent != zp.DarkTheme.Accent {
			t.Errorf("%s: accent changed", cs.Name)
		}
	}
}

func TestSidebarCards(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.ct = pj.chrome()
	pj.newSpace("A", "", "")
	for range 2 {
		if err := pj.newTab(""); err != nil {
			t.Fatal(err)
		}
	}
	// Local tabs share every grouping's one group: no headers, just the
	// cards.
	for _, by := range []string{"", "kind", "host", "session"} {
		pj.settings.GroupBy = by
		if n := pj.nav(true); len(n.Sections) != 0 || len(n.Items) != 2 || n.Items[0].Row == nil {
			t.Fatalf("grouped by %q: %d sections, %d items", by, len(n.Sections), len(n.Items))
		}
	}
	pj.settings.Compact = true
	if n := pj.nav(true); len(n.Items) != 2 || n.Items[1].Row == nil {
		t.Fatalf("compact: %d", len(n.Items))
	}
	if w := pj.compactThumbW(); w < compactThumbMinW || w > compactThumbMaxW {
		t.Fatalf("thumbnail width %v", w)
	}
}

func TestTabStrip(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	for range 2 {
		if err := pj.newTab(""); err != nil {
			t.Fatal(err)
		}
	}
	if !pj.sidebarShown() {
		t.Fatal("the sidebar starts hidden")
	}
	pj.command(cmdToggleSidebar)
	if pj.sidebarShown() || pj.settings.TabLayout != "standard" {
		t.Fatal("not toggled")
	}
	pj.view() // builds with the strip
	if n := pj.nav(true); n.Items[0].Tab == nil || n.Items[0].Row != nil {
		t.Fatal("not drawn as tabs")
	}
	pj.winW = 800
	if w := pj.stripTabW(2); w != stripTabMax {
		t.Fatalf("two tabs: %v", w)
	}
	if w := pj.stripTabW(40); w != stripTabMin {
		t.Fatalf("forty tabs: %v", w)
	}
	pj.handle(zp.Click{ID: "strip.go." + pj.space().tabs[0].id})
	if pj.current() != pj.space().tabs[0] {
		t.Fatal("list didn't go to the tab")
	}
	// zeropoint's tabs: choosing one shows it, closing one closes it.
	tabs := pj.space().tabs
	pj.dispatch(zp.Selected{ID: "cards", Value: tabs[1].id})
	if pj.current() != tabs[1] {
		t.Fatal("choosing a tab didn't show it")
	}
	first, n := tabs[0], len(tabs)
	pj.dispatch(zp.Closed{ID: "cards", Value: first.id})
	if len(pj.space().tabs) != n-1 || slices.Contains(pj.space().tabs, first) {
		t.Fatal("closing a tab didn't")
	}
	pj.command(cmdToggleSidebar)
	if !pj.sidebarShown() {
		t.Fatal("not back")
	}
}

func TestProfileChrome(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	ubuntu := "Ubuntu"
	pj.settings.Profiles = append(pj.settings.Profiles, Profile{ID: "kb", Name: "Kitchenbox", Scheme: &ubuntu})
	pj.ct = pj.chrome()
	plain, own := &pane{profile: "p2"}, &pane{profile: "kb"}
	if pj.paneChrome(plain) != pj.ct {
		t.Fatal("a profile without a scheme of its own isn't in the chrome")
	}
	pt := pj.paneChrome(own)
	if pt == pj.ct || pt.Titlebar != zp.Hex("#300a24") {
		t.Fatalf("Kitchenbox's tab: %v", pt.Titlebar)
	}
	if pj.paneChrome(own) != pt {
		t.Fatal("not kept for the view")
	}
}

func TestMenuBar(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	items, runs := pj.menuBar()
	labels := ""
	for _, m := range items {
		labels += m.Label + " "
	}
	if labels != "&File &Edit &View &Workspace &Servers t&mux &Help " {
		t.Fatalf("menus %q", labels)
	}
	var find func(items []zp.MenuBarItem, id string) *zp.MenuBarItem
	find = func(items []zp.MenuBarItem, id string) *zp.MenuBarItem {
		for i := range items {
			if items[i].ID == id {
				return &items[i]
			}
			if it := find(items[i].Items, id); it != nil {
				return it
			}
		}
		return nil
	}
	for id := range runs {
		if find(items, id) == nil {
			t.Fatalf("%s runs but isn't in a menu", id)
		}
	}
	if it := find(items, "cmd."+cmdNewTab); it == nil || it.Shortcut != "Ctrl+Shift+T" {
		t.Fatalf("new tab %+v", it)
	}
	if it := find(items, "ws.close"); it == nil || !it.Disabled {
		t.Fatalf("close the only workspace %+v", it)
	}
	if it := find(items, "compact"); it == nil || it.Check != zp.MenuCheckBox || it.Checked {
		t.Fatalf("compact %+v", it)
	}
	_, pj.menuRuns = pj.menuBar()
	pj.menuEvent(zp.MenuChosen{ID: "cmd." + cmdNewTab})
	if n := len(pj.space().tabs); n != 2 {
		t.Fatalf("new tab from the menu: %d tabs", n)
	}
	_, pj.menuRuns = pj.menuBar()
	pj.menuEvent(zp.MenuChosen{ID: "compact"})
	if !pj.settings.Compact {
		t.Fatal("compact from the menu")
	}
}

// Dragging a card reorders the tabs: within its group, the others keeping
// their places, the shown tab staying shown.
func TestReorderTabs(t *testing.T) {
	home(t)
	pj := testJumper(t)
	w := pj.newSpace("A", "", "")
	for range 4 {
		if err := pj.newTab(""); err != nil {
			t.Fatal(err)
		}
	}
	a, b, c, d := w.tabs[0], w.tabs[1], w.tabs[2], w.tabs[3]
	pj.show(1) // b
	names := func() string {
		s := ""
		for _, t := range w.tabs {
			s += map[*tab]string{a: "a", b: "b", c: "c", d: "d"}[t]
		}
		return s
	}
	pj.tabsEvent(zp.Reordered{ID: "cards.items", Key: a.id, From: 0, To: 2})
	if names() != "bcad" || w.tabs[w.active] != b {
		t.Fatalf("order %s, shown %d", names(), w.active)
	}
	// The strip's tabs too.
	pj.tabsEvent(zp.Reordered{ID: "cards.tabs", Key: d.id, From: 3, To: 0})
	if names() != "dbca" || w.tabs[w.active] != b {
		t.Fatalf("strip: order %s, shown %d", names(), w.active)
	}

	// The sidebar's edge sizes it, in bounds; into the window's edge it
	// hides, keeping its width; a double click resets it.
	pj.tabsEvent(zp.Drag{ID: "sidebar.edge", Phase: zp.DragStart})
	pj.tabsEvent(zp.Drag{ID: "sidebar.edge", Phase: zp.DragMove, DX: 80})
	if pj.settings.SidebarWidth != 300 {
		t.Fatalf("width %v", pj.settings.SidebarWidth)
	}
	pj.tabsEvent(zp.Drag{ID: "sidebar.edge", Phase: zp.DragEnd, DX: 80})
	pj.tabsEvent(zp.Drag{ID: "sidebar.edge", Phase: zp.DragStart})
	pj.tabsEvent(zp.Drag{ID: "sidebar.edge", Phase: zp.DragMove, DX: -250})
	if pj.settings.SidebarWidth != 140 {
		t.Fatalf("narrowest %v", pj.settings.SidebarWidth)
	}
	pj.tabsEvent(zp.Drag{ID: "sidebar.edge", Phase: zp.DragEnd, DX: -250})
	if pj.sidebarShown() || pj.settings.SidebarWidth != 300 {
		t.Fatalf("shown %v, width %v", pj.sidebarShown(), pj.settings.SidebarWidth)
	}
	pj.toggleSidebar()
	pj.tabsEvent(zp.Click{ID: "sidebar.edge", Count: 2})
	if pj.settings.SidebarWidth != sidebarDefaultW {
		t.Fatalf("reset to %v", pj.settings.SidebarWidth)
	}
	// A double click on the strip's empty end opens a tab.
	pj.tabsEvent(zp.Click{ID: "cards.tabs", Count: 2})
	if len(w.tabs) != 5 {
		t.Fatalf("tabs %d", len(w.tabs))
	}
}

// The sidebar's filter: cards whose title or detail match, no dragging
// while it filters; Enter goes to the first and clears it; it doesn't
// narrow the tab strip.
func TestTabFilter(t *testing.T) {
	home(t)
	pj := testJumper(t)
	w := pj.newSpace("A", "", "")
	for range 3 {
		if err := pj.newTab(""); err != nil {
			t.Fatal(err)
		}
	}
	w.tabs[0].name, w.tabs[1].name, w.tabs[2].name = "build server", "editor", "logs on build box"
	pj.change(func(s *Settings) { s.TabLayout = "thumbnails" })
	pj.show(1)
	pj.tabsEvent(zp.Click{ID: "tabfilter.open"})
	pj.tabsEvent(zp.TextChanged{ID: "tabfilter", Text: "build"})
	n := pj.nav(false)
	if len(n.Items) != 2 || n.Items[0].ID != w.tabs[0].id || n.Items[1].ID != w.tabs[2].id || n.Reorderable {
		t.Fatalf("filtered: %+v", n.Items)
	}
	pj.change(func(s *Settings) { s.TabLayout = "standard" })
	if len(pj.nav(false).Items) != 3 {
		t.Fatal("the strip filtered")
	}
	pj.change(func(s *Settings) { s.TabLayout = "thumbnails" })
	pj.tabsEvent(zp.TextChanged{ID: "tabfilter", Text: "logs"})
	pj.tabsEvent(zp.Submit{ID: "tabfilter", Text: "logs"})
	if w.tabs[w.active] != w.tabs[2] || pj.tabFilter.Open || pj.tabFilter.Query != "" || len(pj.nav(false).Items) != 3 {
		t.Fatalf("enter: shown %d, filter %+v", w.active, pj.tabFilter)
	}
	// Its shortcut, from the tab strip: the sidebar, the filter open, the
	// keyboard in it.
	pj.change(func(s *Settings) { s.TabLayout = "standard" })
	pj.command(cmdFilterTabs)
	if !pj.sidebarShown() || !pj.tabFilter.Open || pj.focusTo != "tabfilter" || keysOf(cmdFilterTabs) != "Ctrl+Alt+F" {
		t.Fatalf("shortcut: sidebar %v, filter %+v, focus %q, keys %q", pj.sidebarShown(), pj.tabFilter, pj.focusTo, keysOf(cmdFilterTabs))
	}
}

// The style sheet is all understood, in light and dark themes: nothing
// in it (the solid menus, say) is skipped.
func TestStyleSheetUnderstood(t *testing.T) {
	ss := styleSheet(&Settings{PaneGap: 6})
	for i, th := range []*zp.Theme{&zp.DarkTheme, &zp.LightTheme} {
		if p := ss.Check(th); len(p) > 0 {
			t.Errorf("theme %d: %q", i, p)
		}
	}
}
