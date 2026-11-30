package main

import (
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
	// Local tabs share every grouping's one group: no headers.
	for _, by := range []string{"", "kind", "host", "session"} {
		pj.settings.GroupBy = by
		if n := len(pj.sidebarCards()); n != 2 {
			t.Fatalf("grouped by %q: %d elements, want the 2 cards", by, n)
		}
	}
	pj.settings.Compact = true
	if n := len(pj.sidebarCards()); n != 2 {
		t.Fatalf("compact: %d", n)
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
	pj.command(cmdToggleSidebar)
	if !pj.sidebarShown() {
		t.Fatal("not back")
	}
}
