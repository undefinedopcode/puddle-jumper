package main

import (
	"fmt"
	"strconv"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/ghostty"
)

// jumper is the app: its window and tabs. It runs on its own goroutine
// (run), reading the window's events and showing the view after each.
type jumper struct {
	app    *zp.App
	win    *zp.Window
	theme  *zp.Theme
	scheme zp.ColorScheme
	font   string
	size   float32
	cmd    []string // the program for new panes; empty: the user's shell

	tabs    []*tab
	active  int
	nextID  int
	title   string // the window's, as last set
	focusTo string // the pane to give the keyboard, after the next Show
}

// tab is a tree of panes, one of which has the keyboard.
type tab struct {
	id    string
	root  *pane
	focus *pane // a leaf
}

const (
	cmdNewTab     = "new-tab"
	cmdCloseTab   = "close-tab"
	cmdNextTab    = "next-tab"
	cmdPrevTab    = "prev-tab"
	cmdSplitRight = "split-right"
	cmdSplitDown  = "split-down"
	cmdClosePane  = "close-pane"
	cmdPaneLeft   = "pane-left"
	cmdPaneRight  = "pane-right"
	cmdPaneUp     = "pane-up"
	cmdPaneDown   = "pane-down"
)

// The keys are PuddleJumper's; moving between panes is Ghostty's.
var shortcuts = []zp.Shortcut{
	{ID: cmdNewTab, Key: 't', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdCloseTab, Key: 'w', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdNextTab, Key: zp.KeyTab, Mods: zp.ModCtrl},
	{ID: cmdPrevTab, Key: zp.KeyTab, Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdNextTab, Key: zp.KeyPageDown, Mods: zp.ModCtrl},
	{ID: cmdPrevTab, Key: zp.KeyPageUp, Mods: zp.ModCtrl},
	{ID: cmdSplitRight, Key: 'e', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdSplitDown, Key: 'o', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdClosePane, Key: 'x', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdPaneLeft, Key: zp.KeyLeft, Mods: zp.ModCtrl | zp.ModAlt},
	{ID: cmdPaneRight, Key: zp.KeyRight, Mods: zp.ModCtrl | zp.ModAlt},
	{ID: cmdPaneUp, Key: zp.KeyUp, Mods: zp.ModCtrl | zp.ModAlt},
	{ID: cmdPaneDown, Key: zp.KeyDown, Mods: zp.ModCtrl | zp.ModAlt},
}

func (pj *jumper) id(prefix string) string {
	pj.nextID++
	return prefix + strconv.Itoa(pj.nextID)
}

// newPane starts a terminal, in the focused pane's directory if there is
// one.
func (pj *jumper) newPane() (*pane, error) {
	o := ghostty.Options{Command: pj.cmd}
	if f := pj.focused(); f != nil {
		o.Dir = f.cwd
		if o.Dir == "" {
			o.Dir = f.term.Cwd()
		}
	}
	term, err := ghostty.Start(o)
	if err != nil {
		return nil, err
	}
	return &pane{id: pj.id("pane"), term: term}, nil
}

func (pj *jumper) newTab() error {
	p, err := pj.newPane()
	if err != nil {
		return err
	}
	pj.tabs = append(pj.tabs, &tab{id: pj.id("tab"), root: p, focus: p})
	pj.show(len(pj.tabs) - 1)
	return nil
}

func (pj *jumper) current() *tab {
	if pj.active >= 0 && pj.active < len(pj.tabs) {
		return pj.tabs[pj.active]
	}
	return nil
}

// focused is the current tab's pane with the keyboard.
func (pj *jumper) focused() *pane {
	if t := pj.current(); t != nil {
		return t.focus
	}
	return nil
}

// show makes tab i the active one, its focused pane taking the keyboard.
func (pj *jumper) show(i int) {
	if i < 0 || i >= len(pj.tabs) {
		return
	}
	pj.active = i
	pj.focus(pj.tabs[i], pj.tabs[i].focus)
}

func (pj *jumper) focus(t *tab, p *pane) {
	if p == nil {
		return
	}
	t.focus = p
	pj.focusTo = p.id
}

// split splits the focused pane, the new one right of it or below.
func (pj *jumper) split(vertical bool) error {
	t := pj.current()
	if t == nil {
		return nil
	}
	old := t.focus
	p, err := pj.newPane()
	if err != nil {
		return err
	}
	s := &pane{id: pj.id("split"), vertical: vertical, ratio: 0.5}
	replace(&t.root, old, s)
	s.a, s.b = old, p
	old.parent, p.parent = s, s
	pj.focus(t, p)
	return nil
}

// closePane closes a pane; its sibling takes the split's place. The tab
// closes with its last pane.
func (pj *jumper) closePane(ti int, p *pane) {
	t := pj.tabs[ti]
	p.term.Close()
	s := p.parent
	if s == nil {
		pj.closeTab(ti)
		return
	}
	sib := s.a
	if sib == p {
		sib = s.b
	}
	replace(&t.root, s, sib)
	if t.focus == p {
		// The leaf of the sibling nearest where p was.
		ls := sib.leaves()
		next := ls[0]
		if s.b == p {
			next = ls[len(ls)-1]
		}
		if ti == pj.active {
			pj.focus(t, next)
		} else {
			t.focus = next
		}
	}
}

