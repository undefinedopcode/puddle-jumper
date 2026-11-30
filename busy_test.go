package main

import (
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

func TestBusy(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil { // sh -c "sleep 30": sleep is in the shell's group
		t.Fatal(err)
	}
	idle := pj.current().focus.term
	idle.Resize(80, 24, 8, 16) // starts it
	for i := 0; i < 100 && idle.ForegroundPid() <= 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if idle.ForegroundPid() <= 0 {
		t.Fatal("didn't start")
	}
	if rs := runningIn(pj.space()); len(rs) != 0 {
		t.Fatalf("idle shell is busy: %v", rs)
	}
	// With job control, a command runs as the foreground job.
	pj.cmd = []string{"sh", "-c", "set -m; sleep 30; :"}
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	pj.current().focus.term.Resize(80, 24, 8, 16) // starts it
	var rs []running
	for range 100 {
		if rs = runningIn(pj.space()); len(rs) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(rs) != 1 || rs[0].program != "sleep" {
		t.Fatalf("running %v", rs)
	}
}

func TestConfirmClose(t *testing.T) {
	home(t)
	pj := testJumper(t)
	busy := map[*pane]string{}
	old := busyOf
	busyOf = func(p *pane) (string, bool) { s, ok := busy[p]; return s, ok }
	t.Cleanup(func() { busyOf = old })

	a := pj.newSpace("A", "", "")
	pj.newTab("")
	b := pj.newSpace("B", "", "")
	pj.switchTo(1)
	pj.newTab("")
	pj.newTab("")
	busy[b.tabs[1].focus] = "vim"

	// Closing B asks, naming vim; Cancel keeps it.
	pj.spaceEvent(zp.Click{ID: "ws.close"})
	if pj.wsClosing != b || len(pj.wsRunning) != 1 || !strings.HasPrefix(pj.wsRunning[0].String(), "vim (") {
		t.Fatalf("closing %v, running %v", pj.wsClosing, pj.wsRunning)
	}
	pj.spaceEvent(zp.Click{ID: "ws.close.cancel"})
	if len(pj.spaces) != 2 {
		t.Fatal("closed on Cancel")
	}

	// Quitting asks too; with the setting off, neither does.
	pj.quit()
	if len(pj.quitting) != 1 {
		t.Fatalf("quitting %v", pj.quitting)
	}
	pj.quitEvent(zp.Click{ID: "quit.cancel"})
	pj.settings.ConfirmClose = false
	pj.spaceEvent(zp.Click{ID: "ws.close"})
	if len(pj.spaces) != 1 || pj.space() != a {
		t.Fatal("didn't close without asking")
	}
}
