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
	app      *zp.App
	win      *zp.Window
	theme    *zp.Theme
	settings *Settings       // in use: file, with override applied
	file     *Settings       // as stored
	override func(*Settings) // the command line's, for this run
	prefs    prefsState
	posts    chan func() // work for run's goroutine, from others
	cmd      []string    // a program for every new pane, from the command line
	warned   map[string]bool

	paste       *pendingPaste // a multi-line paste waiting to be confirmed
	profileMenu bool          // the New Tab button's menu is open

	tabs    []*tab
	active  int
	nextID  int
	title   string // the window's, as last set
	focusTo string // the pane to give the keyboard, after the next Show
}

// pendingPaste is a paste held back for the user to confirm.
type pendingPaste struct {
	pane string
	text string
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

// post runs f on run's goroutine, which owns the app's state.
func (pj *jumper) post(f func()) {
	pj.posts <- f
}

// The keys are PuddleJumper's; moving between panes is Ghostty's.
var shortcuts = []zp.Shortcut{
	{ID: cmdNewTab, Key: 't', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdSettings, Key: ',', Mods: zp.ModCtrl},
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

// newPane starts a terminal with a profile ("": the default), in dir
// if it's set, or else the profile's directory.
func (pj *jumper) newPane(profile, dir string) (*pane, error) {
	r := pj.settings.resolve(profile)
	o := ghostty.Options{Command: r.command, Dir: r.dir, Scrollback: pj.settings.Scrollback}
	if pj.cmd != nil {
		o.Command = pj.cmd
	}
	if dir != "" {
		o.Dir = dir
	}
	term, err := ghostty.Start(o)
	if err != nil {
		return nil, err
	}
	return &pane{id: pj.id("pane"), profile: r.profile, term: term}, nil
}

// dirOf is where a pane's shell is now.
func dirOf(p *pane) string {
	if p == nil {
		return ""
	}
	if p.cwd != "" {
		return p.cwd
	}
	return p.term.Cwd()
}

// newTab opens a tab with a profile ("": the default): in the profile's
// directory if it has one, or else the focused pane's.
func (pj *jumper) newTab(profile string) error {
	dir := ""
	if pj.settings.resolve(profile).dir == "" {
		dir = dirOf(pj.focused())
	}
	p, err := pj.newPane(profile, dir)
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
	p, err := pj.newPane(old.profile, dirOf(old)) // the new pane is like its neighbour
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
		err = pj.newTab("")
	case cmdSettings:
		if pj.prefs.open {
			pj.closePrefs()
		} else {
			pj.openPrefs()
		}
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
		var ev zp.Event
		select {
		case f := <-pj.posts:
			f()
			continue
		case e, ok := <-pj.win.Events():
			if !ok {
				pj.saveSettings()
				return
			}
			ev = e
		}
		if pj.prefsEvent(ev) {
			continue
		}
		switch e := ev.(type) {
		case zp.ShortcutPressed:
			pj.command(e.ID)
		case zp.Click:
			switch {
			case e.ID == "new":
				pj.command(cmdNewTab)
			case e.ID == "settings":
				pj.command(cmdSettings)
			case e.ID == "new.menu":
				pj.profileMenu = !pj.profileMenu
			case strings.HasPrefix(e.ID, "profile."):
				pj.profileMenu = false
				if err := pj.newTab(strings.TrimPrefix(e.ID, "profile.")); err != nil {
					pj.win.SetTitle(fmt.Sprint("PuddleJumper: ", err))
				}
			case e.ID == "paste.ok", e.ID == "paste", e.ID == "paste.cancel":
				if pp := pj.paste; pp != nil && e.ID == "paste.ok" {
					if _, p := pj.paneOf(pp.pane); p != nil {
						p.term.Paste(pp.text)
					}
				}
				pj.paste = nil
				if t := pj.current(); t != nil {
					pj.focus(t, t.focus) // back from the dialog
				}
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
		case zp.Dismiss:
			if e.ID == "new.menu" {
				pj.profileMenu = false
			}
		case zp.TerminalPaste:
			pj.paste = &pendingPaste{pane: e.ID, text: e.Text}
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
			pj.saveSettings()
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
