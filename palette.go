package main

import (
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
)

// The command palette (Ctrl+Shift+A), as PuddleJumper's: every action,
// filtered as you type (each word must appear in the title, category or
// keywords), the chosen one run as the palette closes.

type palState struct {
	query    string
	selected string // the selected entry's key
}

type palEntry struct {
	key      string // unique: the command, or kind and ID
	title    string
	category string
	keywords string
	keys     string // its shortcut, shown
	run      func()
}

// palEntries are the actions there are now, in order.
func (pj *jumper) palEntries() []palEntry {
	var es []palEntry
	rs := rexOf(pj.current())
	cmd := func(id, title, category, keywords string) {
		keys := keysOf(id)
		if rs != nil && rs.keymap.loaded { // the keys there, as the keymap has them
			for _, a := range appActions {
				if a.cmd == id {
					keys = keyDisplay(rs.keymap.keysFor(a.name))
				}
			}
		}
		es = append(es, palEntry{key: id, title: title, category: category, keywords: keywords,
			keys: keys, run: func() { pj.command(id) }})
	}
	add := func(key, title, category, keywords string, run func()) {
		es = append(es, palEntry{key: key, title: title, category: category, keywords: keywords, run: run})
	}

	cmd(cmdNewTab, "New Tab", "Tab", "open")
	for _, p := range pj.settings.Profiles {
		add("profile."+p.ID, "New Tab: "+p.Name, "Tab", "profile open", func() { pj.reportErr(pj.newTab(p.ID)) })
	}
	cmd(cmdCloseTab, "Close Tab", "Tab", "")
	cmd(cmdNextTab, "Next Tab", "Tab", "switch")
	cmd(cmdPrevTab, "Previous Tab", "Tab", "switch")
	if t := pj.current(); t != nil {
		add("rename", "Rename Tab…", "Tab", "name title", func() { pj.renaming = &renameDraft{tab: t, text: t.name} })
	}
	for i, t := range pj.space().tabs {
		if t == pj.current() {
			continue
		}
		add("tab."+t.id, "Go to Tab: "+tabTitle(t), "Tab", "switch show", func() { pj.show(i) })
	}

	cmd(cmdSplitRight, "Split Right", "Pane", "vertical new")
	cmd(cmdSplitDown, "Split Down", "Pane", "horizontal new")
	cmd(cmdClosePane, "Close Pane", "Pane", "")
	cmd(cmdFind, "Find…", "Pane", "search look for")
	cmd(cmdQuickView, "Quick View", "Pane", "preview file path show look open read")
	cmd(cmdShotRegion, "Screenshot Region…", "Pane", "capture image picture copy")
	cmd(cmdShotTerm, "Screenshot Terminal", "Pane", "capture image picture copy")
	cmd(cmdNextPane, "Next Pane", "Pane", "focus")
	cmd(cmdFilterTabs, "Filter Tabs…", "Window", "search find sidebar cards")
	cmd(cmdFocusToasts, "Go to Notification", "Window", "toast notice focus")
	cmd(cmdShortcuts, "Keyboard Shortcuts", "Window", "keys help cheat sheet")
	cmd(cmdAbout, "About PuddleJumper", "App", "version help credits")
	cmd(cmdPrevPane, "Previous Pane", "Pane", "focus")

	add("ws.new", "New Workspace…", "Workspace", "create", func() {
		pj.wsEdit = &wsDraft{colour: workspaceColours[len(pj.spaces)%len(workspaceColours)]}
	})
	add("ws.edit", "Edit Workspace…", "Workspace", "rename colour folder", func() {
		w := pj.space()
		pj.wsEdit = &wsDraft{ws: w, name: w.name, root: w.root, colour: w.colour}
	})
	if len(pj.spaces) > 1 {
		add("ws.close", "Close Workspace", "Workspace", "", func() { pj.spaceEvent(zp.Click{ID: "ws.close"}) })
		cmd(cmdNextSpace, "Next Workspace", "Workspace", "switch")
		cmd(cmdPrevSpace, "Previous Workspace", "Workspace", "switch")
	}
	for i, w := range pj.spaces {
		if i != pj.cur {
			add("ws.go."+w.id, "Go to Workspace: "+w.name, "Workspace", "switch", func() { pj.switchTo(i) })
		}
	}

	if p := pj.focused(); p != nil {
		es = append(es,
			palEntry{key: "copy", title: "Copy", category: "Edit", keywords: "clipboard selection", keys: "Ctrl+Shift+C", run: func() { pj.win.Copy(p.id) }},
			palEntry{key: "paste", title: "Paste", category: "Edit", keywords: "clipboard", keys: "Ctrl+Shift+V", run: func() { pj.win.Paste(p.id) }})
	}
	cmd(cmdToggleSidebar, map[bool]string{true: "Tab Strip Instead of Sidebar", false: "Thumbnail Sidebar"}[pj.sidebarShown()], "View", "tabs layout hide show")
	compact := "Compact Sidebar"
	if pj.settings.Compact {
		compact = "Full Sidebar Cards"
	}
	add("compact", compact, "View", "cards thumbnails dense small", func() {
		pj.change(func(s *Settings) { s.Compact = !s.Compact })
		pj.saveSettings()
	})
	for _, g := range groupBys {
		if g.Value != pj.settings.GroupBy {
			add("group."+g.Value, "Group Sidebar By: "+g.Label, "View", "cards headers", func() {
				pj.change(func(s *Settings) { s.GroupBy = g.Value })
				pj.saveSettings()
			})
		}
	}
	cmd(cmdZoomIn, "Zoom In", "View", "font size bigger larger")
	cmd(cmdZoomOut, "Zoom Out", "View", "font size smaller")
	cmd(cmdZoomReset, "Reset Zoom", "View", "font size")
	if len(pj.rex) > 0 {
		cmd(cmdResendScripts, "Resend Rex Scripts", "Rex", "lua client scripts set_script keys")
	}
	cmd(cmdSettings, "Settings…", "App", "preferences options profiles scheme font")
	cmd(cmdQuit, "Quit", "App", "exit close")
	return append(es, pj.rexPalEntries()...)
}

