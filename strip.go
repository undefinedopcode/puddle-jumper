package main

import (
	zp "github.com/undefinedopcode/zeropoint"
)

// The tab strip, PuddleJumper's "standard" tab layout: with the sidebar
// hidden, the Shell shows the tabs as a row of cards along the top, drawn
// as the sidebar's are but without previews; then New Tab, and a list of
// every tab. The workspace switcher leads it.

const cmdToggleSidebar = "toggle-sidebar"

// Tab widths in the strip: they share the room, within these.
const (
	stripTabMin = 110
	stripTabMax = 220
)

var iconSidebar = lucide("panel-left")

// sidebarShown says whether the tabs are in the sidebar (or the strip).
func (pj *jumper) sidebarShown() bool { return pj.settings.TabLayout != "standard" }

func (pj *jumper) toggleSidebar() {
	pj.change(func(s *Settings) {
		if s.TabLayout == "standard" {
			s.TabLayout = "thumbnails"
		} else {
			s.TabLayout = "standard"
		}
	})
	pj.saveSettings()
}

// stripTabW is a strip tab's width, n tabs sharing the window's.
func (pj *jumper) stripTabW(n int) float32 {
	room := pj.winW - 2*sidebarPad - 240 // the switcher, New Tab and the list
	if n == 0 || room <= 0 {
		return stripTabMax
	}
	return max(stripTabMin, min(room/float32(n), stripTabMax))
}

// stripEnd is what follows the tabs along the top: New Tab, and a list
// of every tab.
func (pj *jumper) stripEnd() *zp.El {
	t := pj.ct
	var all []*zp.El
	for _, tb := range pj.space().tabs {
		all = append(all, zp.MenuItem(pj.theme, "strip.go."+tb.id, tabTitle(tb), ""))
	}
	listAll := zp.IconButton(t, "strip.all", zp.IconChevronDown).Tooltip("All tabs").
		Popover(pj.stripMenu, zp.Menu(pj.theme, all...).MinW(zp.Px(240)))
	if pj.stripMenu {
		listAll.Bg(t.Pressed)
	}
	return zp.Row(zp.IconButton(t, "sidebar.new", iconNew).Tooltip("New tab ("+keysOf(cmdNewTab)+")"), listAll).
		Gap(6).Align(zp.Center)
}

// stripTab is a tab in the strip: zeropoint's (NavTab), with the
// protocol icon, the title, a dot for its program's status or unseen
// output, and close; and the card's menu, bell and waiting pulse. Its ID
// is the card's, for the menu; choosing and closing it are Nav events.
func (pj *jumper) stripTab(tb *tab, shown bool, w float32) *zp.El {
	t := pj.ct
	it := zp.NavItem{ID: tb.id, Label: tabTitle(tb), Icon: protocolIcon(tb.focus), Closable: true, Tooltip: tabTitle(tb)}
	switch r := tabStatus(tb); {
	case r != nil:
		it.Dot = statusColour(r, t.Accent)
		it.Tooltip += "\n" + statusLabel(r)
	case tb.unseen && !shown:
		it.Dot = t.Accent
	}
	tab := zp.NavTab(t, "cards", it, shown).ID(tb.id + ".card").W(zp.Px(w))
	pulse := "" // "" when it isn't waiting: the pulse stops
	if blocked(tb) {
		pulse = countTrigger(tb.blockN)
	}
	return tab.Effect(countTrigger(tb.bellN), bellGlow()).Effect(pulse, waitPulse(waitColour)).
		ContextMenu(func() *zp.El { return pj.cardMenu(tb) })
}
