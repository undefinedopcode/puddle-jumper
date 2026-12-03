package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

// The terminal's right-click menu, as PuddleJumper's: copy and paste,
// find and clear, the splits and closing the pane, the screenshots and
// saving the output, and the zoom. It opens where the click was, unless
// the program in the terminal has the mouse (then the click is its).

// termMenuItems are the menu's items.
func (pj *jumper) termMenuItems(p *pane) *zp.El {
	t := pj.theme
	item := func(id, label, cmd string) *zp.El {
		return zp.MenuItem(t, "tm."+id, label, keysOf(cmd))
	}
	copyItem := zp.MenuItem(t, "tm.copy", "Copy", "Ctrl+Shift+C")
	if p.term == nil || p.term.Selection() == "" {
		copyItem = disable(copyItem, true)
	}
	items := []*zp.El{
		copyItem,
		zp.MenuItem(t, "tm.paste", "Paste", "Ctrl+Shift+V"),
		zp.MenuSeparator(t),
		item("find", "Find…", cmdFind),
		item("quickview", "Quick View", cmdQuickView),
	}
	if l := pj.menuLink; l != nil && l.ID == p.id && !l.File && webLink(l.URL) {
		items = append(items, zp.MenuItem(t, "tm.web", "Open in Web Pane", "Ctrl+Shift+Click"))
	}
	items = append(items,
		zp.MenuItem(t, "tm.clear", "Clear Scrollback", ""),
		zp.MenuSeparator(t),
		item("split-right", "Split Right", cmdSplitRight),
		item("split-down", "Split Down", cmdSplitDown),
		item("close-pane", "Close Pane", cmdClosePane),
		zp.MenuSeparator(t),
		item("screenshot-region", "Screenshot Region…", cmdShotRegion),
		item("screenshot", "Screenshot Terminal", cmdShotTerm),
		zp.MenuItem(t, "tm.save", "Save Output to File…", ""),
		zp.MenuSeparator(t),
		item("zoom-in", "Zoom In", cmdZoomIn),
		item("zoom-out", "Zoom Out", cmdZoomOut),
		item("zoom-reset", "Reset Zoom", cmdZoomReset),
	)
	items = append(items, pj.rexTermMenu(p)...)
	return zp.Menu(t, items...).MinW(zp.Px(240))
}

// termMenuEvent opens, runs and closes the menu; it reports whether ev
// was one of its.
func (pj *jumper) termMenuEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.ContextMenuOpened:
		// A right click on a link sent it just before: else there's none.
		if !pj.menuLinkFresh {
			pj.menuLink = nil
		}
		pj.menuLinkFresh = false
		// zeropoint opened it (El.ContextMenu): the pane takes the
		// keyboard, and the menu's clicks are its.
		_, t, p := pj.paneOf(e.ID)
		if p == nil || e.ID != p.id || !p.leaf() || p.web != nil { // a page's menu is its own
			return false
		}
		if t == pj.current() {
			pj.focus(t, p)
			pj.termMenuFor = p
		}
	case zp.Click:
		what, ok := strings.CutPrefix(e.ID, "tm.")
		m := pj.termMenuFor
		if !ok || m == nil {
			return false
		}
		pj.termMenuFor = nil
		_, t, p := pj.paneOf(m.id)
		if p == nil || t != pj.current() {
			return true
		}
		pj.focus(t, p) // what follows is the pane's
		switch what {
		case "copy":
			pj.win.Copy(p.id)
		case "paste":
			pj.win.Paste(p.id)
		case "clear":
			pj.clearScrollback(t, p)
		case "save":
			pj.saveOutput(p)
		case "quickview":
			pj.quickViewMenu(p)
		case "web":
			if l := pj.menuLink; l != nil {
				pj.menuLink = nil
				pj.openWebTab(l.URL)
			}
		default: // a command's, by its name
			pj.command(what)
		}
	default:
		return false
	}
	return true
}

// clearScrollback clears p's history and the screen above its prompt; in
// tmux, tmux's history too, so it doesn't come back on reattaching.
func (pj *jumper) clearScrollback(t *tab, p *pane) {
	if p.term == nil {
		return
	}
	p.term.Clear()
	if t.remote != nil {
		t.remote.clearHistory(p)
	}
}

// outputName is the name a pane's output is offered to be saved under.
func outputName(at time.Time) string {
	return "puddlejumper-output-" + at.Format("20060102-150405") + ".txt"
}

// saveOutput asks where to save p's text, history and screen, and writes
// it there.
func (pj *jumper) saveOutput(p *pane) {
	if p.term == nil {
		return
	}
	text := p.term.Text() + "\n"
	folder := dirOf(p)
	go func() {
		path, err := desktop.SaveFile(context.Background(), desktop.FileDialog{
			Title: "Save Output", AcceptLabel: "Save", Folder: folder, Name: outputName(time.Now()),
			Filters: []desktop.FileFilter{{Name: "Text files", Patterns: []string{"*.txt"}}},
		})
		if err == nil {
			err = os.WriteFile(path, []byte(text), 0o644)
		}
		if err != nil && !errors.Is(err, desktop.ErrCancelled) {
			pj.post(func() { pj.reportErr(err) })
		}
	}()
}
