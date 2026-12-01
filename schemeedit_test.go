package main

import (
	"os"
	"path/filepath"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestSchemeImportAndEdit(t *testing.T) {
	d := home(t)
	t.Setenv("XDG_DATA_HOME", filepath.Join(d, "data"))
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme

	// A Ghostty theme, imported: listed, found, and in use.
	theme := filepath.Join(d, "Harbour")
	os.WriteFile(theme, []byte("background = #102030\nforeground = #e0e0e0\npalette = 1=#cc3333\n"), 0o644)
	pj.importSchemes([]string{theme})
	if pj.file.Scheme != "Harbour" {
		t.Fatalf("scheme %q after import", pj.file.Scheme)
	}
	cs, ok := lookupScheme("Harbour", pj.theme)
	if !ok || cs.Background != zp.Hex("#102030") || cs.Palette[1] != zp.Hex("#cc3333") {
		t.Fatalf("imported: %v %+v", ok, cs.Background)
	}
	if !ownScheme("Harbour") {
		t.Fatal("not one of ours")
	}
	// A built-in one's name doesn't hide it.
	os.WriteFile(filepath.Join(d, "Dracula"), []byte("background = #000000\nforeground = #ffffff\n"), 0o644)
	if name, err := importScheme(filepath.Join(d, "Dracula")); err != nil || name != "Dracula (imported)" {
		t.Fatalf("clash: %q %v", name, err)
	}

	// Editing our own saves in place; a built-in one is copied.
	pj.editScheme("Harbour")
	if pj.schemeEdit.name != "Harbour" {
		t.Fatalf("own scheme saved as %q", pj.schemeEdit.name)
	}
	pj.schemeEditEvent(zp.ColorChanged{ID: "se.c.bg", Color: zp.Hex("#203040"), Final: true})
	pj.schemeEditEvent(zp.Click{ID: "se.save"})
	if cs, _ := lookupScheme("Harbour", pj.theme); cs.Background != zp.Hex("#203040") || pj.schemeEdit != nil {
		t.Fatalf("edit not saved: %v", cs.Background)
	}
	pj.editScheme("Dracula")
	if pj.schemeEdit.name != "Dracula (mine)" {
		t.Fatalf("built-in saved as %q", pj.schemeEdit.name)
	}
	pj.schemeEditEvent(zp.Click{ID: "se.save"})
	if pj.file.Scheme != "Dracula (mine)" || !ownScheme("Dracula (mine)") {
		t.Fatalf("copy: %q", pj.file.Scheme)
	}
	pj.newSpace("A", "", "")
	pj.openPrefs()
	pj.prefs.st.Page = "colours"
	pj.editScheme("Harbour")
	pj.view() // the editor and the gallery build
}
