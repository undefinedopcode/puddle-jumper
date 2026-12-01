package main

import (
	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/tmux"
)

// A remoteSession keeps a tab's panes somewhere other than this app: in a
// tmux session (tmuxsession.go), or a Rex one. The tab shows the layout
// the session gives it; what's done to the tab (a split, a close, a
// focus) is asked of the session, and comes back as a new layout.
type remoteSession interface {
	// newWindow makes a window in the session: a new tab, when it says so.
	newWindow()
	// selectWindow and selectPane tell it what's shown and focused here,
	// so its other clients see the same.
	selectWindow(t *tab)
	selectPane(p *pane)
	splitMoved(t *tab, split *pane) // its divider dragged (the app's splits only)
	// split splits p, the new pane right of it (across) or below.
	split(p *pane, across bool)
	// closePane closes p, and closeTab the whole of t: ending what the
	// session has there, or asking first.
	closePane(t *tab, p *pane)
	closeTab(t *tab)
	// setArea is the room for t's panes, and setCell a cell's size.
	setArea(t *tab, w, h float32)
	setCell(w, h float32)
	// statusReported is p's program reporting its status (OSC 7501).
	statusReported(p *pane)
	// clearHistory clears the session's copy of p's history.
	clearHistory(p *pane)
	// rename names t's window; "" gives it back its own name.
	rename(t *tab, name string)
	// view is t's panes as laid out; detail, the tab card's second line;
	// group, the sidebar group its cards go in when grouping by (a
	// Settings.GroupBy).
	view(t *tab) *zp.El
	detail() string
	group(by string) (key, name string, icon *zp.IconImage)
}

var _ remoteSession = (*tmuxSession)(nil)

func (s *tmuxSession) closePane(t *tab, p *pane) {
	if len(t.root.leaves()) == 1 {
		s.pj.closeTab(t)
		return
	}
	s.killPane(p) // its going comes back as a layout
}

func (s *tmuxSession) closeTab(t *tab)              { s.pj.closeTmuxTab(t) }
func (s *tmuxSession) setArea(_ *tab, w, h float32) { s.setAreaSize(w, h) }
func (s *tmuxSession) view(t *tab) *zp.El           { return s.pj.tmuxView(t) }
func (s *tmuxSession) detail() string               { return "tmux " + s.label }

// rename: tmux names it; "" names it as tmux would (after the program).
func (s *tmuxSession) rename(t *tab, name string) {
	if name != "" {
		s.renameWindow(t, name)
	} else if w := s.windowOf(t); w >= 0 {
		s.command("set-option -w -t "+tmux.Window(w)+" automatic-rename on", nil)
	}
}

func (s *tmuxSession) group(by string) (key, name string, icon *zp.IconImage) {
	switch by {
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

func (s *tmuxSession) clearHistory(p *pane) {
	if p.inTmux {
		s.ctl.Command("clear-history -t "+tmux.Pane(p.tmuxPane), nil)
	}
}

// local reports whether p's program is this computer's, started by the
// app (not a tmux or Rex pane's).
func (p *pane) local() bool { return !p.inTmux && !p.inRex }
