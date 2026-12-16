package main

import (
	"strings"
	"testing"

	"github.com/undefinedopcode/zeropoint/desktop"
	"github.com/undefinedopcode/zeropoint/web"
)

// A page's notification goes to the desktop (naming its site; one that
// needs dealing with stays); one with its tag replaces it; a click shows
// its tab; the page closing it, or the desktop's, forgets it. Asking
// says what for.
func TestWebNotifications(t *testing.T) {
	pj := webJumper(t)
	pj.posts = make(chan func(), 16)
	drain := func() {
		for {
			select {
			case f := <-pj.posts:
				f()
			default:
				return
			}
		}
	}
	var got []desktop.Notification
	pj.notify = func(n desktop.Notification) { got = append(got, n) }
	pj.openWebTab("https://e.com/a")
	tb := pj.current()
	p := tb.focus
	loaded(t, p)
	notes := &webNotifier{pj: pj}
	notes.setPane(p.id)
	notes.Show(web.Notification{ID: "n1", Origin: "https://www.e.com", Title: "Hi", Body: "a <b>", Tag: "t", RequireInteraction: true})
	drain()
	if len(got) != 1 || got[0].Title != "Hi" || got[0].Body != "a &lt;b&gt;\ne.com" || got[0].Timeout != -1 || pj.webNotes["n1"] == nil {
		t.Fatalf("shown %+v", got)
	}
	nid := pj.webNotes["n1"].nid
	notes.Show(web.Notification{ID: "n2", Origin: "https://e.com", Title: "Again", Tag: "t", Replaces: "n1"})
	drain()
	if len(got) != 2 || got[1].Replaces != nid || pj.webNotes["n1"] != nil || got[1].Timeout != 0 {
		t.Fatalf("replaced %+v %v", got, pj.webNotes)
	}
	// A click: its tab's shown.
	pj.openWebTab("https://e.com/b")
	if pj.current() == tb {
		t.Fatal("still on the first tab")
	}
	if !pj.webNoteEvent(desktop.NotificationEvent{ID: pj.webNotes["n2"].nid, Action: "default"}) || pj.current() != tb {
		t.Fatal("click didn't show its tab")
	}
	// Closed by the desktop, then by the page: forgotten.
	if !pj.webNoteEvent(desktop.NotificationEvent{ID: pj.webNotes["n2"].nid, Closed: true, Reason: 2}) || len(pj.webNotes) != 0 {
		t.Fatal("not forgotten")
	}
	notes.Show(web.Notification{ID: "n3", Origin: "https://e.com", Title: "Three"})
	drain()
	notes.Close("n3")
	drain()
	if len(pj.webNotes) != 0 || pj.webNoteEvent(desktop.NotificationEvent{ID: 99, Action: "default"}) {
		t.Fatal("page's close")
	}
	// From a pane that's gone: nothing.
	(&webNotifier{pj: pj, pane: "gone"}).Show(web.Notification{ID: "n4", Title: "x"})
	drain()
	if len(got) != 3 {
		t.Fatalf("shown for no pane: %d", len(got))
	}
	if s := permTitle("https://www.e.com", []string{"notifications"}); !strings.HasSuffix(s, "e.com wants to show notifications") {
		t.Error(s)
	}
}
