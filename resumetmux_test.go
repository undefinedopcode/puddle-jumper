package main

import (
	"sync/atomic"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// Reported: with a tmux tab shown when the session was saved, the Rex
// sessions in it didn't come back at startup. Saved with tmux shown,
// restored: the Rex session attaches again, and the tmux tab is shown.
func TestRestoreRexWithTmuxShown(t *testing.T) {
	home(t)
	tmuxServer(t)
	srv := newRexServer(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	pj.newSpace("A", "", "")
	w := pj.space()
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	if err := pj.attachRex(srv.sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the Rex window", func() bool { return len(pj.rex) == 1 && pj.rex[0].attached && len(w.tabs) == 2 })
	if err := pj.attachTmuxIn(w, "", "t"); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the tmux windows", func() bool { return len(w.tabs) == 4 })
	var tmuxTab *tab
	for _, tb := range w.tabs {
		if tb.tmux != nil {
			tmuxTab = tb
			break
		}
	}
	pj.goToTab(tmuxTab.id)
	if pj.current().tmux == nil {
		t.Fatal("tmux not shown")
	}

	pj.saveSession()

	pj2 := testJumper(t)
	pj2.theme = &zp.DarkTheme
	pj2.posts = make(chan func(), 256)
	if !pj2.restoreSession() {
		t.Fatal("nothing restored")
	}
	pump(t, pj2, "the Rex session attached", func() bool { return len(pj2.rex) == 1 && pj2.rex[0].attached })
	pump(t, pj2, "the tmux windows", func() bool { return len(pj2.tmux) == 1 && len(pj2.space().tabs) == 4 })
}

// The reported case: quitting with a tmux tab shown lost the Rex session
// from the saved session. Shutting down detached the Rex sessions (ending
// them) while run's goroutine still went on, and a late event (the tmux
// client's) saved the session again without them. Now shutdown waits for
// run, and nothing's saved once it starts.
func TestShutdownKeepsRexSaved(t *testing.T) {
	home(t)
	srv := newRexServer(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	if err := pj.attachRex(srv.sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the Rex window", func() bool { return len(pj.rex) == 1 && pj.rex[0].attached })
	pj.saveSession()
	hasRex := func() bool {
		s, _, err := readSession()
		return err == nil && s != nil && len(s.Workspaces) == 1 && len(s.Workspaces[0].Rex) == 1
	}
	if !hasRex() {
		t.Fatal("not saved with the Rex session")
	}

	// run's goroutine still busy for a moment: shutdown waits for it.
	rs := pj.rex[0]
	pj.runDone = make(chan struct{})
	var runEnded atomic.Bool
	go func() {
		time.Sleep(150 * time.Millisecond)
		if rs.ended {
			t.Error("detached while run went on")
		}
		runEnded.Store(true)
		close(pj.runDone)
	}()
	pj.shutdown()
	if !runEnded.Load() || !rs.ended {
		t.Fatalf("shutdown: waited %v, detached %v", runEnded.Load(), rs.ended)
	}
	// A late event's save (as the tmux client's was): the session keeps
	// the Rex session.
	pj.saveSession()
	if !hasRex() {
		t.Fatal("saved without the Rex session after shutdown")
	}
}