// closeTab closes tab i; the window closes with the last one.
func (pj *jumper) closeTab(i int) {
	if i < 0 || i >= len(pj.tabs) {
		return
	}
	for _, p := range pj.tabs[i].root.leaves() {
		p.term.Close()
	}
	pj.tabs = append(pj.tabs[:i], pj.tabs[i+1:]...)
	if len(pj.tabs) == 0 {
		pj.win.Close()
		return
	}
	if pj.active > i || pj.active >= len(pj.tabs) {
		pj.active--
	}
	pj.show(max(0, pj.active))
}

func (pj *jumper) closeAll() {
	for _, t := range pj.tabs {
		for _, p := range t.root.leaves() {
			p.term.Close()
		}
	}
}

// tabOf is the index of the tab with this ID (or a card's).
func (pj *jumper) tabOf(id string) int {
	id, _, _ = strings.Cut(id, ".")
	for i, t := range pj.tabs {
		if t.id == id {
			return i
		}
	}
	return -1
}

// paneOf finds the pane with this ID (or one of its buttons'), and its
// tab.
func (pj *jumper) paneOf(id string) (int, *pane) {
	id, _, _ = strings.Cut(id, ".")
	for i, t := range pj.tabs {
		if p := t.root.find(id); p != nil {
			return i, p
		}
	}
	return -1, nil
}

func (pj *jumper) command(id string) {
	t := pj.current()
	var err error
	switch id {
	case cmdNewTab:
		err = pj.newTab()
	case cmdCloseTab:
		pj.closeTab(pj.active)
	case cmdNextTab:
		pj.show((pj.active + 1) % len(pj.tabs))
	case cmdPrevTab:
		pj.show((pj.active + len(pj.tabs) - 1) % len(pj.tabs))
	case cmdSplitRight:
		err = pj.split(false)
	case cmdSplitDown:
		err = pj.split(true)
	case cmdClosePane:
		pj.closePane(pj.active, t.focus)
	case cmdPaneLeft:
		pj.focus(t, neighbor(t.root, t.focus, -1, 0))
	case cmdPaneRight:
		pj.focus(t, neighbor(t.root, t.focus, 1, 0))
	case cmdPaneUp:
		pj.focus(t, neighbor(t.root, t.focus, 0, -1))
	case cmdPaneDown:
		pj.focus(t, neighbor(t.root, t.focus, 0, 1))
	}
	if err != nil {
		pj.win.SetTitle(fmt.Sprint("PuddleJumper: ", err))
	}
}

func (pj *jumper) run() {
	pj.win.SetShortcuts(shortcuts)
	for len(pj.tabs) > 0 {
		pj.win.Show(pj.view())
		if pj.focusTo != "" {
			pj.win.Focus(pj.focusTo) // after Show: the pane may be new
			pj.focusTo = ""
		}
		pj.setTitle()
		ev, ok := <-pj.win.Events()
		if !ok {
			return
		}
		switch e := ev.(type) {
		case zp.ShortcutPressed:
			pj.command(e.ID)
		case zp.Click:
			switch {
			case e.ID == "new":
				pj.command(cmdNewTab)
			case strings.HasSuffix(e.ID, ".close-tab"):
				pj.closeTab(pj.tabOf(e.ID))
			case strings.HasSuffix(e.ID, ".card"):
				pj.show(pj.tabOf(e.ID))
			case strings.HasSuffix(e.ID, ".split-right"), strings.HasSuffix(e.ID, ".split-down"), strings.HasSuffix(e.ID, ".close"):
				if ti, p := pj.paneOf(e.ID); p != nil && ti == pj.active {
					pj.focus(pj.tabs[ti], p)
					_, what, _ := strings.Cut(e.ID, ".")
					pj.command(map[string]string{"split-right": cmdSplitRight, "split-down": cmdSplitDown, "close": cmdClosePane}[what])
				}
			}
		case zp.FocusMoved:
			if ti, p := pj.paneOf(e.ID); p != nil && p.leaf() && ti == pj.active {
				pj.tabs[ti].focus = p
			}
		case zp.SplitChanged:
			if _, p := pj.paneOf(e.ID); p != nil {
				p.ratio = e.Ratio
			}
		case zp.TerminalTitle:
			if _, p := pj.paneOf(e.ID); p != nil {
				p.title = e.Title
			}
		case zp.TerminalCwd:
			if _, p := pj.paneOf(e.ID); p != nil {
				p.cwd = e.Dir
			}
		case zp.TerminalBell:
			if ti, _ := pj.paneOf(e.ID); ti >= 0 && ti != pj.active {
				pj.win.RequestAttention()
			}
		case zp.TerminalExited:
			if ti, p := pj.paneOf(e.ID); p != nil {
				pj.closePane(ti, p)
			}
		case zp.CloseRequest:
			pj.win.Close()
		}
	}
}

// setTitle names the window after the focused pane.
func (pj *jumper) setTitle() {
	title := "PuddleJumper"
	if p := pj.focused(); p != nil && p.title != "" {
		title = p.title + " — PuddleJumper"
	}
	if title != pj.title {
		pj.title = title
		pj.win.SetTitle(title)
	}
}
