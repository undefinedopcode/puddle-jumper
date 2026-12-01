package main

import (
	"os"
	"path/filepath"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

func values(opts []zp.Option) []string {
	var out []string
	for _, o := range opts {
		out = append(out, o.Value)
	}
	return out
}

func TestDirSuggestions(t *testing.T) {
	d := home(t)
	for _, p := range []string{"src/zeropoint", "src/puddle", "Sync", ".config", "notes"} {
		if err := os.MkdirAll(filepath.Join(d, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(d, "src", "readme"), nil, 0o644)
	os.Symlink(filepath.Join(d, "notes"), filepath.Join(d, "src", "notes-link"))
	for text, want := range map[string]string{
		"~":       "[~/notes/ ~/src/ ~/Sync/]", // no hidden ones
		"~/s":     "[~/src/ ~/Sync/]",          // any case
		"~/.c":    "[~/.config/]",
		"~/src/":  "[~/src/notes-link/ ~/src/puddle/ ~/src/zeropoint/]", // folders and links to them, not files
		"~/src/z": "[~/src/zeropoint/]",
		d + "/sr": "[" + d + "/src/]",
		"src":     "[]", // a bare word
		"":        "[]",
		"~/nope/": "[]",
	} {
		got := values(dirSuggestions(text))
		if s := fmtList(got); s != want {
			t.Errorf("%q: %s, want %s", text, s, want)
		}
	}
}

func fmtList(s []string) string {
	out := "["
	for i, v := range s {
		if i > 0 {
			out += " "
		}
		out += v
	}
	return out + "]"
}

func TestHostSuggestions(t *testing.T) {
	d := home(t)
	os.MkdirAll(filepath.Join(d, ".ssh", "conf.d"), 0o700)
	os.WriteFile(filepath.Join(d, ".ssh", "config"), []byte("Host pallid-owl owl\n  User april\nHost *.lan\nInclude conf.d/*\n"), 0o600)
	os.WriteFile(filepath.Join(d, ".ssh", "conf.d", "work"), []byte("host brisk-drake\n"), 0o600)
	pj := testJumper(t)
	pj.settings.Servers = []SavedServer{{ID: "a", Kind: "tmux", Address: "april@quiet-moth"}, {ID: "b", Kind: "rex", Address: "http://x:1"}}
	if got := fmtList(values(pj.hostSuggestions(""))); got != "[april@quiet-moth pallid-owl owl brisk-drake]" {
		t.Fatalf("all: %s", got)
	}
	if got := fmtList(values(pj.hostSuggestions("OWL"))); got != "[pallid-owl owl]" {
		t.Fatalf("owl: %s", got)
	}
	if got := fmtList(values(pj.hostSuggestions("owl"))); got != "[pallid-owl]" {
		t.Fatalf("exactly one typed is left out: %s", got)
	}
	// Worked out again only when the text changes.
	var s suggester
	n := 0
	mk := func(string) []zp.Option { n++; return nil }
	s.get("a", mk)
	s.get("a", mk)
	s.get("b", mk)
	if n != 2 {
		t.Fatalf("made %d times", n)
	}
}
