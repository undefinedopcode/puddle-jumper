package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"

	"github.com/undefinedopcode/puddle-jumper/tmux"
)

// The terminal's right-click menu, as PuddleJumper's: copy and paste,
// find and clear, the splits and closing the pane, the screenshots and
// saving the output, and the zoom. It opens where the click was, unless
// the program in the terminal has the mouse (then the click is its).

// termMenu is the open menu: the pane, and where it was opened.
type termMenu struct {
	pane *pane
	x, y float32
}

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
	return zp.Menu(t,
		copyItem,
		zp.MenuItem(t, "tm.paste", "Paste", "Ctrl+Shift+V"),
		zp.MenuSeparator(t),
		item("find", "Find…", cmdFind),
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
	).MinW(zp.Px(240))
}

// termMenuEvent opens, runs and closes the menu; it reports whether ev
// was one of its.
func (pj *jumper) termMenuEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.Click:
		if e.Button == zp.ButtonRight {
			// A right click in a terminal comes with its own ID.
			_, t, p := pj.paneOf(e.ID)
			if p == nil || e.ID != p.id || !p.leaf() {
				return false
			}
			if t == pj.current() {
				pj.focus(t, p)
				pj.termMenuOpen = &termMenu{pane: p, x: e.X, y: e.Y}
			}
			return true
		}
		what, ok := strings.CutPrefix(e.ID, "tm.")
		m := pj.termMenuOpen
		if !ok || m == nil {
			return false
		}
		pj.termMenuOpen = nil
		_, t, p := pj.paneOf(m.pane.id)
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
		default: // a command's, by its name
			pj.command(what)
		}
	case zp.Dismiss:
		if m := pj.termMenuOpen; m == nil || e.ID != m.pane.id {
			return false
		}
		pj.termMenuOpen = nil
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
	if t.tmux != nil && p.inTmux {
		t.tmux.ctl.Command("clear-history -t "+tmux.Pane(p.tmuxPane), nil)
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
