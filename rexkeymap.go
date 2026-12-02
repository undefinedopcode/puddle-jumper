package main

import (
	"strconv"
	"strings"
	"unicode"

	zp "github.com/undefinedopcode/zeropoint"
)

// A Rex server's keymap for this client, as PuddleJumper's (rexkeymap.cpp):
// what client.keymap answers.
//
// The client declares its actions and default bindings; the server merges
// them with its own configuration (init.lua) and the client's scripts, and
// answers with every binding, later layers first, so the first match wins.
// Bindings may be sequences ("ctrl+b" then "c") and may belong to a mode
// (entered with client.mode.enter); an exclusive mode swallows keys it
// doesn't bind.
//
// Keys are spelled as rexia spells them: modifiers in the order ctrl, alt,
// shift, cmd (the Super key), then the key in lower case ("t", "enter",
// "esc", "pageup", "f5", "left", "[", "space"). A stroke can have more than
// one spelling: Shift+[ is both "shift+{" and "shift+[".

type rexKeymap struct {
	loaded      bool
	hash        string
	configPath  string
	bindings    []rexBinding
	actions     []rexAction
	modes       map[string]bool // name: exclusive
	diagnostics []string
}

type rexBinding struct {
	keys   []string
	action string
	args   map[string]any
	mode   string
	source string
}

type rexAction struct {
	name, kind, title, category, description, keywords string
	// The server gave it a title: a block's untitled actions are its API
	// methods (for scripts and keys), not for the palette.
	titled bool
}

type keyResult int

const (
	keyUnbound keyResult = iota
	keyRun
	keyPrefix  // the start of a longer binding
	keySwallow // an exclusive mode's: nothing happens
)

// parse takes client.keymap's answer.
func (k *rexKeymap) parse(r map[string]any) {
	*k = rexKeymap{loaded: true, modes: map[string]bool{}}
	cfg, _ := r["config"].(map[string]any)
	k.hash, _ = cfg["hash"].(string)
	k.configPath, _ = cfg["path"].(string)
	for _, v := range list(r["bindings"]) {
		b, _ := v.(map[string]any)
		bd := rexBinding{keys: strs(b["keys"]), args: obj(b["args"])}
		bd.action, _ = b["action"].(string)
		bd.mode, _ = b["mode"].(string)
		bd.source, _ = b["source"].(string)
		if len(bd.keys) > 0 && bd.action != "" {
			k.bindings = append(k.bindings, bd)
		}
	}
	for _, v := range list(r["modes"]) {
		m, _ := v.(map[string]any)
		if n, _ := m["name"].(string); n != "" {
			k.modes[n], _ = m["exclusive"].(bool)
		}
	}
	for _, v := range list(r["actions"]) {
		a, _ := v.(map[string]any)
		s := func(key string) string { x, _ := a[key].(string); return x }
		ac := rexAction{name: s("name"), kind: s("kind"), title: s("title"), category: s("category"),
			description: s("description"), keywords: s("keywords")}
		if ac.name == "" || ac.kind == "client" {
			continue
		}
		ac.titled = ac.title != ""
		if !ac.titled {
			ac.title = ac.name
		}
		k.actions = append(k.actions, ac)
	}
	for _, v := range list(r["diagnostics"]) {
		d, _ := v.(map[string]any)
		msg, _ := d["message"].(string)
		if msg == "" {
			continue
		}
		src, _ := d["source"].(string)
		if src == userLayer && strings.Contains(msg, "remov") {
			continue // the keys a shortcut set here took away were gone already
		}
		if src != "" {
			msg = src + ": " + msg
		}
		k.diagnostics = append(k.diagnostics, msg)
	}
}

func list(v any) []any { l, _ := v.([]any); return l }

func obj(v any) map[string]any { o, _ := v.(map[string]any); return o }