// tabTitle is what a tab's card is labelled.
func tabTitle(t *tab) string {
	switch {
	case t.name != "":
		return t.name
	case t.focus != nil && t.focus.title != "":
		return t.focus.title
	}
	return "shell"
}

// palMatches are the entries matching the query.
func palMatches(es []palEntry, query string) []palEntry {
	words := strings.Fields(strings.ToLower(query))
	var out []palEntry
	for _, e := range es {
		hay := strings.ToLower(e.title + " " + e.category + " " + e.keywords)
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(hay, w)
		}
		if ok {
			out = append(out, e)
		}
	}
	return out
}

func (pj *jumper) paletteView() *zp.El {
	p := pj.pal
	if p == nil {
		p = &palState{}
	}
	spec := zp.PaletteSpec{Placeholder: "Type to find an action", Query: p.query, Selected: p.selected,
		Empty: "No matching actions"}
	if pj.pal != nil {
		for _, e := range palMatches(pj.palEntries(), p.query) {
			hint := e.category
			if e.keys != "" {
				hint += "    " + e.keys
			}
			spec.Items = append(spec.Items, zp.PaletteItem{Key: e.key, Label: e.title, Hint: hint})
		}
		if len(spec.Items) > 0 && !hasItem(spec.Items, p.selected) {
			spec.Selected = spec.Items[0].Key
		}
	}
	return zp.Palette(pj.theme, "palette", pj.pal != nil, spec)
}

func hasItem(items []zp.PaletteItem, key string) bool {
	for _, it := range items {
		if it.Key == key {
			return true
		}
	}
	return false
}

// paletteEvent handles the palette's events; it reports whether ev was
// one.
func (pj *jumper) paletteEvent(ev zp.Event) bool {
	p := pj.pal
	if p == nil {
		return false
	}
	switch e := ev.(type) {
	case zp.TextChanged:
		if e.ID != "palette.query" {
			return false
		}
		p.query, p.selected = e.Text, ""
	case zp.Selected:
		if e.ID != "palette" {
			return false
		}
		p.selected = e.Value
	case zp.Activated:
		if e.ID != "palette" {
			return false
		}
		pj.runPalette(e.Value)
	case zp.Submit:
		if e.ID != "palette.query" {
			return false
		}
		pj.runPalette(p.selected)
	case zp.Click:
		if e.ID != "palette" {
			return false
		}
		pj.pal = nil
		pj.refocus()
	default:
		return false
	}
	return true
}

// runPalette closes the palette and runs the entry with this key (the
// first match if it's "").
func (pj *jumper) runPalette(key string) {
	ms := palMatches(pj.palEntries(), pj.pal.query)
	pj.pal = nil
	pj.refocus()
	for _, e := range ms {
		if e.key == key || key == "" {
			e.run()
			return
		}
	}
}

// keysOf is the first shortcut for a command, written out.
func keysOf(id string) string {
	for _, s := range shortcuts {
		if s.ID != id {
			continue
		}
		var parts []string
		if s.Mods&zp.ModCtrl != 0 {
			parts = append(parts, "Ctrl")
		}
		if s.Mods&zp.ModAlt != 0 {
			parts = append(parts, "Alt")
		}
		if s.Mods&zp.ModShift != 0 {
			parts = append(parts, "Shift")
		}
		var k string
		switch s.Key {
		case zp.KeyTab:
			k = "Tab"
		case zp.KeyPageUp:
			k = "PgUp"
		case zp.KeyPageDown:
			k = "PgDown"
		case zp.KeyLeft:
			k = "←"
		case zp.KeyRight:
			k = "→"
		case zp.KeyUp:
			k = "↑"
		case zp.KeyDown:
			k = "↓"
		default:
			k = strings.ToUpper(string(rune(s.Key)))
		}
		return strings.Join(append(parts, k), "+")
	}
	return ""
}
