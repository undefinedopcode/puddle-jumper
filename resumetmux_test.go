package main

import (
	"sync/atomic"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// Restored with the tab shown when saved: a local tab, a Rex window or a
// tmux window. The sessions reattaching don't take the shown tab for their
// current window (tmux's is changed after the save, to tell them apart);
// and the Rex session comes back with tmux shown (the reported bug).
func TestRestoreShownTab(t *testing.T) {
	home(t)
	tm := tmuxServer(t)
	srv := newRexServer(t)
	for _, shown := range []string{"local", "rex", "tmux"} {
		t.Run(shown, func(t *testing.T) {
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
			pump(t, pj, "the tmux windows", func() bool { return len(w.tabs) == 4 && !pj.tmux[0].attaching })
			var want *tab
			for _, tb := range w.tabs {
				switch {
				case shown == "local" && tb.remote == nil,
					shown == "rex" && tb.rexWindow != "",
					shown == "tmux" && tb.tmux != nil && tb.name == "two":
					want = tb
				}
			}
			pj.goToTab(want.id)
			pump(t, pj, "tmux following", func() bool {
				return shown != "tmux" || tm("display-message", "-p", "-t", "t", "#{window_name}") == "two"
			})
			pj.saveSession()
			pj.shutdown()
			if shown == "tmux" {
				tm("select-window", "-t", "t:one") // tmux's current is another now
			}

			pj2 := testJumper(t)
			pj2.theme = &zp.DarkTheme
			pj2.posts = make(chan func(), 256)
			if !pj2.restoreSession() {
				t.Fatal("nothing restored")
			}
			pj2.switchTo(pj2.cur)
			w2 := pj2.space()
			pump(t, pj2, "the sessions reattached", func() bool {
				return len(pj2.rex) == 1 && pj2.rex[0].attached && len(pj2.tmux) == 1 && !pj2.tmux[0].attaching && len(w2.tabs) == 4 && w2.hold == nil
			})
			got := pj2.current()
			ok := false
			switch shown {
			case "local":
				ok = got.remote == nil
			case "rex":
				ok = got.rexWindow == want.rexWindow
			case "tmux":
				ok = got.tmux != nil && got.window == want.window
			}
			if !ok {
				t.Errorf("shown %q (tmux %v, Rex %q), want the %s tab", tabTitle(got), got.tmux != nil, got.rexWindow, shown)
			}
			pj2.shutdown()
		})
	}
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
