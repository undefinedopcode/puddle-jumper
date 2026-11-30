package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/schemes"
)

// Colour schemes of your own, as PuddleJumper keeps them: the editor
// (Settings → Colours → Edit…) saves your copy, a built-in or someone
// else's scheme being copied first; and Ghostty themes and Konsole
// schemes dropped on the gallery (or named by path) are imported. Both
// are written as Konsole schemes to the app's own scheme folder, which
// is searched first.

type schemeDraft struct {
	from string         // the scheme it began as
	name string         // what it's saved as
	cs   zp.ColorScheme // as edited
	open string         // the colour well with its picker open
}

// ownSchemeDir is where the app's own schemes are written.
func ownSchemeDir() string { return schemeDirs()[0] }

// ownScheme says whether a scheme is one of the user's own (editable in
// place).
func ownScheme(name string) bool {
	_, err := os.Stat(filepath.Join(ownSchemeDir(), name+".colorscheme"))
	return err == nil
}

// saveScheme writes cs as the user's scheme called name, and forgets
// what was read of it before.
func saveScheme(name string, cs zp.ColorScheme) error {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/\\") || name == "System" {
		return fmt.Errorf("%q can't be a scheme's name", name)
	}
	cs.Name = name
	var b bytes.Buffer
	if err := schemes.WriteKonsole(&b, cs); err != nil {
		return err
	}
	if err := os.MkdirAll(ownSchemeDir(), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(ownSchemeDir(), name+".colorscheme"), b.Bytes(), 0o644); err != nil {
		return err
	}
	schemeCache.Lock()
	delete(schemeCache.m, name)
	schemeCache.Unlock()
	return nil
}

// importScheme reads a Ghostty theme or Konsole scheme and saves it as
// one of the user's; it returns the name it took (the file's).
func importScheme(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	name := strings.TrimSuffix(filepath.Base(path), ".colorscheme")
	cs, err := schemes.Parse(b, name)
	if err != nil {
		return "", fmt.Errorf("%s isn't a Ghostty theme or a Konsole scheme: %w", filepath.Base(path), err)
	}
	if _, builtin := schemes.Named(name); builtin || name == "System" {
		name += " (imported)" // a built-in one would hide it
	}
	return name, saveScheme(name, cs)
}

// editScheme opens the editor on a scheme: your own in place, others as
// a copy.
func (pj *jumper) editScheme(name string) {
	cs, _ := lookupScheme(name, pj.theme)
	save := name
	if !ownScheme(name) {
		save = name + " (mine)"
	}
	pj.schemeEdit = &schemeDraft{from: name, name: save, cs: cs}
}

// schemeColour is a role's colour in a draft, by its well's key.
func schemeColour(cs *zp.ColorScheme, key string) *zp.Color {
	switch key {
	case "bg":
		return &cs.Background
	case "fg":
		return &cs.Foreground
	}
	if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < 16 {
		return &cs.Palette[i]
	}
	return nil
}

var paletteNames = [8]string{"Black", "Red", "Green", "Yellow", "Blue", "Magenta", "Cyan", "White"}

func (pj *jumper) schemeEditor() *zp.El {
	t := pj.theme
	d := pj.schemeEdit
	if d == nil {
		d = &schemeDraft{}
	}
	well := func(key, tip string) *zp.El {
		c := schemeColour(&d.cs, key)
		return zp.ColorWell(t, "se.c."+key, *c, d.open == key, d.cs.Palette[:]...).Tooltip(tip)
	}
	labelled := func(label string, e *zp.El) *zp.El {
		return zp.Col(e, zp.Text(label).Size(t.FontSize-2).Fg(t.TextDim)).Gap(3).Align(zp.Center)
	}
	rows := zp.Col().Gap(10)
	for row, kind := range []string{"Normal", "Bright"} {
		r := zp.Row(zp.Text(kind).Fg(t.TextDim).W(zp.Px(56))).Gap(8).Align(zp.Center)
		for i := range 8 {
			r.Kids(well(strconv.Itoa(row*8+i), kind+" "+strings.ToLower(paletteNames[i])))
		}
		rows.Kids(r)
	}
	preview := d.cs.WithMinContrast(pj.settings.MinContrast)
	preview.Name = d.name
	note := "Saved as one of your schemes."
	if d.from != "" && !ownScheme(d.from) {
		note = d.from + " isn't yours: it's saved as a copy."
	}
	body := zp.Col(
		zp.Text("Edit Colour Scheme").Bold().Size(t.FontSize+2),
		zp.Row(
			zp.Col(
				pj.field("Name", "", zp.TextInput(t, "se.name", d.name).W(zp.Px(220))),
				zp.Row(labelled("Background", well("bg", "Background")), labelled("Text", well("fg", "Text"))).
					Gap(18).Margin(4, 0, 10, 0), // (Konsole's format keeps no cursor colour)
				rows,
			).Gap(6).Grow(1),
			zp.SchemeCard(t, "se.preview", preview, false).W(zp.Px(200)).Shrink(0),
		).Gap(20),
		zp.Text(note).Size(t.FontSize-1).Fg(t.TextDim),
		zp.Row(zp.Spacer(), zp.Button(t, "se.cancel", "Cancel"), zp.PrimaryButton(t, "se.save", "Save and Use")).Gap(8),
	).Gap(12).W(zp.Px(700))
	return zp.Modal(t, "se", pj.schemeEdit != nil, body)
}

// schemeEditEvent handles the editor's events; it reports whether ev
// was one.
func (pj *jumper) schemeEditEvent(ev zp.Event) bool {
	d := pj.schemeEdit
	if d == nil {
		return false
	}
	switch e := ev.(type) {
	case zp.TextChanged:
		if e.ID != "se.name" {
			return false
		}
		d.name = e.Text
	case zp.ColorChanged:
		key, ok := strings.CutPrefix(e.ID, "se.c.")
		if !ok {
			return false
		}
		if c := schemeColour(&d.cs, key); c != nil {
			*c = e.Color
		}
	case zp.Dismiss:
		if !strings.HasPrefix(e.ID, "se.c.") {
			return false
		}
		d.open = ""
	case zp.Click:
		switch {
		case strings.HasPrefix(e.ID, "se.c."):
			key := strings.TrimPrefix(e.ID, "se.c.")
			if d.open == key {
				key = ""
			}
			d.open = key
		case e.ID == "se.cancel" || e.ID == "se":
			pj.schemeEdit = nil
		case e.ID == "se.save":
			if err := saveScheme(d.name, d.cs); err != nil {
				pj.reportErr(err)
				return true
			}
			name := strings.TrimSpace(d.name)
			pj.schemeEdit = nil
			pj.prefs.gallery = nil
			pj.change(func(s *Settings) { s.Scheme = name })
		default:
			return false
		}
	default:
		return false
	}
	return true
}
