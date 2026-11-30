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
