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
	cmd    []string // the program for new tabs; empty: the user's shell

	tabs   []*tab
	active int
	nextID int
}

// tab is one terminal, for now; a tree of split panes later.
type tab struct {
	id    string
	term  *ghostty.Terminal
	title string
	cwd   string
}

const (
	cmdNewTab   = "new-tab"
	cmdCloseTab = "close-tab"
	cmdNextTab  = "next-tab"
	cmdPrevTab  = "prev-tab"
)

var shortcuts = []zp.Shortcut{
	{ID: cmdNewTab, Key: 't', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdCloseTab, Key: 'w', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdNextTab, Key: zp.KeyPageDown, Mods: zp.ModCtrl},
	{ID: cmdPrevTab, Key: zp.KeyPageUp, Mods: zp.ModCtrl},
}

func (pj *jumper) newTab() error {
	o := ghostty.Options{Command: pj.cmd}
	if t := pj.current(); t != nil {
		o.Dir = t.cwd
		if o.Dir == "" {
			o.Dir = t.term.Cwd()
		}
	}
	term, err := ghostty.Start(o)
	if err != nil {
		return err
	}
	pj.nextID++
	pj.tabs = append(pj.tabs, &tab{id: "tab" + strconv.Itoa(pj.nextID), term: term, title: "shell"})
	pj.active = len(pj.tabs) - 1
	return nil
}

func (pj *jumper) current() *tab {
	if pj.active >= 0 && pj.active < len(pj.tabs) {
		return pj.tabs[pj.active]
	}
	return nil
}

// closeTab closes tab i; the window closes with the last one.
func (pj *jumper) closeTab(i int) {
	if i < 0 || i >= len(pj.tabs) {
		return
	}
	pj.tabs[i].term.Close()
	pj.tabs = append(pj.tabs[:i], pj.tabs[i+1:]...)
	if pj.active >= len(pj.tabs) || pj.active > i {
		pj.active = max(0, pj.active-1)
	}
	if len(pj.tabs) == 0 {
		pj.win.Close()
	}
}

func (pj *jumper) closeAll() {
	for _, t := range pj.tabs {
		t.term.Close()
	}
}

// tabOf is the index of the tab whose terminal (or card) has this ID.
func (pj *jumper) tabOf(id string) int {
	id = strings.TrimSuffix(id, ".card")
	for i, t := range pj.tabs {
		if t.id == id {
			return i
		}
	}
	return -1
}

func (pj *jumper) run() {
	pj.win.SetShortcuts(shortcuts)
	for {
		if len(pj.tabs) == 0 {
			return
		}
		pj.win.Show(pj.view())
		ev, ok := <-pj.win.Events()
		if !ok {
			return
		}
		switch e := ev.(type) {
		case zp.ShortcutPressed:
			switch e.ID {
			case cmdNewTab:
				if err := pj.newTab(); err != nil {
					pj.win.SetTitle(fmt.Sprint("PuddleJumper: ", err))
				}
			case cmdCloseTab:
				pj.closeTab(pj.active)
			case cmdNextTab:
				pj.active = (pj.active + 1) % len(pj.tabs)
			case cmdPrevTab:
				pj.active = (pj.active + len(pj.tabs) - 1) % len(pj.tabs)
			}
		case zp.Click:
			switch {
			case e.ID == "new":
				pj.newTab()
			case strings.HasSuffix(e.ID, ".close"):
				pj.closeTab(pj.tabOf(strings.TrimSuffix(e.ID, ".close")))
			case strings.HasSuffix(e.ID, ".card"):
				if i := pj.tabOf(e.ID); i >= 0 {
					pj.active = i
				}
			}
		case zp.TerminalTitle:
			if i := pj.tabOf(e.ID); i >= 0 {
				pj.tabs[i].title = e.Title
			}
		case zp.TerminalCwd:
			if i := pj.tabOf(e.ID); i >= 0 {
				pj.tabs[i].cwd = e.Dir
			}
		case zp.TerminalBell:
			if i := pj.tabOf(e.ID); i >= 0 && i != pj.active {
				pj.win.RequestAttention()
			}
		case zp.TerminalExited:
			pj.closeTab(pj.tabOf(e.ID))
		case zp.CloseRequest:
			pj.win.Close()
		}
	}
}
