package main

import (
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
)

// The menu bar, as PuddleJumper's, in the desktop's global menu (KDE
// Plasma's panel): File, Edit, View, Workspace, tmux and Help. Servers
// come with remote sessions.

// menuBar is the menus as things are now, and what each item runs.
func (pj *jumper) menuBar() ([]zp.MenuBarItem, map[string]func()) {
	runs := map[string]func(){}
	item := func(id, label string, run func()) zp.MenuBarItem {
		runs[id] = run
		return zp.MenuBarItem{ID: id, Label: label}
	}
	cmd := func(id, label string) zp.MenuBarItem {
		it := item("cmd."+id, label, func() { pj.command(id) })
		it.Shortcut = menuKeys(id)
		return it
	}
	check := func(it zp.MenuBarItem, on bool) zp.MenuBarItem {
		it.Check, it.Checked = zp.MenuCheckBox, on
		return it
	}
	radio := func(it zp.MenuBarItem, on bool) zp.MenuBarItem {
		it.Check, it.Checked = zp.MenuCheckRadio, on
		return it
	}
	disabled := func(it zp.MenuBarItem, off bool) zp.MenuBarItem {
		it.Disabled = off
		return it
	}
	// role: where macOS shows it (its app menu); elsewhere where it is.
	role := func(it zp.MenuBarItem, r zp.MenuBarRole) zp.MenuBarItem {
		it.Role = r
		return it
	}
	sep := zp.MenuBarItem{Separator: true}
	t := pj.current()
	none := t == nil

	var profiles []zp.MenuBarItem
	for _, p := range pj.settings.Profiles {
		label := strings.ReplaceAll(p.Name, "&", "&&")
		if p.ID == pj.settings.DefaultProfile {
			label += "  ★"
		}
		profiles = append(profiles, item("profile."+p.ID, label, func() { pj.reportErr(pj.newTab(p.ID)) }))
	}
	needy := pj.nextNeedingYou()
	file := zp.MenuBarItem{Label: "&File", Items: []zp.MenuBarItem{
		cmd(cmdNewTab, "&New Tab"),
		{Label: "New Tab &with Profile", Items: profiles},
		item("rex.newtab", "New &Rex Tab…", pj.newRexTab),
		sep,
		disabled(cmd(cmdCloseTab, "&Close Tab"), none),
		disabled(item("rename", "&Rename Tab…", func() {
			if t := pj.current(); t != nil {
				pj.askRename(t, t.name)
			}
		}), none),
		cmd(cmdNextTab, "&Next Tab"),
		cmd(cmdPrevTab, "&Previous Tab"),
		disabled(item("needy", "Next Tab Needing &You", func() {
			if t := pj.nextNeedingYou(); t != nil {
				pj.goToTab(t.id)
			}
		}), needy == nil),
		sep,
		role(cmd(cmdSettings, "&Settings…"), zp.MenuRoleSettings),
		sep,
		cmd(cmdQuit, "&Quit"),
	}}

	paneAction := func(id, label, keys string, f func(p *pane)) zp.MenuBarItem {
		it := item(id, label, func() {
			if p := pj.focused(); p != nil {
				f(p)
			}
			pj.refocus()
		})
		it.Shortcut = keys
		return disabled(it, none)
	}
	edit := zp.MenuBarItem{Label: "&Edit", Items: []zp.MenuBarItem{
		paneAction("copy", "&Copy", "Ctrl+Shift+C", func(p *pane) { pj.win.Copy(p.id) }),
		paneAction("paste", "&Paste", "Ctrl+Shift+V", func(p *pane) { pj.win.Paste(p.id) }),
		sep,
		disabled(cmd(cmdFind, "&Find…"), none),
		disabled(cmd(cmdQuickView, "&Quick View"), none),
		disabled(cmd(cmdDevTools, "&Developer Tools"), pj.focused() == nil || pj.focused().web == nil),
		sep,
		disabled(cmd(cmdShotRegion, "Screenshot &Region…"), none),
		disabled(cmd(cmdShotTerm, "Screenshot &Terminal"), none),
	}}

	var groups []zp.MenuBarItem
	for _, g := range groupBys {
		groups = append(groups, radio(item("group."+g.Value, "&"+g.Label, func() {
			pj.change(func(s *Settings) { s.GroupBy = g.Value })
			pj.saveSettings()
		}), g.Value == pj.settings.GroupBy))
	}
	view := zp.MenuBarItem{Label: "&View", Items: []zp.MenuBarItem{
		disabled(cmd(cmdSplitRight, "Split &Right"), none),
		disabled(cmd(cmdSplitDown, "Split &Down"), none),
		disabled(cmd(cmdClosePane, "C&lose Pane"), none),
		disabled(cmd(cmdUndoClose, "&Undo Close"), pj.undoable() == nil),
		disabled(cmd(cmdNextPane, "Ne&xt Pane"), none),
		disabled(cmd(cmdPrevPane, "Pre&vious Pane"), none),
		sep,
		check(cmd(cmdToggleSidebar, "&Thumbnail Sidebar"), pj.sidebarShown()),
		check(item("compact", "&Compact Sidebar", func() {
			pj.change(func(s *Settings) { s.Compact = !s.Compact })
			pj.saveSettings()
		}), pj.settings.Compact),
		{Label: "&Group Sidebar By", Items: groups},
		sep,
		cmd(cmdZoomIn, "Zoom &In"),
		cmd(cmdZoomOut, "Zoom &Out"),
		cmd(cmdZoomReset, "Reset &Zoom"),
	}}

	several := len(pj.spaces) > 1
	ws := zp.MenuBarItem{Label: "&Workspace", Items: []zp.MenuBarItem{
		item("ws.new", "&New Workspace…", func() {
			pj.wsEdit = &wsDraft{colour: workspaceColours[len(pj.spaces)%len(workspaceColours)]}
		}),
		item("ws.edit", "&Edit Workspace…", func() {
			w := pj.space()
			pj.wsEdit = &wsDraft{ws: w, name: w.name, root: w.root, colour: w.colour}
		}),
		disabled(item("ws.close", "&Close Workspace", func() { pj.spaceEvent(zp.Click{ID: "ws.close"}) }), !several),
		sep,
		disabled(cmd(cmdNextSpace, "Ne&xt Workspace"), !several),
		disabled(cmd(cmdPrevSpace, "Pre&vious Workspace"), !several),
		sep,
	}}
	for i, w := range pj.spaces {
		ws.Items = append(ws.Items, radio(item("ws.go."+w.id, strings.ReplaceAll(w.name, "&", "&&"), func() {
			if i < len(pj.spaces) && i != pj.cur {
				pj.switchTo(i)
			}
		}), i == pj.cur))
	}

	tmuxMenu := pj.tmuxMenu(item)
	servers := pj.serversMenu(item)
	help := zp.MenuBarItem{Label: "&Help", Items: []zp.MenuBarItem{
		cmd(cmdPalette, "Command &Palette…"),
		sep,
		role(cmd(cmdAbout, "&About PuddleJumper"), zp.MenuRoleAbout),
	}}
	return []zp.MenuBarItem{file, edit, view, ws, servers, tmuxMenu, help}, runs
}

