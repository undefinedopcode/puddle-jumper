package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestKeySpellings(t *testing.T) {
	for _, c := range []struct {
		key, unshifted zp.Key
		mods           zp.Mods
		want           []string
	}{
		{'t', 't', zp.ModCtrl, []string{"ctrl+t"}},
		{'T', 't', zp.ModCtrl | zp.ModShift, []string{"ctrl+shift+t"}},
		{'{', '[', zp.ModShift, []string{"shift+{", "shift+["}},
		{0xff0d, 0xff0d, 0, []string{"enter"}},
		{0xfe20, 0xff09, zp.ModShift, []string{"shift+tab"}},
		{0xff55, 0xff55, zp.ModCtrl | zp.ModAlt, []string{"ctrl+alt+pageup"}},
		{0xffc2, 0xffc2, zp.ModSuper, []string{"cmd+f5"}},
		{' ', ' ', 0, []string{"space"}},
		{0xffe1, 0xffe1, 0, nil}, // Shift alone
	} {
		if got := spellings(c.key, c.unshifted, c.mods); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%#x %v: %q, want %q", c.key, c.mods, got, c.want)
		}
	}
	if s := spell(zp.Shortcut{Key: zp.KeyPageDown, Mods: zp.ModCtrl | zp.ModShift}); s != "ctrl+shift+pagedown" {
		t.Errorf("spell %q", s)
	}
	if d := keyDisplay([]string{"ctrl+shift+t", "g", "ctrl++"}); d != "Ctrl+Shift+T G Ctrl++" {
		t.Errorf("display %q", d)
	}
}

func TestKeyEvent(t *testing.T) {
	e := keyEvent(zp.KeyPressed{Key: 'N', Unshifted: 'n', Text: "N", Mods: zp.ModShift})
	if e["key"] != "key_n" || e["mods"] != "shift" || e["text"] != "N" || e["consumed_mods"] != "shift" || e["unshifted_codepoint"] != int('n') {
		t.Errorf("shift+n %v", e)
	}
	e = keyEvent(zp.KeyPressed{Key: 'n', Text: "\x0e", Mods: zp.ModCtrl, Repeat: true})
	if e["key"] != "key_n" || e["mods"] != "ctrl" || e["text"] != "" || e["action"] != "repeat" {
		t.Errorf("ctrl+n %v", e)
	}
	if e := keyEvent(zp.KeyPressed{Key: 0xff52}); e["key"] != "arrow_up" {
		t.Errorf("up %v", e)
	}
	if e := keyEvent(zp.KeyPressed{Key: '{', Text: "{", Mods: zp.ModShift}); e["key"] != "bracket_left" || e["unshifted_codepoint"] != int('[') {
		t.Errorf("{ %v", e)
	}
}

func TestKeymapLookup(t *testing.T) {
	var k rexKeymap
	k.parse(map[string]any{
		"config": map[string]any{"hash": "h1"},
		"bindings": []any{
			map[string]any{"keys": []any{"ctrl+b", "c"}, "action": "a.seq"},
			map[string]any{"keys": []any{"ctrl+t"}, "action": "missing"},
			map[string]any{"keys": []any{"ctrl+t"}, "action": "a.t"},
			map[string]any{"keys": []any{"h"}, "action": "a.h", "mode": "resize"},
		},
		"modes":   []any{map[string]any{"name": "resize", "exclusive": true}},
		"actions": []any{map[string]any{"name": "a.h", "kind": "lua", "title": "H"}, map[string]any{"name": "x", "kind": "client"}},
	})
	avail := func(a string) bool { return a != "missing" }
	one := func(s ...string) [][]string { return [][]string{s} }
	if r, b := k.lookup("", one("ctrl+t"), avail); r != keyRun || b.action != "a.t" {
		t.Errorf("ctrl+t: %v %v (an unavailable action is passed over)", r, b)
	}
	if r, _ := k.lookup("", one("ctrl+b"), avail); r != keyPrefix {
		t.Errorf("ctrl+b: %v", r)
	}
	if r, b := k.lookup("", [][]string{{"ctrl+b"}, {"c"}}, avail); r != keyRun || b.action != "a.seq" {
		t.Errorf("ctrl+b c: %v", r)
	}
	if r, _ := k.lookup("", one("q"), avail); r != keyUnbound {
		t.Errorf("q: %v", r)
	}
	if r, _ := k.lookup("resize", one("q"), avail); r != keySwallow {
		t.Errorf("q in an exclusive mode: %v", r)
	}
	if r, b := k.lookup("resize", one("h"), avail); r != keyRun || b.action != "a.h" {
		t.Errorf("h in the mode: %v", r)
	}
	if len(k.actions) != 1 || k.action("x") != nil || !k.hasMode("resize") || k.hash != "h1" {
		t.Errorf("actions %v", k.actions)
	}
}

