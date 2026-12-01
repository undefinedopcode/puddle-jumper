package main

import (
	"slices"
	"strconv"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// Notifications in the window (zeropoint's Toaster), while it has the
// keyboard: a tab you aren't looking at needs you, finished or failed
// (OSC 7501; the desktop's notification when the window isn't focused,
// never both); a Rex script's client.notify; and copies, their progress
// and how they ended.

const cmdFocusToasts = "focus-notifications"

// noteToast is a notification PuddleJumper keeps for itself: a script's,
// or a copy's end. A tab's comes from its status (tabNotes.toast).
type noteToast struct {
	key     string
	tab     string // the tab it's about, shown on a click ("" none)
	title   string
	body    string
	kind    zp.ToastKind
	timeout time.Duration
	at      time.Time
}

var toastCorners = []zp.Option{
	{Value: "top-right", Label: "Top right"}, {Value: "bottom-right", Label: "Bottom right"},
	{Value: "top-left", Label: "Top left"}, {Value: "bottom-left", Label: "Bottom left"},
	{Value: "off", Label: "Off"},
}

func validCorner(v string) bool {
	return slices.ContainsFunc(toastCorners, func(o zp.Option) bool { return o.Value == v })
}

// toastsOn says whether notifications show in the window (else on the
// desktop; copies show in the window either way).
func (pj *jumper) toastsOn() bool { return pj.settings.Toasts != "off" }

// finishedFor is how long a finished program's, or a copy's, notification
// stays.
func (pj *jumper) finishedFor() time.Duration {
	return time.Duration(pj.settings.ToastSeconds) * time.Second
}

// addNote shows a notification of PuddleJumper's own.
func (pj *jumper) addNote(n noteToast) {
	pj.noteGen++
	n.key, n.at = "note:"+strconv.Itoa(pj.noteGen), time.Now()
	pj.notes = append(pj.notes, &n)
}

func (pj *jumper) dropNote(key string) {
	pj.notes = slices.DeleteFunc(pj.notes, func(n *noteToast) bool { return n.key == key })
}

// statusPane is the pane in t that holds r.
func statusPane(t *tab, r *statusRec) *pane {
	for _, p := range t.root.leaves() {
		for _, x := range p.status {
			if x == r {
				return p
			}
		}
	}
	return nil
}

type shownToast struct {
	zp.Toast
	at time.Time
}

// toaster is the window's notifications.
func (pj *jumper) toaster() *zp.El {
	corner := map[string]zp.Corner{"top-right": zp.TopRight, "bottom-right": zp.BottomRight,
		"top-left": zp.TopLeft, "bottom-left": zp.BottomLeft}[pj.settings.Toasts]
	return zp.Toaster(pj.theme, "toasts", pj.toastList(), zp.ToasterSpec{Corner: corner, Inset: zp.Edges{Bottom: 26}})
}

// toastList is the notifications to show, oldest first.
func (pj *jumper) toastList() []zp.Toast {
	var list []shownToast
	for _, w := range pj.spaces {
		for _, t := range w.tabs {
			if !t.notes.toast {
				continue
			}
			r := tabStatus(t)
			if r == nil || rank(r) < 2 {
				continue
			}
			list = append(list, shownToast{pj.tabToast(w, t, r), t.notes.toastAt})
		}
	}
	for _, fc := range pj.copies {
		if !fc.shown {
			continue
		}
		frac := 0.0
		if fc.total > 0 {
			frac = float64(fc.done) / float64(fc.total)
		}
		list = append(list, shownToast{zp.Toast{Key: "copy:" + strconv.Itoa(fc.id), Title: fc.what, Progress: frac,
			Buttons: []zp.ToastButton{{ID: "cancel", Label: "Cancel"}}}, fc.at})
	}
	for _, n := range pj.notes {
		ts := zp.Toast{Key: n.key, Title: n.title, Body: n.body, Kind: n.kind, Timeout: n.timeout, Progress: zp.NoProgress}
		if n.tab != "" {
			ts.Buttons = []zp.ToastButton{{ID: "show", Label: "Show", Primary: true}}
		}
		list = append(list, shownToast{ts, n.at})
	}
	slices.SortStableFunc(list, func(a, b shownToast) int { return a.at.Compare(b.at) })
	toasts := make([]zp.Toast, len(list))
	for i, s := range list {
		toasts[i] = s.Toast
	}
	return toasts
}

// tabToast is a tab's notification: what its program says, a live
// thumbnail of its prompt, Show and Dismiss.
func (pj *jumper) tabToast(w *workspace, t *tab, r *statusRec) zp.Toast {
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
	ts := zp.Toast{Key: "tab:" + t.id, Title: title, Body: strings.Join(body, ": "), Progress: zp.NoProgress,
		Buttons: []zp.ToastButton{{ID: "dismiss", Label: "Dismiss"}, {ID: "show", Label: "Show", Primary: true}}}
	switch r.state {
	case zp.TermStatusBlocked:
		ts.Kind = zp.ToastWarning
	case zp.TermStatusError:
		ts.Kind = zp.ToastError
	case zp.TermStatusDone:
		ts.Kind, ts.Timeout = zp.ToastSuccess, pj.finishedFor()
	}
	if p := statusPane(t, r); p != nil && p.term != nil {
		ts.Media = zp.TerminalPreview(pj.paneChrome(p), p.term).PreviewTail(4)
	}
	return ts
}

// toastEvent handles the notifications' events.
func (pj *jumper) toastEvent(ev zp.Event) bool {
	var key, action string
	switch e := ev.(type) {
	case zp.ToastAction:
		key, action = e.Key, e.Action
	case zp.ToastActivated:
		key, action = e.Key, "show"
	case zp.ToastDismissed:
		key, action = e.Key, "dismiss"
	default:
		return false
	}
	kind, id, _ := strings.Cut(key, ":")
	switch kind {
	case "tab":
		if t, _ := pj.tabByID(id); t != nil {
			t.notes.toast = false
			if action == "show" {
				pj.goToTab(id)
			}
		}
	case "copy":
		n, _ := strconv.Atoi(id)
		for _, fc := range pj.copies {
			if fc.id == n {
				switch action {
				case "cancel":
					fc.cancel()
				case "dismiss":
					fc.shown = false // still copying, out of sight
				}
			}
		}
	case "note":
		for _, n := range pj.notes {
			if n.key == key && action == "show" && n.tab != "" {
				pj.goToTab(n.tab)
			}
		}
		if action != "" {
			pj.dropNote(key)
		}
	}
	pj.refocus()
	return true
}

// focusToasts gives the keyboard to the newest notification.
func (pj *jumper) focusToasts() {
	if pj.win == nil || !pj.win.FocusToasts() {
		pj.showStatus("No notifications", 3*time.Second)
	}
}
