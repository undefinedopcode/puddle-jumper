package main

import (
	"image/png"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/undefinedopcode/zeropoint/desktop"
	"github.com/undefinedopcode/zeropoint/web"
)

// webNotifier shows a web pane's pages' notifications on the desktop: a
// click shows its tab and tells the page; the page closing one closes
// it. Which pages may is the person's say (webPerms, "notifications").
type webNotifier struct {
	pj   *jumper
	mu   sync.Mutex
	pane string // its pane's id (once it has one)
}

func (w *webNotifier) setPane(id string) {
	w.mu.Lock()
	w.pane = id
	w.mu.Unlock()
}

func (w *webNotifier) Show(n web.Notification) {
	w.mu.Lock()
	pane := w.pane
	w.mu.Unlock()
	w.pj.post(func() { w.pj.webNotify(pane, n) })
}

func (w *webNotifier) Close(id string) { w.pj.post(func() { w.pj.webNoteClose(id) }) }

// webNote is a page's notification on the desktop.
type webNote struct {
	id     string    // the page's (web.Notification's)
	pane   string    // the web pane's
	z      *web.Zero // (to tell the page)
	icon   string    // its icon's file, removed with it ("": none)
	nid    uint32    // the desktop's (0: not yet)
	closed bool      // the page closed it before the desktop answered
}

// webNotify shows a page's notification (from pane, gone or not).
func (pj *jumper) webNotify(pane string, n web.Notification) {
	_, _, p := pj.paneOf(pane)
	if p == nil || p.web == nil {
		return
	}
	site := n.Origin
	if u, err := url.Parse(n.Origin); err == nil && u.Host != "" {
		site = strings.TrimPrefix(u.Host, "www.")
	}
	body := escapeMarkup(n.Body)
	if body != "" {
		body += "\n"
	}
	body += escapeMarkup(site)
	note := desktop.Notification{App: "PuddleJumper", Icon: "web-browser", Title: n.Title, Body: body,
		DesktopEntry: "puddle-jumper", Actions: []desktop.Action{{ID: "default", Label: "Show"}}}
	if n.RequireInteraction {
		note.Timeout = -1
	}
	if pj.webNotes == nil {
		pj.webNotes = map[string]*webNote{}
	}
	if old := pj.webNotes[n.Replaces]; old != nil && n.Replaces != "" {
		note.Replaces = old.nid
		pj.dropWebNote(old)
	}
	wn := &webNote{id: n.ID, pane: pane, z: p.web.z}
	pj.webNotes[n.ID] = wn
	if pj.notify != nil { // (a test's)
		pj.notify(note)
		pj.webNoteSeq++
		wn.nid = pj.webNoteSeq
		return
	}
	if n.Icon != nil {
		wn.icon = webNoteIcon(n)
		if wn.icon != "" {
			note.Icon = wn.icon
		}
	}
	if pj.win != nil {
		pj.watchNotifications()
	}
	go func() {
		nid, err := desktop.Notify(note)
		if err != nil {
			log.Printf("puddle-jumper: notifying: %v", err)
		}
		pj.post(func() {
			wn.nid = nid
			if wn.closed && nid != 0 {
				go desktop.CloseNotification(nid)
			}
		})
	}()
}

// webNoteIcon writes a notification's icon where the desktop can read
// it: the cache's (removed with the notification).
func webNoteIcon(n web.Notification) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	dir = filepath.Join(dir, "puddle-jumper", "notifications")
	if os.MkdirAll(dir, 0o700) != nil {
		return ""
	}
	name := filepath.Join(dir, n.ID+".png")
	f, err := os.Create(name)
	if err != nil {
		return ""
	}
	err = png.Encode(f, n.Icon)
	if f.Close() != nil || err != nil {
		os.Remove(name)
		return ""
	}
	return name
}

// webNoteClose closes a page's notification, as the page asked.
func (pj *jumper) webNoteClose(id string) {
	wn := pj.webNotes[id]
	if wn == nil {
		return
	}
	pj.dropWebNote(wn)
	wn.closed = true
	if wn.nid != 0 && pj.notify == nil {
		go desktop.CloseNotification(wn.nid)
	}
}

func (pj *jumper) dropWebNote(wn *webNote) {
	delete(pj.webNotes, wn.id)
	if wn.icon != "" {
		os.Remove(wn.icon)
	}
}

// webNoteEvent is the desktop telling of a page's notification: a click
// shows its tab and tells the page, as does its going. It reports
// whether e was one of a page's.
func (pj *jumper) webNoteEvent(e desktop.NotificationEvent) bool {
	if e.ID == 0 {
		return false
	}
	for _, wn := range pj.webNotes {
		if wn.nid != e.ID {
			continue
		}
		if e.Closed {
			pj.dropWebNote(wn)
			wn.z.NotificationClosed(wn.id)
		} else if e.Action == "default" {
			wn.z.NotificationClicked(wn.id)
			if _, t, _ := pj.paneOf(wn.pane); t != nil {
				pj.goToTab(t.id)
				if pj.win != nil {
					pj.win.RequestAttention()
				}
			}
		}
		return true
	}
	return false
}