// A Rex pane's keys go by the server's keymap: the server's actions run
// there, sequences and modes work, init.lua can take a key from the app,
// the app's own bindings run here, a script's key handler gets its key,
// and an unbound key is typed.
func TestRexKeymap(t *testing.T) {
	srv := newRexServer(t,
		"rex.action{name = 'hello', title = 'Hello', run = function() return 'hi' end}",
		"rex.bind('ctrl+b>h', 'hello')",
		"rex.mode('resize', {exclusive = true})",
		"rex.bind('ctrl+b>r', 'client.mode.enter', {mode = 'resize'})",
		"rex.bind('resize/h', 'hello')",
		"rex.unbind('ctrl+shift+e')",
	)
	scripts := filepath.Join(t.TempDir(), "keys.lua")
	os.WriteFile(scripts, []byte("rex.bind('x', function() return false end)\n"), 0o600)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	pj.settings.RexScripts = scripts
	var mu sync.Mutex
	var typed []string
	pj.typeTo = func(k zp.KeyPressed) {
		mu.Lock()
		typed = append(typed, keyDisplay(spellings(k.Key, k.Unshifted, k.Mods)[:1]))
		mu.Unlock()
	}
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachRex(srv.sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the window", func() bool { return len(w.tabs) == 1 && w.tabs[0].root != nil && w.tabs[0].root.rexBlock != "" })
	s := pj.rex[0]
	p := w.tabs[0].root
	pump(t, pj, "the keymap, with the script's binding", func() bool {
		r, b := s.keymap.lookup("", [][]string{{"x"}}, nil)
		return r == keyRun && b.action == "client.key.forward"
	})
	press := func(k zp.Key, mods zp.Mods, text string) {
		pj.dispatch(zp.KeyPressed{ID: p.id, Key: k, Unshifted: k, Text: text, Mods: mods})
	}
	lastTyped := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(typed) == 0 {
			return ""
		}
		return typed[len(typed)-1]
	}

	press('a', 0, "a")
	if lastTyped() != "A" {
		t.Fatalf("an unbound key: typed %q", typed)
	}
	press('b', zp.ModCtrl, "\x02")
	if pj.statusMsg != "Ctrl+B …" {
		t.Fatalf("a sequence's start: status %q", pj.statusMsg)
	}
	press('h', 0, "h")
	pump(t, pj, "the server's action's result", func() bool { return pj.statusMsg == "Hello: hi" })

	// A mode: entered by a sequence; it swallows what it doesn't bind;
	// Esc leaves it.
	press('b', zp.ModCtrl, "\x02")
	press('r', 0, "r")
	if pj.rexMode != "resize" || !strings.HasPrefix(pj.statusMsg, "Mode: resize") {
		t.Fatalf("mode %q, status %q", pj.rexMode, pj.statusMsg)
	}
	n := len(typed)
	press('q', 0, "q")
	if len(typed) != n {
		t.Fatal("an exclusive mode let an unbound key through")
	}
	press(zp.KeyEscape, 0, "\x1b")
	if pj.rexMode != "" || len(typed) != n {
		t.Fatalf("Esc: mode %q", pj.rexMode)
	}

	// init.lua unbound Split Right: the key is the terminal's.
	press('E', zp.ModCtrl|zp.ModShift, "")
	if lastTyped() != "Ctrl+Shift+E" || len(w.tabs[0].root.leaves()) != 1 {
		t.Fatalf("an unbound app shortcut: typed %q", typed)
	}
	// The app's own binding (Split Down) runs here.
	press('O', zp.ModCtrl|zp.ModShift, "")
	pump(t, pj, "the split", func() bool { return len(w.tabs[0].root.leaves()) == 2 })

	// The script's handler: the server types the key.
	n = len(typed)
	press('x', 0, "x")
	screenHas(t, p.term, &zp.TermScreen{}, "x")
	if len(typed) != n {
		t.Fatal("a forwarded key was typed here too")
	}

	// Resending the scripts: the new binding comes with the keymap.
	os.WriteFile(scripts, []byte("rex.bind('z', function() return true end)\n"), 0o600)
	pj.resendScripts()
	pump(t, pj, "resent", func() bool { return pj.statusMsg == "Sent keys.lua to 1 Rex session" })
	pump(t, pj, "the new keymap", func() bool {
		r, b := s.keymap.lookup("", [][]string{{"z"}}, nil)
		return r == keyRun && b.action == "client.key.forward"
	})
}
