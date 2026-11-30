package main

import (
	"slices"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/tmux"
)

// A tab card's context menu, as PuddleJumper's: Rename…, Close Tab,
// Close Other Tabs, Move to Workspace (another, or a new one) and New Tab.

type cardMenuState struct {
	tab  *tab
	x, y float32 // where it was opened, in the card
}

type renameDraft struct {
	tab  *tab
	text string
}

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
	return zp.Menu(t, items...).MinW(zp.Px(220))
}

// renameDialog asks for a tab's name.
func (pj *jumper) renameDialog() *zp.El {
	t := pj.theme
	d := pj.renaming
	if d == nil {
		d = &renameDraft{}
	}
	body := zp.Col(
		zp.Text("Rename Tab").Bold().Size(t.FontSize+2),
		zp.TextInput(t, "rename.text", d.text).Placeholder("Empty: follow the terminal's title").AutoFocus(),
		zp.Row(zp.Spacer(), zp.Button(t, "rename.cancel", "Cancel"), zp.PrimaryButton(t, "rename.ok", "Rename")).Gap(8).Margin(6, 0, 0, 0),
	).Gap(12).W(zp.Px(380))
	return zp.Modal(t, "rename.dialog", pj.renaming != nil, body)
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
	case zp.Dismiss:
		if m := pj.cardMenuOpen; m == nil || e.ID != m.tab.id+".card" {
			return false
		}
		pj.cardMenuOpen = nil
		pj.refocus()
	case zp.TextChanged:
		if pj.renaming == nil || e.ID != "rename.text" {
			return false
		}
		pj.renaming.text = e.Text
	case zp.Submit:
		if pj.renaming == nil || e.ID != "rename.text" {
			return false
		}
		pj.finishRename()
	case zp.Click:
		if e.Button == zp.ButtonRight && strings.HasSuffix(e.ID, ".card") {
			if w, i := pj.tabOf(e.ID); w != nil {
				pj.cardMenuOpen = &cardMenuState{tab: w.tabs[i], x: e.X, y: e.Y}
			}
			return true
		}
		if e.Button == zp.ButtonMiddle && strings.HasSuffix(e.ID, ".card") {
			// Closes it, as PuddleJumper's cards and tabs do.
			if w, i := pj.tabOf(e.ID); w != nil {
				pj.closeTab(w.tabs[i])
			}
			return true
		}
		switch e.ID {
		case "rename.ok":
			pj.finishRename()
			return true
		case "rename.cancel", "rename.dialog":
			pj.renaming = nil
			pj.refocus()
			return true
		}
		m := pj.cardMenuOpen
		if m == nil || !strings.HasPrefix(e.ID, "cm.") {
			return false
		}
		pj.cardMenuOpen = nil
		tb := m.tab
		w, _ := pj.tabOf(tb.id)
		if w == nil {
			return true // closed since
		}
		switch id := e.ID; {
		case id == "cm.rename":
			pj.renaming = &renameDraft{tab: tb, text: tb.name}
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
		}
	default:
		return false
	}
	return true
}

func (pj *jumper) finishRename() {
	if d := pj.renaming; d != nil {
		name := strings.TrimSpace(d.text)
		if s := d.tab.tmux; s != nil {
			// tmux names it; empty: as tmux would (after the program).
			if name == "" {
				if w := s.windowOf(d.tab); w >= 0 {
					s.command("set-option -w -t "+tmux.Window(w)+" automatic-rename on", nil)
				}
			} else {
				s.renameWindow(d.tab, name)
			}
		} else {
			d.tab.name = name
		}
	}
	pj.renaming = nil
	pj.refocus()
}
