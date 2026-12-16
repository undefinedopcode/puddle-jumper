package main

import (
	"log"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

// What PuddleJumper does about programs that say what they're doing
// (OSC 7501; status.go), as its Watch a Terminal settings choose: a
// desktop notification when one needs you, finishes or fails in a tab
// you aren't looking at; such tabs tinted while waiting on you; and
// moved to the front until answered.

const notifyInterval = 5 * time.Second // at most one notification a tab in this

// tabNotes is a tab's notification state.
type tabNotes struct {
	what    string    // the record last notified (or passed over)
	at      time.Time // when it was
	id      uint32    // the desktop's notification, while it's up
	pending bool      // a look again is due when the interval's over
	toast   bool      // shown in the window instead (toasts.go)
	toastAt time.Time // since when

	// Moving it to the front (floatBlocked).
	floated bool
	home    *tab // the tab it came after (nil: it was first)
	held    bool // stays where it is until answered
}

// blocked says whether a program in t is waiting on the user.
func blocked(t *tab) bool {
	r := tabStatus(t)
	return r != nil && r.state == zp.TermStatusBlocked
}

// watchPrograms brings notifications and the tabs' order up to date
// with what programs say; run before each view.
func (pj *jumper) watchPrograms() {
	for _, w := range pj.spaces {
		for _, t := range w.tabs {
			pj.notifyStatus(w, t)
		}
		pj.floatBlocked(w)
	}
}

// notifyStatus notifies, or withdraws, what t's most pressing record
// says.
func (pj *jumper) notifyStatus(w *workspace, t *tab) {
	n := &t.notes
	r := tabStatus(t)
	if pj.winFocused && t == pj.current() {
		n.toast = false // looked at
	}
	if r == nil || rank(r) < 2 { // only what wants the user
		n.toast = false
		if n.what != "" {
			n.what = ""
			pj.withdraw(t)
		}
		return
	}
	what := strings.Join([]string{statusLabel(r), r.app, r.title, r.msg}, "\x1f")
	if what == n.what {
		return
	}
	if (pj.winFocused && t == pj.current()) || !pj.settings.NotifyStatus {
		n.what = what // being looked at: no need
		return
	}
	if pj.winFocused && pj.toastsOn() {
		// In the window: the toast follows the status as it changes.
		n.what = what
		if !n.toast {
			n.toast, n.toastAt = true, time.Now()
		}
		pj.withdraw(t) // never both
		return
	}
	n.toast = false // the desktop's instead
	if since := time.Since(n.at); since < notifyInterval {
		if !n.pending {
			n.pending = true
			time.AfterFunc(notifyInterval-since, func() { pj.post(func() { n.pending = false }) })
		}
		return
	}
	n.what, n.at = what, time.Now()

	// Which tab, always: a program can't pass for another one.
	title := statusLabel(r) + " — " + tabTitle(t)
	if len(pj.spaces) > 1 {
		title += " (" + w.name + ")"
	}
	var body []string
	for _, s := range []string{r.app, r.title, r.msg} {
		if s != "" {
			body = append(body, s)
		}
	}
	note := desktop.Notification{App: "PuddleJumper", Icon: "utilities-terminal", Title: title,
		Body: escapeMarkup(strings.Join(body, ": ")), Replaces: n.id, DesktopEntry: "puddle-jumper",
		Actions: []desktop.Action{{ID: "default", Label: "Show"}}}
	if r.state == zp.TermStatusBlocked {
		note.Urgency = desktop.UrgencyCritical
		if pj.win != nil {
			pj.win.RequestAttention() // the taskbar asks too
		}
	}
	if pj.notify != nil {
		pj.notify(note)
		return
	}
	pj.watchNotifications()
	id := t.id
	go func() {
		nid, err := desktop.Notify(note)
		if err != nil {
			log.Printf("puddle-jumper: notifying: %v", err)
			return
		}
		pj.post(func() {
			if t, _ := pj.tabByID(id); t != nil {
				t.notes.id = nid
			}
		})
	}()
}

// withdraw takes what is about t away: its notification, a question.
func (pj *jumper) withdraw(t *tab) {
	if p := pj.prompt; p != nil && p.forTab == t { // a question about it (Rename Tab)
		pj.prompt = nil
	}
	if id := t.notes.id; id != 0 {
		t.notes.id = 0
		go desktop.CloseNotification(id)
	}
}

// watchNotifications starts listening for clicks on notifications
// (once): a click shows the tab.
func (pj *jumper) watchNotifications() {
	if pj.notesWatched {
		return
	}
	pj.notesWatched = true
	_, err := desktop.WatchNotifications(func(e desktop.NotificationEvent) {
		pj.post(func() {
			if pj.webNoteEvent(e) {
				return
			}
			if tabID, ok := pj.scriptNotes[e.ID]; ok && e.ID != 0 {
				if e.Closed {
					delete(pj.scriptNotes, e.ID)
				} else if e.Action == "default" {
					pj.goToTab(tabID)
					pj.win.RequestAttention()
				}
				return
			}
			for _, w := range pj.spaces {
				for _, t := range w.tabs {
					if t.notes.id != e.ID || e.ID == 0 {
						continue
					}
					if e.Closed {
						t.notes.id = 0
					} else if e.Action == "default" {
						pj.goToTab(t.id)
						pj.win.RequestAttention()
					}
				}
			}
		})
	})
	if err != nil {
		log.Printf("puddle-jumper: notifications: %v", err)
	}
}

// tabByID finds a tab in any workspace.
func (pj *jumper) tabByID(id string) (*tab, *workspace) {
	for _, w := range pj.spaces {
		for _, t := range w.tabs {
			if t.id == id {
				return t, w
			}
		}
	}
	return nil, nil
}

// escapeMarkup keeps a program's words from being read as notification
// markup.
func escapeMarkup(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// floatBlocked moves w's tabs waiting on the user to the front, behind
// those already there, and back after the tab they came after once
// answered (or the option's off). The tab being looked at stays put.
func (pj *jumper) floatBlocked(w *workspace) {
	on := pj.settings.FloatBlocked
	floated := func() int {
		n := 0
		for _, t := range w.tabs {
			if t.notes.floated {
				n++
			}
		}
		return n
	}
	for _, t := range append([]*tab(nil), w.tabs...) {
		b := blocked(t)
		if !b {
			t.notes.held = false
		}
		if !t.notes.floated || (on && b) {
			continue
		}
		home := t.notes.home
		t.notes.floated, t.notes.home = false, nil
		to := floated()
		if i := w.index(home); home != nil && i >= 0 && !home.notes.floated {
			to = i + 1
			if i > w.index(t) {
				to = i
			}
		}
		w.moveTab(t, to)
	}
	if !on {
		return
	}
	for _, t := range append([]*tab(nil), w.tabs...) {
		if !blocked(t) || t.notes.floated || t.notes.held {
			continue
		}
		if w == pj.space() && t == pj.current() {
			t.notes.held = true
			continue
		}
		var home *tab
		for i := w.index(t) - 1; i >= 0 && home == nil; i-- {
			if !w.tabs[i].notes.floated {
				home = w.tabs[i]
			}
		}
		to := floated()
		t.notes.floated, t.notes.home = true, home
		w.moveTab(t, to)
	}
}

// index is t's place in w, or -1.
func (w *workspace) index(t *tab) int {
	for i, o := range w.tabs {
		if o == t {
			return i
		}
	}
	return -1
}

// moveTab moves t to index to, the shown tab staying shown.
func (w *workspace) moveTab(t *tab, to int) {
	from := w.index(t)
	if from < 0 || from == to || to < 0 || to >= len(w.tabs) {
		return
	}
	var shown *tab
	if w.active >= 0 && w.active < len(w.tabs) {
		shown = w.tabs[w.active]
	}
	tabs := append(w.tabs[:from:from], w.tabs[from+1:]...)
	tabs = append(tabs[:to:to], append([]*tab{t}, tabs[to:]...)...)
	w.tabs = tabs
	if shown != nil {
		w.active = w.index(shown)
	}
}