func strs(v any) []string {
	var out []string
	for _, s := range list(v) {
		if s, ok := s.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// action is the server's action called name, or nil.
func (k *rexKeymap) action(name string) *rexAction {
	for i := range k.actions {
		if k.actions[i].name == name {
			return &k.actions[i]
		}
	}
	return nil
}

func (k *rexKeymap) hasMode(m string) bool { _, ok := k.modes[m]; return ok }

// lookup is what the strokes typed so far do in mode ("": none): the first
// binding matching them all whose action is available; keyPrefix when
// they start a longer one.
func (k *rexKeymap) lookup(mode string, typed [][]string, available func(string) bool) (keyResult, *rexBinding) {
	if len(typed) == 0 {
		return keyUnbound, nil
	}
	prefix := false
	for i := range k.bindings {
		b := &k.bindings[i]
		if b.mode != mode || len(b.keys) < len(typed) {
			continue
		}
		matches := true
		for j := 0; j < len(typed) && matches; j++ {
			matches = contains(typed[j], b.keys[j])
		}
		if !matches {
			continue
		}
		if len(b.keys) == len(typed) {
			if available == nil || available(b.action) {
				return keyRun, b
			}
		} else {
			prefix = true
		}
	}
	if prefix {
		return keyPrefix, nil
	}
	if mode != "" && k.modes[mode] {
		return keySwallow, nil
	}
	return keyUnbound, nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// keysFor are the keys first bound to an action outside every mode, with
// no arguments.
func (k *rexKeymap) keysFor(action string) []string {
	for _, b := range k.bindings {
		if b.action == action && b.mode == "" && len(b.args) == 0 {
			return b.keys
		}
	}
	return nil
}

// ------------------------------------------------------------- spelling --

// keyName is a keysym's name as rexia spells it; "" for a modifier.
func keyName(k zp.Key) string {
	switch k {
	case 0xff0d, 0xff8d:
		return "enter"
	case 0xff1b:
		return "esc"
	case 0xff09, 0xfe20:
		return "tab"
	case 0xff08:
		return "backspace"
	case 0xffff, 0xff9f:
		return "delete"
	case 0xff63, 0xff9e:
		return "insert"
	case 0xff50, 0xff95:
		return "home"
	case 0xff57, 0xff9c:
		return "end"
	case 0xff55, 0xff9a:
		return "pageup"
	case 0xff56, 0xff9b:
		return "pagedown"
	case 0xff51, 0xff96:
		return "left"
	case 0xff52, 0xff97:
		return "up"
	case 0xff53, 0xff98:
		return "right"
	case 0xff54, 0xff99:
		return "down"
	case 0x20, 0xff80:
		return "space"
	case 0xffaa:
		return "*"
	case 0xffab:
		return "+"
	case 0xffad:
		return "-"
	case 0xffae:
		return "."
	case 0xffaf:
		return "/"
	case 0xffbd:
		return "="
	}
	switch {
	case k >= 0xffbe && k <= 0xffe0: // F1 to F35
		return "f" + strconv.Itoa(int(k-0xffbe+1))
	case k >= 0xffb0 && k <= 0xffb9: // the keypad's digits
		return string(rune('0' + k - 0xffb0))
	case k > 0x20 && k < 0x7f, k >= 0xa0 && k <= 0xff:
		return string(unicode.ToLower(rune(k)))
	}
	return ""
}

// usUnshifted is a shifted symbol's key on the US layout.
var usUnshifted = func() map[rune]rune {
	m := map[rune]rune{}
	from, to := []rune(`~!@#$%^&*()_+{}|:"<>?`), []rune("`1234567890-=[]\\;',./")
	for i := range from {
		m[from[i]] = to[i]
	}
	return m
}()

func withMods(ctrl, alt, shift, cmd bool, key string) string {
	var b strings.Builder
	if ctrl {
		b.WriteString("ctrl+")
	}
	if alt {
		b.WriteString("alt+")
	}
	if shift {
		b.WriteString("shift+")
	}
	if cmd {
		b.WriteString("cmd+")
	}
	return b.String() + key
}

// spellings are a key press's spellings; none for a modifier alone.
func spellings(k zp.Key, unshifted zp.Key, mods zp.Mods) []string {
	ctrl, alt, cmd := mods&zp.ModCtrl != 0, mods&zp.ModAlt != 0, mods&zp.ModSuper != 0
	shift := mods&zp.ModShift != 0 || k == 0xfe20 // ISO_Left_Tab is Shift+Tab
	name := keyName(k)
	if name == "" {
		return nil
	}
	out := []string{withMods(ctrl, alt, shift, cmd, name)}
	add := func(s string) {
		if !contains(out, s) {
			out = append(out, s)
		}
	}
	// A shifted symbol, also as its key: Shift+{ is Shift+[ (on the US
	// layout, and on this one).
	if r := []rune(name); len(r) == 1 {
		if base, ok := usUnshifted[r[0]]; ok {
			add(withMods(ctrl, alt, true, cmd, string(base)))
		}
		if u := keyName(unshifted); shift && len([]rune(u)) == 1 && u != name {
			add(withMods(ctrl, alt, true, cmd, u))
		}
	}
	return out
}

// spell is a shortcut's main spelling.
func spell(s zp.Shortcut) string {
	sp := spellings(s.Key, s.Key, s.Mods)
	if len(sp) == 0 {
		return ""
	}
	return sp[0]
}

// keyDisplay shows keys: "ctrl+shift+t", "g" as "Ctrl+Shift+T G".
func keyDisplay(keys []string) string {
	var strokes []string
	for _, k := range keys {
		parts := strings.Split(k, "+")
		if strings.HasSuffix(k, "++") { // the key is "+"
			parts = append(parts[:len(parts)-2], "+")
		}
		for i, p := range parts {
			switch p {
			case "ctrl":
				p = "Ctrl"
			case "alt":
				p = "Alt"
			case "shift":
				p = "Shift"
			case "cmd":
				p = "Meta"
			case "pageup":
				p = "PgUp"
			case "pagedown":
				p = "PgDown"
			case "esc":
				p = "Esc"
			default:
				if r := []rune(p); len(r) > 0 {
					p = string(unicode.ToUpper(r[0])) + string(r[1:])
				}
			}
			parts[i] = p
		}
		strokes = append(strokes, strings.Join(parts, "+"))
	}
	return strings.Join(strokes, " ")
}

// --------------------------------------------------------- client.key --

var (
	ghosttySymbols = map[rune]string{'`': "backquote", '-': "minus", '=': "equal", '[': "bracket_left",
		']': "bracket_right", '\\': "backslash", ';': "semicolon", '\'': "quote", ',': "comma", '.': "period", '/': "slash"}
	ghosttyNamed = map[zp.Key]string{0xff0d: "enter", 0xff8d: "numpad_enter", 0xff1b: "escape", 0xff09: "tab",
		0xfe20: "tab", 0xff08: "backspace", 0xffff: "delete", 0xff63: "insert", 0xff50: "home", 0xff57: "end",
		0xff55: "page_up", 0xff56: "page_down", 0xff51: "arrow_left", 0xff53: "arrow_right", 0xff52: "arrow_up",
		0xff54: "arrow_down", 0xffab: "numpad_add", 0xffad: "numpad_subtract", 0xffaa: "numpad_multiply",
		0xffaf: "numpad_divide", 0xffae: "numpad_decimal", 0xffbd: "numpad_equal", 0xffac: "numpad_comma"}
)

// keyEvent is a key press as client.key sends it, as libghostty describes
// one: {key: "key_n", mods: "ctrl", text, unshifted_codepoint,
// consumed_mods, composing, action}.
func keyEvent(k zp.KeyPressed) map[string]any {
	shift := k.Mods&zp.ModShift != 0 || k.Key == 0xfe20
	name := "unidentified"
	var base rune
	switch {
	case ghosttyNamed[k.Key] != "":
		name = ghosttyNamed[k.Key]
	case k.Key == 0x20:
		name, base = "space", ' '
	case k.Key >= 0xffbe && k.Key <= 0xffd6: // F1 to F25
		name = "f" + strconv.Itoa(int(k.Key-0xffbe+1))
	case k.Key >= 0xffb0 && k.Key <= 0xffb9:
		base = rune('0' + k.Key - 0xffb0)
		name = "numpad_" + string(base)
	case k.Key > 0x20 && k.Key < 0x7f:
		c := unicode.ToLower(rune(k.Key))
		if u, ok := usUnshifted[c]; ok {
			c = u
		}
		base = c
		switch {
		case c >= 'a' && c <= 'z':
			name = "key_" + string(c)
		case c >= '0' && c <= '9':
			name = "digit_" + string(c)
		case ghosttySymbols[c] != "":
			name = ghosttySymbols[c]
		}
	}
	var mods []string
	if shift {
		mods = append(mods, "shift")
	}
	if k.Mods&zp.ModCtrl != 0 {
		mods = append(mods, "ctrl")
	}
	if k.Mods&zp.ModAlt != 0 {
		mods = append(mods, "alt")
	}
	if k.Mods&zp.ModSuper != 0 {
		mods = append(mods, "super")
	}
	// The text it types, without control characters (libghostty makes
	// ctrl+n's from the key); shift is spent when it changed the text.
	var typed strings.Builder
	for _, r := range k.Text {
		if r >= 0x20 && r != 0x7f {
			typed.WriteRune(r)
		}
	}
	consumed := ""
	if shift && typed.Len() > 0 && base != 0 && typed.String() != string(base) {
		consumed = "shift"
	}
	action := "press"
	if k.Repeat {
		action = "repeat"
	}
	return map[string]any{"key": name, "mods": strings.Join(mods, "+"), "consumed_mods": consumed,
		"text": typed.String(), "unshifted_codepoint": int(base), "composing": false, "action": action}
}
