package main

import (
	"fmt"

	zp "github.com/undefinedopcode/zeropoint"
)

// The sidebar's cards: full, or compact (PuddleJumper's
// docs/compact-sidebar.md: a small thumbnail with the details beside it),
// and grouped under headers by session, host or kind of tab.

// Compact cards' thumbnails: a fixed height, the width the terminal
// area's shape gives, held between two bounds.
const (
	compactThumbH    = 40
	compactThumbMinW = 48
	compactThumbMaxW = 80
	compactNarrow    = 220 // a sidebar narrower crops its thumbnails
)

// groupBys are the ways cards can be grouped, as PuddleJumper's.
var groupBys = []zp.Option{
	{Value: "", Label: "Nothing"},
	{Value: "session", Label: "Session"},
	{Value: "host", Label: "Host"},
	{Value: "kind", Label: "Kind of tab"},
}

// cardGroup is the group a tab's card goes in: its key, name and icon.
// A remote session's tabs go in its groups.
func (pj *jumper) cardGroup(t *tab) (key, name string, icon *zp.IconImage) {
	if s := t.remote; s != nil {
		return s.group(pj.settings.GroupBy)
	}
	switch pj.settings.GroupBy {
	case "kind":
		return "kind:local", "Local", iconLocal
	case "session":
		return "session:local", "Local", iconLocal
	case "host":
		return "host:", "This computer", iconLocal
	}
	return "", "", nil
}

