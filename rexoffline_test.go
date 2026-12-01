package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/atlantis/pkg/client"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// rexServer is a test's own atlantis that can be stopped and started again
// on the same socket, its sessions kept (restored) over the restart.
type rexServer struct {
	t    *testing.T
	dir  string
	sock string
	cmd  *exec.Cmd
}

// testAtlantis is atlantis at the version go.mod pins, built once for
// the tests (an installed one may be older than the client).
func testAtlantis(t *testing.T) string {
	t.Helper()
	atlantisOnce.Do(func() {
		dir, err := os.MkdirTemp("", "pjatl")
		if err != nil {
			atlantisErr = err
			return
		}
		atlantisBin = filepath.Join(dir, "atlantis")
		cmd := exec.Command("go", "build", "-o", atlantisBin, "github.com/undefinedopcode/atlantis/cmd/atlantis")
		cmd.Env = append(os.Environ(), "GOWORK=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			atlantisErr = fmt.Errorf("building atlantis: %v: %s", err, out)
		}
	})
	if atlantisErr != nil {
		t.Skip(atlantisErr)
	}
	return atlantisBin
}

var (
	atlantisOnce sync.Once
	atlantisBin  string
	atlantisErr  error
)

// newRexServer starts a private atlantis, configured with initLua if
// given.
func newRexServer(t *testing.T, initLua ...string) *rexServer {
	t.Helper()
	testAtlantis(t)
	dir, err := os.MkdirTemp("", "pjrex")
	if err != nil {
		t.Fatal(err)
	}
	if len(initLua) > 0 {
		if err := os.WriteFile(filepath.Join(dir, "init.lua"), []byte(strings.Join(initLua, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := &rexServer{t: t, dir: dir, sock: filepath.Join(dir, "s")}
	t.Cleanup(func() { r.stop(); os.RemoveAll(dir) })
	r.start()
	return r
}

func (r *rexServer) start() {
	r.t.Helper()
	d := r.dir
	r.cmd = exec.Command(testAtlantis(r.t), "serve", "-socket", r.sock, "-listen", "", "-restore=true", "-shell", "/bin/sh",
		"-state-dir", filepath.Join(d, "state"), "-config", filepath.Join(d, "init.lua"))
	r.cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+d, "XDG_STATE_HOME="+d, "PS1=$ ")
	if err := r.cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("unix", r.sock); err == nil {
			c.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	r.t.Fatal("the server didn't start")
}

// stop ends it as a shutdown would (its state saved).
func (r *rexServer) stop() {
	if r.cmd == nil {
		return
	}
	r.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { r.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		r.cmd.Process.Kill()
		<-done
	}
	r.cmd = nil
}

// The server goes away: the tabs stay, under a note, and it's tried
// again; back (restarted, its sessions restored), the same session's
// attached again and its panes work.
func TestRexOffline(t *testing.T) {
	srv := newRexServer(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachRex(srv.sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the window", func() bool { return len(w.tabs) == 1 && w.tabs[0].root != nil })
	s := pj.rex[0]
	one := w.tabs[0]
	s.split(one.root, true)
	pump(t, pj, "the split", func() bool { return len(one.root.leaves()) == 2 })
	window, blocks := one.rexWindow, []string{one.root.leaves()[0].rexBlock, one.root.leaves()[1].rexBlock}

	srv.stop()
	pump(t, pj, "offline", func() bool { return s.offline })
	if len(w.tabs) != 1 || len(one.root.leaves()) != 2 || s.ended {
		t.Fatalf("tabs %d, panes %d, ended %v", len(w.tabs), len(one.root.leaves()), s.ended)
	}
	pj.view() // the note over the tab

	// Back: Reconnect attaches again, now.
	srv.start()
	pj.dispatch(zp.Click{ID: one.id + ".rexoff.retry"})
	pump(t, pj, "attached again", func() bool { return s.attached && !s.offline })
	if w.tabs[0].rexWindow != window || len(w.tabs[0].root.leaves()) != 2 {
		t.Fatalf("window %s (was %s), panes %d", w.tabs[0].rexWindow, window, len(w.tabs[0].root.leaves()))
	}
	p := w.tabs[0].root.leaves()[0]
	if p.rexBlock != blocks[0] {
		t.Fatalf("block %s, was %s", p.rexBlock, blocks[0])
	}
	run(p.term, "echo ba''ck")
	screenHas(t, p.term, &zp.TermScreen{}, "back")

	// The connection drops (the server stays): the retry after a second
	// attaches again by itself. A create lost with the old connection is
	// sent again (with its key) to the same server; one for a server
	// since restarted isn't.
	inst := s.conn.InstanceID()
	s.creates = []pendingCreate{
		{method: "session.new_window", payload: rex.Object{"session_id": s.id, "layout": rexShell(), "label": "again"},
			key: rex.NewKey(), at: time.Now(), instance: inst},
		{method: "session.new_window", payload: rex.Object{"session_id": s.id, "layout": rexShell(), "label": "stale"},
			key: rex.NewKey(), at: time.Now(), instance: "another"},
	}
	s.conn.Close()
	pump(t, pj, "offline again", func() bool { return s.offline })
	pump(t, pj, "the retry", func() bool { return s.attached && len(w.tabs) == 2 })
	if w.tabs[1].name != "again" {
		t.Fatalf("the second window %q", w.tabs[1].name)
	}
	s.closeWindow(w.tabs[1])
	pump(t, pj, "one window", func() bool { return len(w.tabs) == 1 })

	// Saved, and attached again by a new app: its windows wait as tabs
	// under their names, then the view comes.
	saved := pj.session()
	if len(saved.Workspaces) != 1 || len(saved.Workspaces[0].Rex) != 1 {
		t.Fatalf("saved %+v", saved.Workspaces)
	}
	sr := saved.Workspaces[0].Rex[0]
	if sr.Session != s.id || sr.Server != srv.sock || len(sr.Windows) != 1 || sr.Windows[0].ID != window {
		t.Fatalf("saved %+v", sr)
	}
	pj2 := testJumper(t)
	pj2.theme = &zp.DarkTheme
	pj2.posts = make(chan func(), 256)
	w2 := &workspace{id: "w2", name: "W"}
	pj2.spaces = []*workspace{w2}
	pj2.restoreRex(w2, sr)
	if len(w2.tabs) != 1 || w2.tabs[0].rexWindow != window || w2.tabs[0].root.term == nil {
		t.Fatalf("placeholder tabs %d", len(w2.tabs))
	}
	pj2.view()
	pump(t, pj2, "the restored session", func() bool {
		return len(pj2.rex) == 1 && pj2.rex[0].attached && len(w2.tabs) == 1 && len(w2.tabs[0].root.leaves()) == 2
	})
	pj2.rex[0].detach()
}

// A restored session whose server isn't there waits for it; one the
// server no longer has closes.
func TestRexRestoreWaiting(t *testing.T) {
	srv := newRexServer(t)
	c, err := rex.Dial(context.Background(), clientEP(srv.sock), rex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Call(context.Background(), "session.create", rex.Object{"label": "kept",
		"initial_windows": []any{rex.Object{"layout": rexShell()}}})
	c.Close()
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r["session_id"].(string)
	srv.stop()

	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	pj.restoreRex(w, sessionRex{Server: srv.sock, Session: id, Label: "kept", Windows: []sessionRexWindow{{ID: "window:x", Label: "build"}}})
	s := pj.rex[0]
	pump(t, pj, "waiting", func() bool { return s.offline })
	if len(w.tabs) != 1 || w.tabs[0].name != "build" {
		t.Fatalf("tabs %d", len(w.tabs))
	}
	pj.view()

	srv.start()
	s.attempt = 0
	s.reconnect()
	// Its saved window isn't the session's: that tab goes, the real one comes.
	pump(t, pj, "attached", func() bool { return s.attached && len(w.tabs) == 1 && w.tabs[0].rexWindow != "window:x" })

	// A session the server no longer has: closed.
	pj.restoreRex(w, sessionRex{Server: srv.sock, Session: "session:gone"})
	pump(t, pj, "the missing session closed", func() bool { return len(pj.rex) == 1 })
}

func clientEP(sock string) client.Endpoint {
	ep, _ := rex.ParseAddress(sock)
	return ep
}
