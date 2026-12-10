package main

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Shortcuts people set, as Rex has them: in the command palette, Ctrl+Enter
// (⌘↵) on a command waits for its new keys; Esc leaves it be, Backspace
// takes its shortcut away. Taking another command's keys asks first (the
// same keys again take them). They're kept in the settings (Keys), over
// the app's own shortcuts, and in a Rex session they're the top layer of
// its keymap (client.keymap's overrides): over init.lua and the client's
// scripts. A Rex session's own actions (init.lua's) can be given keys
// that way too, for every Rex session.

// KeyBinding is a shortcut someone set for a command (or Rex action).
type KeyBinding struct {
	Keys string `json:"keys"` // "Ctrl+Shift+Q"; "": none
	// The keys a Rex keymap had for it then (init.lua's, say), taken
	// away as these are given.
	Replaces [][]string `json:"replaces,omitempty"`
}

// rexKeyPrefix marks a Rex action's binding in Settings.Keys (an app
// command's is its own ID).
const rexKeyPrefix = "rex:"

// userLayer is the name of the Rex keymap layer of shortcuts set here.
const userLayer = "puddlejumper-user"

var (
	builtinOnce sync.Once
	builtin     []zp.Shortcut
)

// builtinShortcuts are the app's own shortcuts, as it has them before any
// are changed.
func builtinShortcuts() []zp.Shortcut {
	builtinOnce.Do(func() { builtin = slices.Clone(shortcuts) })
	return builtin
}

// shortcutsWith are the app's shortcuts with those set: a command's own
// replaced, and others' keys taken.
func shortcutsWith(keys map[string]KeyBinding) []zp.Shortcut {
	var set []zp.Shortcut
	for id, b := range keys {
		if strings.HasPrefix(id, rexKeyPrefix) {
			continue
		}
		if k, m, ok := parseChord(b.Keys); ok {
			set = append(set, zp.Shortcut{ID: id, Key: k, Mods: m})
		}
	}
	sort.Slice(set, func(i, j int) bool { return set[i].ID < set[j].ID })
	var out []zp.Shortcut
	for _, s := range builtinShortcuts() {
		if _, changed := keys[s.ID]; changed || slices.ContainsFunc(set, func(o zp.Shortcut) bool { return sameChord(o, s) }) {
			continue
		}
		out = append(out, s)
	}
	return append(out, set...)
}

// sameChord: a and b are pressed the same way.
func sameChord(a, b zp.Shortcut) bool {
	fold := func(k zp.Key) zp.Key {
		if k < 0x80 {
			return zp.Key(unicode.ToLower(rune(k)))
		}
		return k
	}
	return a.Mods == b.Mods && fold(a.Key) == fold(b.Key)
}

// applyKeys puts the shortcuts set into effect: the window's, and each Rex
// session's keymap (asked for again).
func (pj *jumper) applyKeys() {
	shortcuts = shortcutsWith(pj.settings.Keys)
	if pj.win != nil {
		extra := []zp.Shortcut{}
		if pj.prefs.open {
			extra = append(extra, zp.SettingsFind("set"))
		}
		if pj.qv.open {
			extra = append(extra, zp.Shortcut{ID: "qv.prev", Key: zp.KeyLeft}, zp.Shortcut{ID: "qv.next", Key: zp.KeyRight})
		}
		pj.win.SetShortcuts(append(extra, shortcuts...))
	}
	for _, s := range pj.rex {
		s.fetchKeymap()
	}
}

