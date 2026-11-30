package main

import (
	zp "github.com/undefinedopcode/zeropoint"
)

// view is the window's content: the sidebar of tab cards, and the
// terminals (all of them, the others hidden, so they keep running and
// reporting).
func (pj *jumper) view() *zp.El {
	t := pj.theme
	var cards, panes []*zp.El
	for i, tb := range pj.tabs {
		cards = append(cards, pj.card(i, tb))
		panes = append(panes, zp.Terminal(t, tb.id, tb.term).
			Scheme(pj.scheme).Font(pj.font).Size(pj.size).
			Grow(1).Padding(8, 12).Radius(10).
			Hidden(i != pj.active).AutoFocus())
	}
	cards = append(cards, zp.Row(
		zp.IconButton(t, "new", zp.IconPlus).Tooltip("New tab (Ctrl+Shift+T)"),
	).Justify(zp.Center))

	sidebar := zp.Scroll(zp.Col(cards...).Gap(8).Padding(10)).W(zp.Px(220))
	return zp.Row(
		sidebar,
		zp.Stack(panes...).Grow(1).Margin(0, 10, 10, 0),
	).Grow(1)
}

// card is a tab's place in the sidebar: a live thumbnail and its title.
func (pj *jumper) card(i int, tb *tab) *zp.El {
	t := pj.theme
	title := tb.title
	if title == "" {
		title = "shell"
	}
	card := zp.Col(
		zp.TerminalPreview(t, tb.term).H(zp.Px(104)).Radius(6),
		zp.Row(
			zp.Text(title).Size(12).Ellipsis().Grow(1).MinW(zp.Px(0)),
			zp.IconButton(t, tb.id+".close", zp.IconClose).Size(12).Tooltip("Close tab (Ctrl+Shift+W)"),
		).Align(zp.Center).Gap(4),
	).ID(tb.id + ".card").Gap(6).Padding(8).Radius(10).Cursor(zp.CursorPointer)
	if i == pj.active {
		card.Bg(t.Surface).Border(1, t.Accent.WithAlpha(0.6))
	}
	return card
}
