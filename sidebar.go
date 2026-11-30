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
// Local tabs and tmux so far; ssh and Rex add their own.
func (pj *jumper) cardGroup(t *tab) (key, name string, icon *zp.IconImage) {
	if s := t.tmux; s != nil {
		switch pj.settings.GroupBy {
		case "kind":
			return "kind:tmux", "tmux", iconTmux
		case "session":
			return "session:tmux:" + s.label, s.label, iconTmux
		case "host":
			if s.host != "" {
				return "host:" + s.host, s.host, iconTmux
			}
			return "host:", "This computer", iconLocal
		}
		return "", "", nil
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

// sidebarCards are the current workspace's cards, under group headers
// when there's more than one group.
func (pj *jumper) sidebarCards() []*zp.El {
	w := pj.space()
	type group struct {
		key, name string
		icon      *zp.IconImage
		cards     []*zp.El
	}
	var groups []*group
	byKey := map[string]*group{}
	for i, tb := range w.tabs {
		key, name, icon := pj.cardGroup(tb)
		g := byKey[key]
		if g == nil {
			g = &group{key: key, name: name, icon: icon}
			byKey[key] = g
			groups = append(groups, g)
		}
		shown := i == w.active
		if pj.settings.Compact {
			g.cards = append(g.cards, pj.compactCard(tb, shown))
		} else {
			g.cards = append(g.cards, pj.card(tb, shown))
		}
	}
	if len(groups) <= 1 { // headers only say something with two or more
		if len(groups) == 0 {
			return nil
		}
		return groups[0].cards
	}
	var out []*zp.El
	for _, g := range groups {
		out = append(out, pj.groupHeader(g.key, g.name, g.icon, len(g.cards)))
		if !pj.collapsed[g.key] {
			out = append(out, g.cards...)
		}
	}
	return out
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