// nav is the current workspace's tabs as the Shell's: drawn as cards in
// the sidebar (or, closed, tabs along the top: whichever's shown; draw
// false for neither, to read events), under group headers when there's
// more than one group.
func (pj *jumper) nav(draw bool) zp.Nav {
	w := pj.space()
	n := zp.Nav{ID: "cards", Reorderable: true}
	// The sidebar's filter, while it's shown: the cards it matches, by
	// what they say; dragging is off (they'd move among those shown).
	filter := pj.sidebarShown() && pj.tabFilter.Active()
	if filter {
		n.Reorderable = false
	}
	if w.active >= 0 && w.active < len(w.tabs) {
		n.Selected = w.tabs[w.active].id
	}
	type group struct {
		key, name string
		icon      *zp.IconImage
		n         int
	}
	var groups []*group
	byKey := map[string]*group{}
	tw := pj.stripTabW(len(w.tabs))
	for i, tb := range w.tabs {
		if filter && !pj.tabFilter.Matches(tabTitle(tb), tabDetail(tb)) {
			continue
		}
		key, name, icon := pj.cardGroup(tb)
		g := byKey[key]
		if g == nil {
			g = &group{key: key, name: name, icon: icon}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.n++
		it := zp.NavItem{ID: tb.id, Section: key}
		if draw {
			shown := i == w.active
			switch {
			case !pj.sidebarShown():
				it.Tab = pj.stripTab(tb, shown, tw)
			case pj.settings.Compact:
				it.Row = pj.compactCard(tb, shown)
			default:
				it.Row = pj.card(tb, shown)
			}
		}
		n.Items = append(n.Items, it)
	}
	if len(groups) >= 2 { // headers only say something with two or more
		for _, g := range groups {
			sec := zp.NavSection{Key: g.key, Label: g.name, Collapsed: pj.collapsed[g.key] && !filter}
			if draw {
				sec.Header = pj.groupHeader(g.key, g.name, g.icon, g.n)
			}
			n.Sections = append(n.Sections, sec)
		}
	}
	return n
}

// groupHeader is a group's: a chevron that folds it, its icon and name,
// and how many cards it has.
func (pj *jumper) groupHeader(key, name string, icon *zp.IconImage, n int) *zp.El {
	t := pj.ct
	chevron := zp.IconChevronDown
	if pj.collapsed[key] {
		chevron = zp.IconChevronRight
	}
	row := zp.Row(zp.Icon(chevron, 12).Fg(t.TextDim))
	if icon != nil {
		row.Kids(zp.Icon(icon, 14).Fg(t.TextDim))
	}
	return row.Kids(
		zp.Text(name).Bold().Size(12).Ellipsis().Shrink(1).MinW(zp.Px(0)),
		zp.Spacer(),
		zp.Text(fmt.Sprint(n)).Size(11).Fg(t.TextDim),
	).ID("group."+key).Align(zp.Center).Gap(6).Padding(4, 6).Radius(5).Cursor(zp.CursorPointer).
		Hover(func(s *zp.Style) { s.Background = t.Hover })
}

// compactThumbW is a compact thumbnail's width.
func (pj *jumper) compactThumbW() float32 {
	if pj.settings.SidebarWidth < compactNarrow {
		return compactThumbMinW
	}
	areaW := pj.winW - pj.settings.SidebarWidth - sidebarPad
	areaH := pj.winH - sidebarPad
	if areaW <= 0 || areaH <= 0 {
		return 64
	}
	return max(compactThumbMinW, min(compactThumbH*areaW/areaH, compactThumbMaxW))
}

// compactCard is a tab's card in compact mode: the thumbnail at the
// left; beside it the title, and a line with the program's status (it
// takes the line's start: there's no room for the pill) and the detail.
func (pj *jumper) compactCard(tb *tab, shown bool) *zp.El {
	t := pj.paneChrome(tb.focus)
	title := []*zp.El{
		zp.Icon(protocolIcon(tb.focus), 13).Shrink(0),
		zp.Text(tabTitle(tb)).Size(12).Bold().Ellipsis().Grow(1).MinW(zp.Px(0)),
	}
	if tb.unseen {
		title = append(title, zp.Dot(t.Accent, 7).Tooltip("Output since you last looked"))
	}
	var sub []*zp.El
	detail := tabDetail(tb)
	tip := tabTitle(tb)
	if r := tabStatus(tb); r != nil {
		c := statusColour(r, t.Accent)
		sub = append(sub, zp.Dot(c, 6), zp.Text(statusLabel(r)).Size(11).Fg(c).Shrink(0))
		if detail != "" {
			detail = "· " + detail
		}
		tip += "\n" + statusLabel(r)
		if r.msg != "" {
			tip += ": " + r.msg
		}
	}
	sub = append(sub, zp.Text(detail).Size(11).Fg(t.TextDim).Ellipsis().Shrink(1).MinW(zp.Px(0)))

	card := zp.Row(
		// Not growing: a short title would leave it room to (thumbnails
		// all of a size, as PuddleJumper's).
		pj.thumb(tb, tb.root).W(zp.Px(pj.compactThumbW())).H(zp.Px(compactThumbH)).Grow(0).Shrink(0),
		zp.Col(
			zp.Row(title...).Align(zp.Center).Gap(5),
			zp.Row(sub...).Align(zp.Center).Gap(4),
		).Gap(3).Grow(1).MinW(zp.Px(0)),
		zp.IconButton(t, tb.id+".close-tab", zp.IconClose).Size(12).
			Class("card-close").Transition(t.Transition).Tooltip("Close tab (Ctrl+Shift+W)"),
	).ID(tb.id+".card").Class("card").Align(zp.Center).Gap(8).Padding(6).Radius(6).
		Border(2, zp.Transparent).Cursor(zp.CursorPointer).Bg(t.Surface).Transition(t.Transition / 2).
		Tooltip(tip)
	pj.cardState(card, tb, shown)
	return card
}

// Dragging the cards to reorder the tabs, and the sidebar's edge to size
// it, as PuddleJumper's.

const (
	sidebarDefaultW = 220
	sidebarHideW    = 100 // dragged narrower than this, it hides
)

// sidebarState is the sidebar's state for the Shell, from the settings.
func (pj *jumper) sidebarState() *zp.SidebarState {
	s := &pj.sb
	s.ID, s.MinW, s.MaxW, s.DefaultW, s.CloseW = "sidebar", 140, 600, sidebarDefaultW, sidebarHideW
	s.Open, s.Width = pj.sidebarShown(), pj.settings.SidebarWidth
	return s
}

// orderTabs puts w's tabs in this order (by ID): the one shown stays
// shown.
func (pj *jumper) orderTabs(w *workspace, order []string) {
	if len(order) != len(w.tabs) {
		return
	}
	var shown *tab
	if w.active >= 0 && w.active < len(w.tabs) {
		shown = w.tabs[w.active]
	}
	byID := map[string]*tab{}
	for _, t := range w.tabs {
		byID[t.id] = t
	}
	tabs := make([]*tab, 0, len(order))
	for _, id := range order {
		if t := byID[id]; t != nil {
			tabs = append(tabs, t)
		}
	}
	if len(tabs) != len(w.tabs) {
		return
	}
	w.tabs = tabs
	for i, t := range w.tabs {
		if t == shown {
			w.active = i
		}
	}
}

// tabsEvent handles the sidebar's edge (sizing it; into the window's
// edge it hides, keeping its width; a double click resets it), dragging
// cards and tabs to reorder them, and a double click on the tabs' empty
// end (a new tab); it reports whether ev was one of theirs.
func (pj *jumper) tabsEvent(ev zp.Event) bool {
	if pj.tabFilterEvent(ev) {
		return true
	}
	if s := pj.sidebarState(); s.Event(ev) {
		open, width := s.Open, s.Width
		pj.change(func(st *Settings) { st.SidebarWidth = width })
		if open != pj.sidebarShown() { // the edge dragged shut, or the toggle
			pj.toggleSidebar() // saves
		}
		if d, ok := ev.(zp.Drag); !ok || d.Phase == zp.DragEnd {
			pj.saveSettings()
		}
		return true
	}
	if e, ok := pj.nav(false).Event(ev); ok {
		switch w, i := pj.tabOf(e.Item); e.Kind {
		case zp.NavMove:
			pj.orderTabs(pj.space(), e.Order)
		case zp.NavSelect: // a strip tab (the cards are the app's own)
			if w == pj.space() {
				pj.show(i)
			}
		case zp.NavClose:
			if w != nil {
				pj.closeTab(w.tabs[i])
			}
		}
		return true
	}
	if c, ok := ev.(zp.Click); ok && c.ID == "cards.tabs" {
		if c.Count == 2 {
			pj.command(cmdNewTab)
		}
		return true
	}
	return false
}

// cmdFilterTabs opens the sidebar's filter (and the sidebar, if it's
// the tab strip), the keyboard in it.
const cmdFilterTabs = "filter-tabs"

func (pj *jumper) openTabFilter() {
	if !pj.sidebarShown() {
		pj.toggleSidebar()
	}
	pj.tabFilter.ID = "tabfilter"
	pj.tabFilter.Open = true
	pj.focusTo = pj.tabFilter.ID
	pj.seeTip(tipFilter)
}

// tabFilterEvent is the sidebar's filter: opened, typed in, cleared;
// Enter goes to the first card it shows, and clears it.
func (pj *jumper) tabFilterEvent(ev zp.Event) bool {
	f := &pj.tabFilter
	f.ID = "tabfilter"
	if e, ok := ev.(zp.Submit); ok && e.ID == f.ID {
		if n := pj.nav(false); len(n.Items) > 0 {
			pj.goToTab(n.Items[0].ID)
		}
		f.Open, f.Query = false, ""
		pj.refocus()
		return true
	}
	if !f.Event(ev) {
		return false
	}
	if c, ok := ev.(zp.Click); ok && c.ID == f.ID+".clear" {
		pj.refocus()
	}
	if c, ok := ev.(zp.Click); ok && c.ID == f.ID+".open" {
		pj.seeTip(tipFilter) // found it
	}
	return true
}