// setKeys sets (or with "" takes away) the shortcut for a command, or a
// Rex action (rexKeyPrefix and its name), and saves it. Set to its own
// keys, a command is back as it was.
func (pj *jumper) setKeys(id, chord string) {
	var replaces [][]string
	name, isRex := strings.CutPrefix(id, rexKeyPrefix)
	if !isRex {
		for _, a := range appActions {
			if a.cmd == id {
				name = a.name
			}
		}
	}
	if rs := rexOf(pj.current()); rs != nil && rs.keymap.loaded && name != "" {
		old := pj.settings.Keys[id]
		for _, b := range rs.keymap.bindings {
			if b.action == name && b.mode == "" && len(b.args) == 0 && b.source != userLayer && b.source != "puddlejumper" {
				replaces = append(replaces, b.keys)
			}
		}
		for _, r := range old.Replaces { // what it replaced before, still
			if !slices.ContainsFunc(replaces, func(x []string) bool { return slices.Equal(x, r) }) {
				replaces = append(replaces, r)
			}
		}
	}
	pj.change(func(s *Settings) {
		if s.Keys == nil {
			s.Keys = map[string]KeyBinding{}
		}
		if !isRex && chord == keysOfIn(builtinShortcuts(), id) && len(replaces) == 0 {
			delete(s.Keys, id) // its own again
		} else {
			s.Keys[id] = KeyBinding{Keys: chord, Replaces: replaces}
		}
		// Keys taken from another command: it has none now, unless they
		// were its own to begin with.
		if k, m, ok := parseChord(chord); ok {
			for other, b := range s.Keys {
				if other == id {
					continue
				}
				if ok2 := chordIs(b.Keys, k, m); ok2 {
					s.Keys[other] = KeyBinding{Replaces: b.Replaces}
				}
			}
		}
	})
	pj.applyKeys()
	pj.saveSettings()
}

// resetKeys gives a command (or Rex action) its own shortcut back.
func (pj *jumper) resetKeys(id string) {
	pj.change(func(s *Settings) { delete(s.Keys, id) })
	pj.applyKeys()
	pj.saveSettings()
}

// chordIs: chord is k with m.
func chordIs(chord string, k zp.Key, m zp.Mods) bool {
	k2, m2, ok := parseChord(chord)
	return ok && sameChord(zp.Shortcut{Key: k, Mods: m}, zp.Shortcut{Key: k2, Mods: m2})
}

// keysOfIn is a command's first shortcut in list, written out.
func keysOfIn(list []zp.Shortcut, id string) string {
	for _, s := range list {
		if s.ID == id {
			return chordText(s.Key, s.Mods)
		}
	}
	return ""
}

// whoseKeys is the command (or Rex action, by its title) that has k with
// m now, other than id: "" if none.
func (pj *jumper) whoseKeys(id string, k zp.Key, m zp.Mods) (string, string) {
	press := zp.Shortcut{Key: k, Mods: m}
	for _, e := range pj.palEntries() {
		if e.key == id || e.keys == "" || strings.Contains(e.keys, " ") {
			continue
		}
		if chordIs(e.keys, k, m) {
			return e.key, strings.TrimSuffix(e.title, "…")
		}
	}
	for _, s := range shortcuts {
		if s.ID != id && sameChord(s, press) {
			if l, ok := otherLabels[s.ID]; ok {
				return s.ID, l[1]
			}
			return s.ID, s.ID
		}
	}
	return "", ""
}

// rebindable is the Settings.Keys ID for a palette entry, if it can be
// given keys: an app command, or a Rex action.
func rebindable(key string) (string, bool) {
	if name, ok := strings.CutPrefix(key, "rexact."); ok {
		return rexKeyPrefix + name, true
	}
	for _, s := range builtinShortcuts() {
		if s.ID == key {
			return key, true
		}
	}
	for _, a := range appActions {
		if a.cmd == key && key != "" {
			return key, true
		}
	}
	return "", false
}