// nextNeedingYou is the first tab, after the one shown, whose program
// waits on the user or finished or failed: what "Next Tab Needing You"
// goes to.
func (pj *jumper) nextNeedingYou() *tab {
	items := pj.inbox()
	cur := pj.current()
	at := -1
	for i, it := range items {
		if it.tab == cur {
			at = i
		}
	}
	for k := 1; k <= len(items); k++ {
		if t := items[(at+k+len(items))%len(items)].tab; t != cur {
			return t
		}
	}
	return nil
}

// menuKeys is a command's shortcut as a menu shows it: keysOf's, with
// key names a desktop's menu can read in place of arrows.
func menuKeys(id string) string {
	return strings.NewReplacer("←", "Left", "→", "Right", "↑", "Up", "↓", "Down").Replace(keysOf(id))
}

// syncMenuBar hands the window its menus as things are now.
func (pj *jumper) syncMenuBar() {
	items, runs := pj.menuBar()
	pj.menuRuns = runs
	pj.win.SetGlobalMenu(items)
}

// menuEvent runs a chosen menu item; it reports whether ev was one.
func (pj *jumper) menuEvent(ev zp.Event) bool {
	e, ok := ev.(zp.MenuChosen)
	if !ok {
		return false
	}
	if run := pj.menuRuns[e.ID]; run != nil {
		run()
	}
	return true
}
