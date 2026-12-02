package main

import (
	"slices"
	"strings"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

// keysJumper is a jumper whose shortcuts are the app's own again after.
func keysJumper(t *testing.T) *jumper {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	t.Cleanup(func() { shortcuts = slices.Clone(builtinShortcuts()) })
	return pj
}

func TestChordText(t *testing.T) {
	for _, s := range builtinShortcuts() {
		text := chordText(s.Key, s.Mods)
		k, m, ok := parseChord(text)
		if !ok || !sameChord(s, zp.Shortcut{Key: k, Mods: m}) {
			t.Errorf("%s: %q reads back as %v %v %v", s.ID, text, k, m, ok)
		}
	}
	for _, c := range []string{"Ctrl+Shift++", "Alt+F5", "Ctrl+PgDn", "Super+Space"} {
		if _, _, ok := parseChord(c); !ok {
			t.Errorf("%q", c)
		}
	}
	for _, c := range []string{"", "Ctrl+A X", "Hyper+Q", "Ctrl+Nope"} {
		if _, _, ok := parseChord(c); ok {
			t.Errorf("%q read", c)
		}
	}
	if usable('q', zp.ModShift) == "" || usable('q', zp.ModAlt) != "" || usable(0xffc2, 0) != "" {
		t.Fatal("usable")
	}
}

func TestShortcutsWith(t *testing.T) {
	list := shortcutsWith(map[string]KeyBinding{
		cmdQuit:      {Keys: "Ctrl+Alt+Q"},
		cmdQuickView: {Keys: "Ctrl+Shift+F"}, // Find's
		cmdZoomIn:    {},                     // none (it had two)
	})
	if keysOfIn(list, cmdQuit) != "Ctrl+Alt+Q" || keysOfIn(list, cmdQuickView) != "Ctrl+Shift+F" {
		t.Fatalf("set: %v", list)
	}
	if keysOfIn(list, cmdFind) != "" || keysOfIn(list, cmdZoomIn) != "" {
		t.Fatalf("taken: %v", list)
	}
	if n := len(builtinShortcuts()) - len(list); n != 3 { // 5 gone (Quit, Quick View, Find, two zooms), 2 set
		t.Fatalf("%d gone", n)
	}
}

// In the palette: Ctrl+Enter on a command waits for its keys; a plain key
// is refused, another's keys are asked about, Esc leaves it, Backspace
// takes them away; set, they're saved and in effect.
func TestPaletteRebind(t *testing.T) {
	pj := keysJumper(t)
	open := func(query string) {
		pj.command(cmdPalette)
		pj.dispatch(zp.TextChanged{ID: "palette.query", Text: query})
		pj.paletteView()
	}
	press := func(k zp.Key, m zp.Mods) { pj.dispatch(zp.KeyRecorded{ID: "palette", Key: k, Mods: m}) }
	note := func() string {
		if pj.rec == nil {
			return ""
		}
		return pj.rec.note
	}

	open("quick view")
	pj.dispatch(zp.Submit{ID: "palette.query"})
	if pj.recording("palette") != cmdQuickView {
		t.Fatalf("not recording: %+v", pj.rec)
	}
	if v := pj.paletteView(); v == nil {
		t.Fatal("no view")
	}
	press('u', 0)
	if !strings.Contains(note(), "needs") || pj.recording("palette") == "" {
		t.Fatalf("a plain key: %q", note())
	}
	press('u', zp.ModCtrl|zp.ModShift)
	if pj.rec != nil || keysOf(cmdQuickView) != "Ctrl+Shift+U" || pj.settings.Keys[cmdQuickView].Keys != "Ctrl+Shift+U" {
		t.Fatalf("set: %v %+v", keysOf(cmdQuickView), pj.settings.Keys)
	}
	if pj.pal == nil {
		t.Fatal("the palette closed")
	}

	// Find's keys: asked, then taken.
	pj.dispatch(zp.Submit{ID: "palette.query"})
	press('f', zp.ModCtrl|zp.ModShift)
	if !strings.Contains(note(), "Find's") || keysOf(cmdFind) != "Ctrl+Shift+F" {
		t.Fatalf("asked: %q", note())
	}
	press('f', zp.ModCtrl|zp.ModShift)
	if keysOf(cmdQuickView) != "Ctrl+Shift+F" || keysOf(cmdFind) != "" {
		t.Fatalf("taken: %q %q", keysOf(cmdQuickView), keysOf(cmdFind))
	}

	// Esc leaves it; Backspace takes it away.
	pj.dispatch(zp.Submit{ID: "palette.query"})
	press(zp.KeyEscape, 0)
	if pj.rec != nil || keysOf(cmdQuickView) != "Ctrl+Shift+F" {
		t.Fatal("Esc changed it")
	}
	pj.dispatch(zp.Submit{ID: "palette.query"})
	press(zp.KeyBackspace, 0)
	if keysOf(cmdQuickView) != "" {
		t.Fatal("not taken away")
	}

	// Saved: read back, they're as set.
	s, _, err := loadSettings()
	if err != nil || s.Keys[cmdQuickView].Keys != "" || len(s.Keys) == 0 {
		t.Fatalf("saved %+v %v", s.Keys, err)
	}

	// Its own keys again: no longer set at all.
	open("find")
	pj.dispatch(zp.Submit{ID: "palette.query"})
	press('f', zp.ModCtrl|zp.ModShift)
	if keysOf(cmdFind) != "Ctrl+Shift+F" {
		t.Fatalf("find: %q", keysOf(cmdFind))
	}
	if _, ok := pj.settings.Keys[cmdFind]; ok {
		t.Fatal("kept as set")
	}

	// Closing the palette while waiting stops it: the keys after aren't taken.
	open("quit")
	pj.dispatch(zp.Submit{ID: "palette.query"})
	pj.dispatch(zp.Click{ID: "palette"})
	press('k', zp.ModCtrl|zp.ModAlt)
	if pj.rec != nil || keysOf(cmdQuit) != "Ctrl+Shift+Q" {
		t.Fatal("recorded after closing")
	}
}

// Settings › Keyboard: Change waits for keys, Reset puts one back, Reset
// All all.
func TestKeysPage(t *testing.T) {
	pj := keysJumper(t)
	pj.openPrefs()
	pj.prefs.st.Page = "keys"
	pj.prefsPages()
	if v := pj.keysPage(); v == nil {
		t.Fatal("no page")
	}
	rows := pj.keyRows()
	if !slices.ContainsFunc(rows, func(r keyRow) bool { return r.id == cmdPaneLeft }) ||
		!slices.ContainsFunc(rows, func(r keyRow) bool { return r.id == cmdQuit && r.keys == "Ctrl+Shift+Q" }) {
		t.Fatalf("rows %+v", rows)
	}
	pj.dispatch(zp.Click{ID: "set.keys.change." + cmdQuit})
	if pj.recording("set.keys") != cmdQuit {
		t.Fatal("not recording")
	}
	pj.dispatch(zp.KeyRecorded{ID: "set.keys", Key: 'q', Mods: zp.ModCtrl | zp.ModAlt})
	pj.dispatch(zp.Click{ID: "set.keys.change." + cmdPaneLeft})
	pj.dispatch(zp.KeyRecorded{ID: "set.keys", Key: 'h', Mods: zp.ModCtrl | zp.ModAlt})
	if keysOf(cmdQuit) != "Ctrl+Alt+Q" || keysOf(cmdPaneLeft) != "Ctrl+Alt+H" {
		t.Fatalf("%q %q", keysOf(cmdQuit), keysOf(cmdPaneLeft))
	}
	pj.dispatch(zp.Click{ID: "set.keys.reset." + cmdQuit})
	if keysOf(cmdQuit) != "Ctrl+Shift+Q" || keysOf(cmdPaneLeft) != "Ctrl+Alt+H" {
		t.Fatal("reset")
	}
	pj.dispatch(zp.Click{ID: "set.keys.resetall"})
	if keysOf(cmdPaneLeft) != "Ctrl+Alt+←" || len(pj.settings.Keys) != 0 {
		t.Fatalf("reset all: %q", keysOf(cmdPaneLeft))
	}
	// Closing the settings while waiting stops it.
	pj.dispatch(zp.Click{ID: "set.keys.change." + cmdQuit})
	pj.closePrefs()
	if pj.rec != nil {
		t.Fatal("still recording")
	}
}

// The Rex keymap layer of the shortcuts set: their old keys taken away,
// the new given, for the app's commands and a Rex action.
func TestUserKeymapLayer(t *testing.T) {
	l := userKeymapLayer(map[string]KeyBinding{
		cmdQuit:             {Keys: "Ctrl+Alt+Q"},
		rexKeyPrefix + "hi": {Keys: "Alt+H", Replaces: [][]string{{"ctrl+b", "h"}}},
	})
	got := func(group string) []string {
		var out []string
		for _, x := range l[group].([]any) {
			o := x.(map[string]any)
			var ks []string
			for _, k := range o["keys"].([]any) {
				ks = append(ks, k.(string))
			}
			out = append(out, strings.Join(ks, ">")+"="+o["action"].(string))
		}
		return out
	}
	if b := got("bindings"); !slices.Equal(b, []string{"ctrl+alt+q=client.quit", "alt+h=hi"}) {
		t.Fatalf("bindings %v", b)
	}
	if r := got("removals"); !slices.Equal(r, []string{"ctrl+shift+q=client.quit", "ctrl+b>h=hi"}) {
		t.Fatalf("removals %v", r)
	}
}

// With a real server: a command's keys set here are the session's, over
// the app's defaults; an init.lua action's keys set here replace
// init.lua's; neither is complained about.
func TestRexRebind(t *testing.T) {
	srv := newRexServer(t,
		"rex.action{name = 'hello', title = 'Hello', run = function() return 'hi' end}",
		"rex.bind('ctrl+b>h', 'hello')",
	)
	pj := keysJumper(t)
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	pj.cur = 0
	if err := pj.attachRex(srv.sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the keymap", func() bool { return len(pj.rex) == 1 && pj.rex[0].keymap.loaded && len(w.tabs) == 1 })
	s := pj.rex[0]
	if pj.current() == nil || rexOf(pj.current()) != s {
		t.Fatal("not the Rex tab")
	}
	pj.setKeys(cmdQuit, "Ctrl+Alt+Q")
	pj.setKeys(rexKeyPrefix+"hello", "Alt+H")
	pump(t, pj, "the new keymap", func() bool {
		return keyDisplay(s.keymap.keysFor("client.quit")) == "Ctrl+Alt+Q" && keyDisplay(s.keymap.keysFor("hello")) == "Alt+H"
	})
	for _, b := range s.keymap.bindings {
		if (b.action == "hello" && b.keys[0] == "ctrl+b") || (b.action == "client.quit" && b.keys[0] == "ctrl+shift+q") {
			t.Fatalf("old keys kept: %+v", b)
		}
	}
	if len(s.keymap.diagnostics) != 0 {
		t.Fatalf("complaints: %v", s.keymap.diagnostics)
	}
	if r := pj.settings.Keys[rexKeyPrefix+"hello"].Replaces; len(r) != 1 || strings.Join(r[0], ">") != "ctrl+b>h" {
		t.Fatalf("replaces %v", r)
	}
	// The palette shows them.
	var hello, quit string
	for _, e := range pj.palEntries() {
		switch e.key {
		case "rexact.hello":
			hello = e.keys
		case cmdQuit:
			quit = e.keys
		}
	}
	if hello != "Alt+H" || quit != "Ctrl+Alt+Q" {
		t.Fatalf("palette: %q %q", hello, quit)
	}
}
