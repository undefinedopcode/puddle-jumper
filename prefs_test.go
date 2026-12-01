package main

import (
	"slices"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestArgs(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{`-t host`, []string{"-t", "host"}},
		{`  -o "Opt = 1"  x\ y ''`, []string{"-o", "Opt = 1", "x y", ""}},
		{`'it'\''s'`, []string{"it's"}},
	} {
		got := splitArgs(tc.in)
		if !slices.Equal(got, tc.want) {
			t.Errorf("split %q: %q, want %q", tc.in, got, tc.want)
		}
		if back := splitArgs(joinArgs(got)); !slices.Equal(back, got) {
			t.Errorf("join %q: %q splits to %q", got, joinArgs(got), back)
		}
	}
}

func TestChangeKeepsOverridesOut(t *testing.T) {
	home(t)
	file, _, _ := loadSettings()
	pj := &jumper{file: file, override: func(s *Settings) { s.Font = "From Flag" }}
	pj.settings = file.clone()
	pj.override(pj.settings)

	pj.change(func(s *Settings) { s.FontSize = 20 })
	if pj.settings.Font != "From Flag" || pj.settings.FontSize != 20 {
		t.Fatalf("in use %q %v", pj.settings.Font, pj.settings.FontSize)
	}
	pj.saveSettings()
	saved, _, _ := loadSettings()
	if saved.Font != "monospace" || saved.FontSize != 20 {
		t.Fatalf("saved %q %v: the flag's font leaked, or the size didn't", saved.Font, saved.FontSize)
	}
}

func TestProfileEvents(t *testing.T) {
	home(t)
	file, _, _ := loadSettings()
	pj := &jumper{file: file, settings: file.clone()}
	pj.openPrefs()
	def := file.DefaultProfile

	pj.prefsEvent(zp.Click{ID: "set.profile.add"})
	added := pj.prefs.profile
	if len(pj.file.Profiles) != 2 || added == def {
		t.Fatalf("add: %+v", pj.file.Profiles)
	}
	pj.prefsEvent(zp.TextChanged{ID: "set.p.shell", Text: "/usr/bin/ssh"})
	pj.prefsEvent(zp.TextChanged{ID: "set.p.args", Text: "host "}) // a space being typed
	if got := pj.argsText(*pj.file.profile(added)); got != "host " {
		t.Fatalf("args field shows %q", got)
	}
	pj.prefsEvent(zp.Selected{ID: "set.p.scheme", Value: "Nord"})
	pj.prefsEvent(zp.ValueChanged{ID: "set.p.size", Value: 16, Final: true})
	r := pj.settings.resolve(added)
	if !slices.Equal(r.command, []string{"/usr/bin/ssh", "host"}) || r.scheme != "Nord" || r.size != 16 {
		t.Fatalf("resolved %+v", r)
	}
	pj.prefsEvent(zp.ValueChanged{ID: "set.p.size", Value: 0, Final: true}) // back to Inherit
	pj.prefsEvent(zp.Selected{ID: "set.p.scheme", Value: ""})
	if p := pj.file.profile(added); p.FontSize != nil || p.Scheme != nil {
		t.Fatalf("inherit: %+v", p)
	}

	// Duplicates are deep copies.
	pj.prefsEvent(zp.Click{ID: "set.profile.copy"})
	cp := pj.prefs.profile
	pj.prefsEvent(zp.TextChanged{ID: "set.p.shell", Text: "/bin/zsh"})
	if *pj.file.profile(added).Shell != "/usr/bin/ssh" {
		t.Fatal("editing the copy changed the original")
	}

	// The default can't be deleted; another can, and becomes the default
	// when ticked.
	pj.prefs.profile = def
	pj.prefsEvent(zp.Click{ID: "set.profile.delete"})
	if pj.file.profileIndex(def) < 0 {
		t.Fatal("deleted the default")
	}
	pj.prefs.profile = cp
	pj.prefsEvent(zp.Toggled{ID: "set.p.default", On: true})
	if pj.file.DefaultProfile != cp {
		t.Fatal("not the default")
	}
	pj.prefs.profile = added
	pj.prefsEvent(zp.Click{ID: "set.profile.delete"})
	if pj.file.profileIndex(added) >= 0 || len(pj.file.Profiles) != 2 {
		t.Fatalf("delete: %+v", pj.file.Profiles)
	}
}

// Settings › search finds settings across the pages, by label,
// description and keyword; a reset puts the stored value back to its
// default, a page's every one on it.
func TestPrefsSearchAndReset(t *testing.T) {
	home(t)
	file, _, _ := loadSettings()
	pj := &jumper{file: file, settings: file.clone()}
	pj.openPrefs()
	find := func(q string) []string {
		var ids []string
		for _, s := range zp.SettingsMatches(q, pj.prefsPages(), pj.prefsSettings()) {
			ids = append(ids, s.ID)
		}
		return ids
	}
	for q, want := range map[string]string{
		"italic":       "set.italic",     // label, Appearance
		"older":        "set.bold",       // description
		"transparency": "set.opacity",    // keyword, Colours
		"caret":        "",               // nothing
		"blinking":     "set.blink",      // Terminal
		"restore":      "set.reopen",     // keyword, Tabs & Window
		"toasts":       "set.toasts",     // keyword
		"cursor shape": "set.shape",      // section and label
		"quiet":        "set.watchquiet", // a custom control's keyword
	} {
		got := find(q)
		if want == "" && len(got) != 0 || want != "" && !slices.Contains(got, want) {
			t.Errorf("%q: %v, want %s", q, got, want)
		}
	}

	d := defaultSettings()
	pj.prefsEvent(zp.Toggled{ID: "set.italic", On: !d.Italic})
	pj.prefsEvent(zp.ValueChanged{ID: "set.size", Value: 20})
	pj.prefsEvent(zp.ValueChanged{ID: "set.quietafter", Value: 99})
	pj.prefsEvent(zp.Click{ID: "set.italic.reset"})
	if pj.file.Italic != d.Italic || pj.file.FontSize != 20 {
		t.Fatalf("reset italic: %v %v", pj.file.Italic, pj.file.FontSize)
	}
	pj.prefsEvent(zp.Click{ID: "set.watchquiet.reset"}) // a custom control's
	if pj.file.QuietAfter != d.QuietAfter {
		t.Fatalf("reset silence: %v", pj.file.QuietAfter)
	}
	pj.prefsEvent(zp.Toggled{ID: "set.italic", On: !d.Italic})
	pj.prefsEvent(zp.Selected{ID: "set.page", Value: "appearance"})
	pj.prefsEvent(zp.Click{ID: "set.resetpage"})
	if pj.file.Italic != d.Italic || pj.file.FontSize != d.FontSize {
		t.Fatalf("reset page: %v %v", pj.file.Italic, pj.file.FontSize)
	}

	pj.prefsEvent(zp.Selected{ID: "set.page", Value: "terminal"})
	pj.prefsEvent(zp.TextChanged{ID: "set.search", Text: "scheme"})
	pj.prefsEvent(zp.Click{ID: "set.goto.colours"})
	if pj.prefs.st.Page != "colours" || pj.prefs.st.Query != "" {
		t.Fatalf("goto: %+v", pj.prefs.st)
	}
	pj.prefsEvent(zp.ShortcutPressed{ID: "set.find"})
	if pj.focusTo != "set.search" {
		t.Fatalf("find: focus %q", pj.focusTo)
	}
}
