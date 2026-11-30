package main

import (
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/ghostty"
)

// Find in a terminal, as PuddleJumper's search bar: Ctrl+Shift+F opens a
// bar over the focused pane's top right (over it, so the grid, and a tmux
// pane's size, stay as they are), starting from the selection if there is
// one. Enter (or ↓) goes to the next match back into the history,
// Shift+Enter (or ↑) the previous; Aa matches case; Escape closes it.
// Each pane keeps its own, so it's still there on coming back.

var iconFind = lucide("search")

// paneFind is a pane's find bar: what it's looking for, and how that's
// going (TerminalSearch).
type paneFind struct {
	query string
	match bool // match case
	st    zp.TermSearch
}

func (f *paneFind) opts() ghostty.FindOptions {
	return ghostty.FindOptions{CaseSensitive: f.match}
}

// openFind opens the focused pane's find bar, or gives it the keyboard
// if it's open.
func (pj *jumper) openFind(t *tab) {
	p := t.focus
	if p == nil || p.term == nil {
		return
	}
	if p.finding == nil {
		p.finding = &paneFind{}
		// The selection is what to look for, if it's a line's worth.
		if sel := strings.TrimSpace(p.term.Selection()); sel != "" && !strings.Contains(sel, "\n") {
			p.finding.query = sel
			p.term.Find(sel, p.finding.opts())
		}
	}
	pj.focusTo = p.id + ".find.query"
}

// closeFind closes p's find bar, the keyboard going back to its terminal.
func (pj *jumper) closeFind(t *tab, p *pane) {
	if p.finding == nil {
		return
	}
	p.finding = nil
	if p.term != nil {
		p.term.Find("", ghostty.FindOptions{})
	}
	if t == pj.current() {
		pj.focus(t, p)
	}
}

// findBar is p's bar, placed over its terminal's top right.
func (pj *jumper) findBar(t *zp.Theme, p *pane) *zp.El {
	f := p.finding
	return zp.SearchBar(t, p.id+".find", f.query, f.st, f.match).
		Place(zp.End, zp.Start).Margin(6, 6, 0, 0).MaxW(zp.Pct(100))
}

// findEvent handles the find bars' events; it reports whether ev was
// one. (Before the pane buttons': the bar's close is "….close".)
func (pj *jumper) findEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.TextChanged:
		if !strings.HasSuffix(e.ID, ".find.query") {
			return false
		}
		if _, _, p := pj.paneOf(e.ID); p != nil && p.finding != nil && p.term != nil {
			p.finding.query = e.Text
			if e.Text == "" {
				p.finding.st = zp.TermSearch{}
			}
			p.term.Find(e.Text, p.finding.opts())
		}
	case zp.Click:
		head, what, ok := strings.Cut(e.ID, ".find.")
		if !ok {
			return false
		}
		_, t, p := pj.paneOf(head)
		if p == nil || p.finding == nil || p.term == nil {
			return true
		}
		switch what {
		case "next":
			p.term.FindNext()
		case "prev":
			p.term.FindPrevious()
		case "case":
			p.finding.match = !p.finding.match
			p.term.Find(p.finding.query, p.finding.opts())
			pj.focusTo = p.id + ".find.query"
		case "close":
			pj.closeFind(t, p)
		}
	case zp.TerminalSearch:
		_, _, p := pj.paneOf(e.ID)
		if p == nil || p.finding == nil {
			return false
		}
		p.finding.st = e.TermSearch
	default:
		return false
	}
	return true
}
