package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

// Connecting with no server here: asked, started (atlantis server start,
// on a socket of the test's own), attached; then stopped, as the app
// started it. Nothing of the user's: its own XDG directories.
func TestLocalServer(t *testing.T) {
	bin := testAtlantis(t)
	dir, err := os.MkdirTemp("", "pjlocal")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for _, v := range []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR"} {
		os.MkdirAll(filepath.Join(dir, v), 0o700)
		t.Setenv(v, filepath.Join(dir, v))
	}
	sock := filepath.Join(dir, "s")
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	pj.settings.LocalServer, pj.settings.LocalServerPath, pj.settings.LocalSocket = "atlantis", bin, sock
	pj.settings.LocalFlags = "--listen= --shell=/bin/sh" // no TCP: the user's may hold the port
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	t.Cleanup(func() { // whatever it started, by its pid
		if pj.local.ours > 0 {
			syscall.Kill(pj.local.ours, syscall.SIGTERM)
		}
	})

	// Off: nothing asked.
	pj.settings.StartLocal = "off"
	if err := pj.attachRex(sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the session to end", func() bool { return len(pj.rex) == 0 })
	if pj.askStart != nil {
		t.Fatal("asked")
	}

	pj.settings.StartLocal = ""
	if err := pj.attachRex(sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the question", func() bool { return pj.askStart != nil })
	pj.startAskView()
	pj.dispatch(zp.Click{ID: "startask.ok"})
	pump(t, pj, "the session", func() bool { return len(w.tabs) == 1 && w.tabs[0].root.rexBlock != "" })
	if pj.local.ours == 0 || pj.local.err != "" {
		t.Fatalf("local %+v", pj.local)
	}
	if _, err := os.Stat(filepath.Join(dir, "XDG_STATE_HOME", "atlantis", "server.log")); err != nil || pj.localLog() == "" {
		t.Fatalf("log %q: %v", pj.localLog(), err)
	}
	pump(t, pj, "its status", func() bool { return pj.local.checked && !pj.local.checking && pj.local.running })
	if pj.local.pid != pj.local.ours || pj.local.socket != sock {
		t.Fatalf("local %+v", pj.local)
	}
	pj.localSection() // drawn

	// Started again: it was running already, and is still ours.
	ours := pj.local.ours
	done := false
	pj.startLocal(func(err error) { done = err == nil })
	pump(t, pj, "start again", func() bool { return done })
	if pj.local.ours != ours {
		t.Fatalf("ours %d, was %d", pj.local.ours, ours)
	}

	// One the app didn't start is asked about.
	pj.local.ours = 0
	pj.stopLocal(false)
	if !pj.local.confirmStop {
		t.Fatal("not asked")
	}
	pj.dispatch(zp.Click{ID: "stopask.ok"})
	pump(t, pj, "it to stop", func() bool {
		return !pj.local.stopping && !pj.local.checking && pj.local.checked && !pj.local.running
	})
	if pj.local.err != "" {
		t.Fatal(pj.local.err)
	}
	if err := syscall.Kill(ours, 0); err == nil {
		// Gone soon after it closes its socket.
		pump(t, pj, "its process", func() bool { return syscall.Kill(ours, 0) != nil })
	}
	pj.rex[0].end("")
}
