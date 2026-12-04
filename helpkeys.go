package main

import (
	"slices"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
)

// The shortcut cheat sheet (Ctrl+?), and the tips shown once.

const cmdShortcuts = "shortcuts"

// keysSheet is the cheat sheet's: open, and what's searched for.
type keysSheet struct {
	open  bool
	query string
}

// otherLabels are the shortcuts the palette doesn't list.
var otherLabels = map[string][2]string{
	cmdSettings:      {"App", "Settings"},
	cmdPalette:       {"Window", "Command palette"},
	cmdShortcuts:     {"Window", "Keyboard Shortcuts"},
	cmdToggleSidebar: {"Window", "Show or hide the sidebar"},
	cmdQuit:          {"App", "Quit"},
	cmdUndoClose:     {"Tab", "Undo close"},
	cmdNextSpace:     {"Workspace", "Next workspace"},
	cmdPrevSpace:     {"Workspace", "Previous workspace"},
	cmdPaneLeft:      {"Pane", "Go to the pane on the left"},
	cmdPaneRight:     {"Pane", "Go to the pane on the right"},
	cmdPaneUp:        {"Pane", "Go to the pane above"},
	cmdPaneDown:      {"Pane", "Go to the pane below"},
	cmdZoomIn:        {"View", "Zoom In"},
	cmdZoomOut:       {"View", "Zoom Out"},
	cmdZoomReset:     {"View", "Reset Zoom"},
	cmdDevTools:      {"Pane", "Developer Tools (a web page's console)"},
}

// groupOrder is the order the cheat sheet's groups come in.
var groupOrder = []string{"Tab", "Pane", "Workspace", "Window", "View", "App"}

// keyHelp is the cheat sheet's list: every shortcut, with the palette's
// name for it (or otherLabels'), by group.
func (pj *jumper) keyHelp() []zp.ShortcutHelp {
	names := map[string][2]string{}
	for _, e := range pj.palEntries() {
		names[e.key] = [2]string{e.category, strings.TrimSuffix(e.title, "…")}
	}
	for id, l := range otherLabels {
		if _, ok := names[id]; !ok {
			names[id] = l
		}
	}
	help := zp.HelpFor(shortcuts, func(id string) (string, string) { return names[id][0], names[id][1] })
	slices.SortStableFunc(help, func(a, b zp.ShortcutHelp) int {
		return groupRank(a.Group) - groupRank(b.Group)
	})
	return help
}

func groupRank(group string) int {
	if i := slices.Index(groupOrder, group); i >= 0 {
		return i
	}
	return len(groupOrder)
}

// keysView is the cheat sheet.
func (pj *jumper) keysView() *zp.El {
	t := pj.ct
	var items []zp.ShortcutHelp
	if pj.keys.open {
		items = pj.keyHelp()
	}
	return zp.Modal(t, "keys", pj.keys.open, zp.ShortcutSheet(t, "keys", items, pj.keys.query))
}

// keysEvent handles the cheat sheet's events.
func (pj *jumper) keysEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.Click:
		if e.ID == "keys" || e.ID == "keys.close" {
			pj.keys.open = false
			pj.refocus()
			return true
		}
	case zp.TextChanged:
		if e.ID == "keys.search" {
			pj.keys.query = e.Text
			return true
		}
	}
	return false
}

// tipFilter is the tip on the tab filter; it shows once there are this
// many tabs, until it's dismissed or the filter's used.
const (
	tipFilter     = "tab-filter"
	tipFilterTabs = 4
)

// tipSeen reports whether the tip's been dismissed.
func (pj *jumper) tipSeen(tip string) bool {
	return slices.Contains(pj.settings.SeenTips, tip)
}

// seeTip puts the tip away for good.
func (pj *jumper) seeTip(tip string) {
	if pj.tipSeen(tip) {
		return
	}
	pj.change(func(s *Settings) { s.SeenTips = append(s.SeenTips, tip) })
	pj.saveSettings()
}

// filterTipDue reports whether the tab filter's tip shows: not yet put
// away, enough tabs to want it, the sidebar (and so the filter) showing,
// and nothing over the window.
func (pj *jumper) filterTipDue() bool {
	return !pj.tipSeen(tipFilter) && !pj.tabFilter.Open && !pj.tabFilter.Active() &&
		len(pj.space().tabs) >= tipFilterTabs && pj.sidebarShown() &&
		!pj.prefs.open && !pj.keys.open && pj.pal == nil
}

// filterTip puts the tab filter's tip on f (the filter) when it's due.
func (pj *jumper) filterTip(f *zp.El) *zp.El {
	if !pj.filterTipDue() {
		return f
	}
	return zp.Coachmark(pj.ct, f, zp.CoachSpec{
		ID: "tip." + tipFilter, Title: "Filter your tabs",
		Text: "Type part of a tab's title or folder to show only the tabs that match; Enter goes to the first. " +
			keysOf(cmdFilterTabs) + " opens it from anywhere.",
		Side: zp.SideAbove,
	})
}

// tipEvent handles the tips' buttons.
func (pj *jumper) tipEvent(ev zp.Event) bool {
	if c, ok := ev.(zp.Click); ok && c.ID == "tip."+tipFilter+".done" {
		pj.seeTip(tipFilter)
		return true
	}
	return false
}
