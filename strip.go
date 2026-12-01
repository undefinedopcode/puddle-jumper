package main

import (
	zp "github.com/undefinedopcode/zeropoint"
)

// The tab strip, PuddleJumper's "standard" tab layout: with the sidebar
// hidden, the tabs as a row of cards along the top, drawn as the
// sidebar's are but without previews; then New Tab, and a list of every
// tab. The workspace switcher leads it.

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

// tabStrip is the strip along the top.
func (pj *jumper) tabStrip() *zp.El {
	t := pj.ct
	w := pj.space()
	tw := pj.stripTabW(len(w.tabs))
	var tabs []*zp.El
	var all []*zp.El
	for i, tb := range w.tabs {
		tabs = append(tabs, pj.stripTab(tb, i == w.active, tw).Key(tb.id))
		all = append(all, zp.MenuItem(pj.theme, "strip.go."+tb.id, tabTitle(tb), ""))
	}
	listAll := zp.IconButton(t, "strip.all", zp.IconChevronDown).Tooltip("All tabs").
		Popover(pj.stripMenu, zp.Menu(pj.theme, all...).MinW(zp.Px(240)))
	if pj.stripMenu {
		listAll.Bg(t.Pressed)
	}
	return zp.Row(
		pj.spaceHeader().Shrink(0),
		zp.Scroll(zp.Row(zp.Row(tabs...).ID("cards").Gap(4).Align(zp.Center).Reorderable(),
			// The empty end: a double click opens a tab.
			zp.Row().ID("strip.end").Grow(1).Self(zp.Stretch)).Align(zp.Center).H(zp.Px(40))).ScrollAxes(true, false).Grow(1).MinW(zp.Px(0)).H(zp.Px(40)),
		zp.IconButton(t, "sidebar.new", iconNew).Tooltip("New tab ("+keysOf(cmdNewTab)+")"),
		listAll,
	).Align(zp.Center).Gap(6).Padding(4, sidebarPad, 4, sidebarPad).Shrink(0)
}

// stripTab is a tab in the strip: the protocol icon, the title, a dot
// for its program's status or unseen output, and close on hover.
func (pj *jumper) stripTab(tb *tab, shown bool, w float32) *zp.El {
	t := pj.paneChrome(tb.focus)
	row := []*zp.El{
		zp.Icon(protocolIcon(tb.focus), 14).Shrink(0),
		zp.Text(tabTitle(tb)).Size(12).Ellipsis().Grow(1).MinW(zp.Px(0)),
	}
	tip := tabTitle(tb)
	switch r := tabStatus(tb); {
	case r != nil:
		row = append(row, zp.Dot(statusColour(r, t.Accent), 7))
		tip += "\n" + statusLabel(r)
	case tb.unseen:
		row = append(row, zp.Dot(t.Accent, 7))
	}
	row = append(row, zp.IconButton(t, tb.id+".close-tab", zp.IconClose).Size(11).W(zp.Px(18)).H(zp.Px(18)).
		Class("card-close").Transition(t.Transition).Tooltip("Close tab ("+keysOf(cmdCloseTab)+")"))
	if shown {
		row[1].Bold()
	}
	card := zp.Row(row...).ID(tb.id+".card").Class("card").Align(zp.Center).Gap(6).
		W(zp.Px(w)).H(zp.Px(32)).Padding(0, 6, 0, 10).Radius(6).Border(2, zp.Transparent).
		Cursor(zp.CursorPointer).Bg(t.Surface).Transition(t.Transition / 2).Tooltip(tip)
	pj.cardState(card, tb, shown)
	return card
}
