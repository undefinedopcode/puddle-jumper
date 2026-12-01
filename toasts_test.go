package main

import (
	"strings"
	"sync"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

// A tab you aren't looking at that needs you: a toast while the window is
// focused (following its status, gone once the tab's shown), the
// desktop's notification while it isn't, never both.
func TestAttentionToasts(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	var mu sync.Mutex
	var notes []desktop.Notification
	pj.notify = func(n desktop.Notification) { mu.Lock(); notes = append(notes, n); mu.Unlock() }
	desktopNotes := func() int { mu.Lock(); defer mu.Unlock(); return len(notes) }
	pj.newSpace("A", "", "")
	for range 2 {
		if err := pj.newTab(""); err != nil {
			t.Fatal(err)
		}
	}
	w := pj.space()
	a, b := w.tabs[0], w.tabs[1]
	pj.show(0)
	pj.winFocused = true
	pj.ct = pj.chrome()

	b.focus.setStatus(zp.TerminalStatus{State: zp.TermStatusBlocked, Kind: zp.TermNeedsPermission, App: "claude"})
	pj.watchPrograms()
	ts := pj.toastList()
	if len(ts) != 1 || ts[0].Key != "tab:"+b.id || ts[0].Kind != zp.ToastWarning || ts[0].Timeout != 0 ||
		!strings.HasPrefix(ts[0].Title, "Needs approval") || ts[0].Media == nil || desktopNotes() != 0 {
		t.Fatalf("toasts %+v, %d desktop", ts, desktopNotes())
	}
	// Its status changes: the same toast, updated.
	b.focus.setStatus(zp.TerminalStatus{State: zp.TermStatusBlocked, Kind: zp.TermNeedsAnswer, App: "claude", Message: "Which file?"})
	pj.watchPrograms()
	if ts = pj.toastList(); len(ts) != 1 || !strings.HasPrefix(ts[0].Title, "Question") || !strings.Contains(ts[0].Body, "Which file?") {
		t.Fatalf("updated %+v", ts)
	}
	// Show: the tab, and the toast's gone.
	pj.dispatch(zp.ToastAction{ID: "toasts", Key: "tab:" + b.id, Action: "show"})
	pj.watchPrograms()
	if pj.current() != b || len(pj.toastList()) != 0 {
		t.Fatalf("shown %v, toasts %+v", pj.current().id, pj.toastList())
	}

	// Finished: it goes by itself after a while.
	a.focus.setStatus(zp.TerminalStatus{State: zp.TermStatusDone, App: "make"})
	pj.watchPrograms()
	if ts = pj.toastList(); len(ts) != 1 || ts[0].Kind != zp.ToastSuccess || ts[0].Timeout != 6*time.Second {
		t.Fatalf("done %+v", ts)
	}
	pj.dispatch(zp.ToastDismissed{ID: "toasts", Key: "tab:" + a.id, Reason: zp.ToastTimedOut})
	pj.watchPrograms()
	if len(pj.toastList()) != 0 {
		t.Fatal("dismissed, but back")
	}

	// Showing the tab any other way clears it too.
	a.focus.setStatus(zp.TerminalStatus{State: zp.TermStatusError, App: "make"})
	pj.watchPrograms()
	if ts = pj.toastList(); len(ts) != 1 || ts[0].Kind != zp.ToastError {
		t.Fatalf("failed %+v", ts)
	}
	pj.goToTab(a.id)
	pj.watchPrograms()
	if pj.current() != a || len(pj.toastList()) != 0 {
		t.Fatal("shown, still toasted")
	}

	// Unfocused: the desktop's, and no toast.
	pj.winFocused = false
	b.focus.setStatus(zp.TerminalStatus{State: zp.TermStatusBlocked, App: "claude"})
	pj.watchPrograms()
	if len(pj.toastList()) != 0 || desktopNotes() != 1 {
		t.Fatalf("unfocused: toasts %+v, %d desktop", pj.toastList(), desktopNotes())
	}

	// Off: the desktop's, focused or not.
	pj.winFocused = true
	pj.settings.Toasts = "off"
	b.focus.setStatus(zp.TerminalStatus{State: zp.TermStatusBlocked, App: "claude", Message: "again"})
	b.notes.at = time.Time{}
	pj.watchPrograms()
	if len(pj.toastList()) != 0 || desktopNotes() != 2 {
		t.Fatalf("off: toasts %+v, %d desktop", pj.toastList(), desktopNotes())
	}

	// A script's notice, focused: a toast that shows its tab.
	pj.settings.Toasts = "bottom-left"
	if err := pj.scriptNotify("Deployed", "to staging", b.focus, nil); err != nil {
		t.Fatal(err)
	}
	if ts = pj.toastList(); len(ts) != 1 || !strings.HasPrefix(ts[0].Title, "Deployed — ") || len(ts[0].Buttons) != 1 || desktopNotes() != 2 {
		t.Fatalf("script %+v", ts)
	}
	pj.dispatch(zp.ToastActivated{ID: "toasts", Key: ts[0].Key})
	if pj.current() != b || len(pj.notes) != 0 {
		t.Fatal("script toast: not shown")
	}
}