// userKeymapLayer is the Rex keymap layer of the shortcuts set here: for
// each, its keys (from the defaults, and those it had then) taken away
// and its new ones given.
func userKeymapLayer(keys map[string]KeyBinding) rex.Object {
	var ids []string
	for id := range keys {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	bindings, removals := []any{}, []any{}
	for _, id := range ids {
		b := keys[id]
		var names []string
		if name, ok := strings.CutPrefix(id, rexKeyPrefix); ok {
			names = []string{name}
		} else {
			for _, a := range appActions {
				if a.cmd == id {
					names = append(names, a.name)
				}
			}
		}
		for _, name := range names {
			var gone [][]string
			for _, s := range builtinShortcuts() {
				if s.ID == id {
					if k := spell(s); k != "" {
						gone = append(gone, []string{k})
					}
				}
			}
			gone = append(gone, b.Replaces...)
			seen := map[string]bool{}
			for _, keys := range gone {
				if seen[strings.Join(keys, " ")] {
					continue
				}
				seen[strings.Join(keys, " ")] = true
				removals = append(removals, rex.Object{"keys": anys(keys), "action": name})
			}
			if k, m, ok := parseChord(b.Keys); ok {
				if sp := spell(zp.Shortcut{Key: k, Mods: m}); sp != "" {
					bindings = append(bindings, rex.Object{"keys": []any{sp}, "action": name})
				}
			}
		}
	}
	return rex.Object{"name": userLayer, "bindings": bindings, "removals": removals}
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// ------------------------------------------------------------ chords --

// chordText writes a chord as the settings keep it: "Ctrl+Shift+Q".
func chordText(k zp.Key, m zp.Mods) string {
	var parts []string
	for _, p := range []struct {
		m    zp.Mods
		name string
	}{{zp.ModCtrl, "Ctrl"}, {zp.ModAlt, "Alt"}, {zp.ModShift, "Shift"}, {zp.ModSuper, "Super"}} {
		if m&p.m != 0 {
			parts = append(parts, p.name)
		}
	}
	return strings.Join(append(parts, chordKeyName(k)), "+")
}

var chordKeys = map[zp.Key]string{
	zp.KeyTab: "Tab", zp.KeyEnter: "Enter", zp.KeyEscape: "Esc", zp.KeyBackspace: "Backspace",
	zp.KeyDelete: "Del", zp.KeyHome: "Home", zp.KeyEnd: "End", zp.KeyPageUp: "PgUp", zp.KeyPageDown: "PgDown",
	zp.KeyLeft: "←", zp.KeyRight: "→", zp.KeyUp: "↑", zp.KeyDown: "↓", ' ': "Space", 0xff63: "Insert",
}

func chordKeyName(k zp.Key) string {
	if n, ok := chordKeys[k]; ok {
		return n
	}
	if k >= 0xffbe && k <= 0xffc9 {
		return fmt.Sprintf("F%d", k-0xffbe+1)
	}
	if k > 0x20 && k < 0x7f {
		return strings.ToUpper(string(rune(k)))
	}
	return fmt.Sprintf("0x%x", uint32(k))
}

// parseChord reads chordText's (and keyDisplay's) writing.
func parseChord(s string) (zp.Key, zp.Mods, bool) {
	if s == "" || strings.Contains(s, " ") {
		return 0, 0, false
	}
	parts := strings.Split(s, "+")
	if strings.HasSuffix(s, "++") { // the key is "+"
		parts = append(parts[:len(parts)-2], "+")
	}
	var m zp.Mods
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(p) {
		case "ctrl":
			m |= zp.ModCtrl
		case "alt":
			m |= zp.ModAlt
		case "shift":
			m |= zp.ModShift
		case "super", "meta", "cmd":
			m |= zp.ModSuper
		default:
			return 0, 0, false
		}
	}
	name := parts[len(parts)-1]
	for k, n := range chordKeys {
		if strings.EqualFold(n, name) {
			return k, m, true
		}
	}
	switch strings.ToLower(name) {
	case "pgdn":
		return zp.KeyPageDown, m, true
	case "delete":
		return zp.KeyDelete, m, true
	case "escape":
		return zp.KeyEscape, m, true
	}
	var f int
	if n, _ := fmt.Sscanf(strings.ToUpper(name), "F%d", &f); n == 1 && f >= 1 && f <= 12 {
		return zp.Key(0xffbe + f - 1), m, true
	}
	if r := []rune(name); len(r) == 1 && r[0] > 0x20 && r[0] < 0x7f {
		return zp.Key(unicode.ToLower(r[0])), m, true
	}
	return 0, 0, false
}

// usable says why a chord can't be a shortcut ("" if it can): it would
// type, as a key with no Ctrl, Alt or Super (but F keys) does.
func usable(k zp.Key, m zp.Mods) string {
	if m&(zp.ModCtrl|zp.ModAlt|zp.ModSuper) != 0 || (k >= 0xffbe && k <= 0xffc9) {
		return ""
	}
	return "A shortcut needs " + zp.ChordLabel("Ctrl") + " or Alt (or is an F key)"
}

// ----------------------------------------------------------- recording --

// keyRecorder waits for a new shortcut, in the palette or the settings.
type keyRecorder struct {
	where  string // the RecordKey ID: "palette" or "set.keys"
	entry  string // the palette entry's key (rexact.name for a Rex action)
	id     string // its Settings.Keys ID
	note   string // what it says: why not, or whose keys those are
	taking string // keys pressed that are another's: pressed again, taken
}

// palSelected is the palette's selected entry: the first, if none is.
func (pj *jumper) palSelected() string {
	ms := palMatches(pj.palEntries(), pj.pal.query)
	for _, e := range ms {
		if e.key == pj.pal.selected {
			return e.key
		}
	}
	if len(ms) > 0 {
		return ms[0].key
	}
	return ""
}

// recordFor waits for an entry's new shortcut, there.
func (pj *jumper) recordFor(where, entry string) {
	if entry == "" {
		return
	}
	id, ok := rebindable(entry)
	if !ok {
		pj.showStatus("That one's shortcut can't be changed here", 5*time.Second)
		return
	}
	pj.rec = &keyRecorder{where: where, entry: entry, id: id}
	if pj.win != nil {
		pj.win.RecordKey(where)
	}
}

// recording is the entry waiting for keys there ("" if none).
func (pj *jumper) recording(where string) string {
	if pj.rec != nil && pj.rec.where == where {
		return pj.rec.entry
	}
	return ""
}

// stopRecording stops waiting for a shortcut.
func (pj *jumper) stopRecording() {
	if pj.rec != nil {
		pj.rec = nil
		if pj.win != nil {
			pj.win.RecordKey("")
		}
	}
}

// keyRecorded takes the keys pressed for the entry waiting: Esc leaves it
// be, Backspace (or Delete) takes its shortcut away, and keys another
// has are asked about first.
func (pj *jumper) keyRecorded(e zp.KeyRecorded) bool {
	r := pj.rec
	if r == nil || e.ID != r.where {
		return false
	}
	again := func(note string) {
		r.note = note
		if pj.win != nil {
			pj.win.RecordKey(r.where)
		}
	}
	switch {
	case e.Key == zp.KeyEscape && e.Mods == 0:
		pj.stopRecording()
		return true
	case (e.Key == zp.KeyBackspace || e.Key == zp.KeyDelete) && e.Mods == 0:
		pj.stopRecording()
		pj.setKeys(r.id, "")
		return true
	}
	if why := usable(e.Key, e.Mods); why != "" {
		again(why)
		return true
	}
	chord := chordText(e.Key, e.Mods)
	if _, title := pj.whoseKeys(r.entry, e.Key, e.Mods); title != "" && r.taking != chord {
		r.taking = chord
		again(zp.ChordLabel(chord) + " is " + title + "'s: press it again to use it here instead")
		return true
	}
	pj.stopRecording()
	pj.setKeys(r.id, chord)
	return true
}

// ------------------------------------------------------------ settings --

var iconKeyboard = lucide("keyboard")

// keyRow is a command in Settings › Keyboard.
type keyRow struct {
	entry, id       string // the palette's key, and Settings.Keys'
	title, category string
	keys            string
}

// keyRows are the commands that can be given keys: the palette's, then
// those it doesn't list, then Rex actions given keys that aren't here.
func (pj *jumper) keyRows() []keyRow {
	var rows []keyRow
	seen := map[string]bool{}
	for _, e := range pj.palEntries() {
		if id, ok := rebindable(e.key); ok && !seen[id] {
			seen[id] = true
			rows = append(rows, keyRow{entry: e.key, id: id, title: strings.TrimSuffix(e.title, "…"), category: e.category, keys: e.keys})
		}
	}
	var others []string
	for id := range otherLabels {
		if !seen[id] {
			others = append(others, id)
		}
	}
	sort.Slice(others, func(i, j int) bool {
		a, b := otherLabels[others[i]], otherLabels[others[j]]
		if a[0] != b[0] {
			return slices.Index(groupOrder, a[0]) < slices.Index(groupOrder, b[0])
		}
		return a[1] < b[1]
	})
	for _, id := range others {
		seen[id] = true
		rows = append(rows, keyRow{entry: id, id: id, title: otherLabels[id][1], category: otherLabels[id][0], keys: keysOf(id)})
	}
	var rexSet []string
	for id := range pj.settings.Keys {
		if !seen[id] && strings.HasPrefix(id, rexKeyPrefix) {
			rexSet = append(rexSet, id)
		}
	}
	sort.Strings(rexSet)
	for _, id := range rexSet {
		name := strings.TrimPrefix(id, rexKeyPrefix)
		rows = append(rows, keyRow{entry: "rexact." + name, id: id, title: name, category: "Rex", keys: pj.settings.Keys[id].Keys})
	}
	return rows
}

// keysPage is Settings › Keyboard: each command's shortcut, to change
// (press the new keys) or put back.
func (pj *jumper) keysPage() *zp.El {
	t := pj.theme
	var rows []*zp.El
	changed := 0
	for _, r := range pj.keyRows() {
		_, set := pj.settings.Keys[r.id]
		if set {
			changed++
		}
		var keys *zp.El
		switch {
		case pj.recording("set.keys") == r.entry:
			keys = zp.Text("Press the new shortcut…").Size(t.FontSize-2).Fg(t.Accent).Padding(1, 8).
				Radius(t.FontSize).Border(1, t.Accent).Shrink(0)
		case r.keys != "":
			keys = zp.KeyPill(t, r.keys)
		default:
			keys = zp.Text("None").Size(t.FontSize - 2).Fg(t.TextDim).Shrink(0)
		}
		label := zp.Row(zp.Text(r.title).Ellipsis().Shrink(1).MinW(zp.Px(0)), zp.Text(r.category).Fg(t.TextDim).Shrink(0)).
			Gap(8).Align(zp.Center).Grow(1).MinW(zp.Px(0))
		// To a screen reader, which command's buttons these are.
		change := zp.Button(t, "set.keys.change."+r.entry, "Change").Tooltip("Press the new keys (Esc: leave it, Backspace: none)").
			Label("Change " + r.title + "'s shortcut")
		if pj.recording("set.keys") == r.entry {
			change = zp.Button(t, "set.keys.change."+r.entry, "Cancel").Label("Cancel changing " + r.title + "'s shortcut")
		}
		row := zp.Row(label, keys, change,
			disable(zp.Button(t, "set.keys.reset."+r.id, "Reset").Tooltip("Its own shortcut again").Label("Reset "+r.title+"'s shortcut"), !set),
		).Gap(8).Align(zp.Center).Padding(3, 0)
		if pj.recording("set.keys") == r.entry && pj.rec.note != "" {
			row = zp.Col(row, zp.Text(pj.rec.note).Size(t.FontSize-1).Fg(t.TextDim).Padding(0, 0, 4, 0))
		}
		rows = append(rows, row)
	}
	head := zp.Row(zp.Text("Change a shortcut here, or in the command palette: select a command and press "+
		zp.ChordLabel("Ctrl+Enter")+". In Rex sessions these are over the server's init.lua.").Fg(t.TextDim).Grow(1).Shrink(1),
		disable(zp.Button(t, "set.keys.resetall", "Reset All").Shrink(0), changed == 0)).Gap(12).Align(zp.Center)
	return zp.Col(head, pj.section("Shortcuts", rows...)).Gap(4)
}

// keybindEvent handles the recorder's keys, and Settings › Keyboard's
// buttons.
func (pj *jumper) keybindEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.KeyRecorded:
		if r := pj.rec; r != nil && ((r.where == "palette" && pj.pal == nil) || (r.where == "set.keys" && !pj.prefs.open)) {
			pj.stopRecording() // its place has gone
			return true
		}
		return pj.keyRecorded(e)
	case zp.Click:
		if !pj.prefs.open || !strings.HasPrefix(e.ID, "set.keys.") {
			return false
		}
		switch rest := strings.TrimPrefix(e.ID, "set.keys."); {
		case rest == "resetall":
			pj.stopRecording()
			pj.change(func(s *Settings) { s.Keys = nil })
			pj.applyKeys()
			pj.saveSettings()
		case strings.HasPrefix(rest, "change."):
			entry := strings.TrimPrefix(rest, "change.")
			if pj.recording("set.keys") == entry {
				pj.stopRecording()
			} else {
				pj.recordFor("set.keys", entry)
			}
		case strings.HasPrefix(rest, "reset."):
			pj.stopRecording()
			pj.resetKeys(strings.TrimPrefix(rest, "reset."))
		default:
			return false
		}
		return true
	}
	return false
}
