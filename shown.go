package main

// The tab shown when the session was saved, when it's a tmux or Rex
// window: shown again at the next start. A Rex window's tab is there from
// the start (waiting for its server); a tmux window's comes once its
// client has attached. Meanwhile the sessions being reattached don't
// choose the shown tab (tmux's and Rex's current window would otherwise
// take it, whatever was shown).

// sessionShown is the remote window shown, as saved: a Rex window's ID,
// or a tmux session on this computer and its window.
type sessionShown struct {
	RexWindow   string `json:"rexWindow,omitempty"`
	TmuxSession string `json:"tmuxSession,omitempty"`
	TmuxWindow  int    `json:"tmuxWindow,omitempty"`
}

// shownHold is a workspace's shown tab kept while its sessions reattach.
type shownHold struct {
	tmux   string // the tmux session whose window to show when it comes ("": none)
	window int
	// by: the sessions reattaching, which don't choose the shown tab.
	by map[remoteSession]bool
}

// shownOf is the remote window w shows, to save; with its sessions still
// reattaching, the one waited for.
func shownOf(w *workspace) *sessionShown {
	if h := w.hold; h != nil && h.tmux != "" {
		return &sessionShown{TmuxSession: h.tmux, TmuxWindow: h.window}
	}
	if w.active < 0 || w.active >= len(w.tabs) {
		return nil
	}
	switch t := w.tabs[w.active]; {
	case t.tmux != nil && t.tmux.host == "":
		return &sessionShown{TmuxSession: t.tmux.name, TmuxWindow: t.window}
	case t.rexWindow != "":
		return &sessionShown{RexWindow: t.rexWindow}
	}
	return nil
}

// held reports whether s is reattaching in w, so mustn't choose its shown
// tab.
func (w *workspace) held(s remoteSession) bool {
	return w != nil && w.hold != nil && w.hold.by[s]
}

// release is s attached (or ended): it chooses the shown tab again as its
// current window changes.
func (w *workspace) release(s remoteSession) {
	if w == nil || w.hold == nil {
		return
	}
	delete(w.hold.by, s)
	if len(w.hold.by) == 0 {
		w.hold = nil
	}
}

// tmuxWindowCame shows a tmux window's new tab if it's the one waited for.
func (pj *jumper) tmuxWindowCame(s *tmuxSession, t *tab) {
	h := s.ws.hold
	if h == nil || h.tmux == "" || s.host != "" || h.tmux != s.name || h.window != t.window {
		return
	}
	h.tmux = ""
	pj.showIn(s.ws, t)
}

// showIn shows t in w: on screen, if w is the workspace shown.
func (pj *jumper) showIn(w *workspace, t *tab) {
	for i, o := range w.tabs {
		if o != t {
			continue
		}
		if w == pj.space() {
			pj.show(i)
		} else {
			w.active = i
		}
		return
	}
}
