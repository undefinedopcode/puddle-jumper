package main

import (
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestPalette(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	pj.newSpace("Kitchen", "", "")

	// Every word must match: title, category or keywords.
	es := pj.palEntries()
	keys := func(ms []palEntry) (out []string) {
		for _, m := range ms {
			out = append(out, m.key)
		}
		return
	}
	if ms := palMatches(es, "split right"); len(ms) != 1 || ms[0].key != cmdSplitRight || ms[0].keys != "Ctrl+Shift+E" {
		t.Fatalf("split right: %v", keys(ms))
	}
	if ms := palMatches(es, "font"); len(ms) < 4 { // zoom keywords and settings
		t.Fatalf("font: %v", keys(ms))
	}
	if ms := palMatches(es, "kitchen"); len(ms) != 1 {
		t.Fatalf("kitchen: %v", keys(ms))
	}

	// Typing, moving the selection, Enter (Activated) runs it and closes;
	// Ctrl+Enter (Submit) is for its shortcut (keybind_test.go).
	pj.command(cmdPalette)
	pj.paletteEvent(zp.TextChanged{ID: "palette.query", Text: "split"})
	pj.paletteEvent(zp.Selected{ID: "palette", Value: cmdSplitDown})
	pj.paletteEvent(zp.Activated{ID: "palette", Value: cmdSplitDown}) // Enter
	root := pj.current().root
	if pj.pal != nil || root.leaf() || !root.vertical {
		t.Fatal("Split Down didn't run")
	}

	// Enter with nothing selected runs the first match; Escape closes.
	pj.command(cmdPalette)
	pj.paletteEvent(zp.TextChanged{ID: "palette.query", Text: "go kitchen"})
	pj.paletteEvent(zp.Activated{ID: "palette"}) // Enter, none selected
	if pj.space().name != "Kitchen" {
		t.Fatalf("in %q", pj.space().name)
	}
	pj.command(cmdPalette)
	pj.paletteEvent(zp.Click{ID: "palette"})
	if pj.pal != nil {
		t.Fatal("not closed")
	}
}
