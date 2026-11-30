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
