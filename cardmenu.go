package main

import (
	"slices"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
)

// A tab card's context menu, as PuddleJumper's: Rename…, Close Tab,
// Close Other Tabs, Move to Workspace (another, or a new one) and New Tab.
// zeropoint opens and closes it (El.ContextMenu); its items' clicks are
// for the tab it opened on.

// cardMenu is the menu for tb's card.
func (pj *jumper) cardMenu(tb *tab) *zp.El {
	t := pj.theme
	w, _ := pj.tabOf(tb.id)
	others := disable(zp.MenuItem(t, "cm.others", "Close Other Tabs", ""), w == nil || len(w.tabs) < 2)
	items := []*zp.El{
		zp.MenuItem(t, "cm.rename", "Rename…", ""),
		zp.MenuSeparator(t),
		zp.MenuItem(t, "cm.close", "Close Tab", "Ctrl+Shift+W"),
		others,
		zp.MenuSeparator(t),
		zp.Text("Move to Workspace").Fg(t.TextDim).Size(t.FontSize-1).Padding(4, 10, 2, 10),
	}
	for _, o := range pj.spaces {
		if o == w {
			continue
		}
		items = append(items, menuRow(t, zp.Row(pj.spaceDot(o, 8), zp.Text(o.name)), "cm.move."+o.id).Padding(5, 10, 5, 16))
	}
	items = append(items,
		menuRow(t, zp.Row(zp.Icon(zp.IconPlus, 12).Fg(t.TextDim), zp.Text("New Workspace…")), "cm.move.new").Padding(5, 10, 5, 16),
		zp.MenuSeparator(t),
		zp.MenuItem(t, "cm.new", "New Tab", "Ctrl+Shift+T"))
	items = append(items, pj.rexNewOn(tb)...)
	items = append(items, pj.rexCardMenu(tb)...)
	return zp.Menu(t, items...).MinW(zp.Px(220))
}

// moveTab moves t to workspace to, at its end; to's shown tab stays.
func (pj *jumper) moveTab(t *tab, to *workspace) {
	from, i := pj.tabOf(t.id)
	if from == nil || from == to {
		return
	}
	from.tabs = slices.Delete(from.tabs, i, i+1)
	if from.active > i || from.active >= len(from.tabs) {
		from.active = max(0, from.active-1)
	}
	to.tabs = append(to.tabs, t)
	if len(to.tabs) == 1 {
		to.active = 0
	}
	if t.unseen {
		to.unseen = true
	}
	if from == pj.space() {
		pj.show(from.active)
	}
}

// cardEvent handles the card menu's and the Rename dialog's events; it
// reports whether ev was one.
func (pj *jumper) cardEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.ContextMenuOpened:
		if !strings.HasSuffix(e.ID, ".card") {
			return false
		}
		if w, i := pj.tabOf(e.ID); w != nil {
			pj.cardMenuFor = w.tabs[i]
		}
	case zp.Click:
		if e.Button == zp.ButtonMiddle && strings.HasSuffix(e.ID, ".card") {
			// Closes it, as PuddleJumper's cards and tabs do.
			if w, i := pj.tabOf(e.ID); w != nil {
				pj.closeTab(w.tabs[i])
			}
			return true
		}
		tb := pj.cardMenuFor
		if tb == nil || !strings.HasPrefix(e.ID, "cm.") {
			return false
		}
		pj.cardMenuFor = nil
		w, _ := pj.tabOf(tb.id)
		if w == nil {
			return true // closed since
		}
		switch id := e.ID; {
		case id == "cm.rename":
			pj.askRename(tb, tb.name)
		case id == "cm.close":
			pj.closeTab(tb)
		case id == "cm.others":
			for _, o := range slices.Clone(w.tabs) {
				if o != tb {
					pj.closeTab(o)
				}
			}
		case id == "cm.move.new":
			pj.wsEdit = &wsDraft{colour: workspaceColours[len(pj.spaces)%len(workspaceColours)], move: tb}
		case strings.HasPrefix(id, "cm.move."):
			for _, o := range pj.spaces {
				if o.id == strings.TrimPrefix(id, "cm.move.") {
					pj.moveTab(tb, o)
				}
			}
			pj.refocus()
		case id == "cm.new":
			pj.command(cmdNewTab)
		default:
			pj.rexCardEvent(tb, id)
		}
	default:
		return false
	}
	return true
}

// askRename asks for a tab's name, text to start with: empty, it follows
// its terminal's title.
func (pj *jumper) askRename(tb *tab, text string) {
	pj.ask(question{title: "Rename Tab", value: text, confirm: "Rename", forTab: tb,
		placeholder: "Empty: follow the terminal's title",
		done:        func(text, _ string) { pj.renameTab(tb, text) }})
}

// renameTab names a tab: "", it follows its terminal's title.
func (pj *jumper) renameTab(tb *tab, name string) {
	name = strings.TrimSpace(name)
	if s := tb.remote; s != nil {
		s.rename(tb, name) // the session names it
	} else {
		tb.name = name
	}
}
