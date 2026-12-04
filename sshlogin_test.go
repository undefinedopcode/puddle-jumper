package main

import (
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// ssh's questions reach the app through the askpass helper, one at a
// time; the answer typed goes back, a cancel fails the helper, and a
// question ssh ends goes away.
func TestSSHAskpass(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	pj := testJumper(t)
	pj.posts = make(chan func(), 64)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	w, env := pj.sshLoginFor("ssh://me@build:2222/run/x.sock")
	sock := ""
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, askpassEnv+"="); ok {
			sock = v
		}
	}
	if sock == "" || !strings.Contains(strings.Join(env, " "), "SSH_ASKPASS_REQUIRE=force") {
		t.Fatalf("env %q", env)
	}
	// Runs posted work until cond holds.
	until := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for !cond() {
			select {
			case f := <-pj.posts:
				f()
			case <-deadline:
				t.Fatalf("waiting for %s", what)
			}
		}
	}
	type result struct {
		code int
		out  string
	}
	ask := func(req askpassRequest) chan result {
		ch := make(chan result, 1)
		go func() {
			var b strings.Builder
			code := askpass(sock, req, &b)
			ch <- result{code, b.String()}
		}()
		return ch
	}

	// A passphrase, typed (masked) and submitted.
	r1 := ask(askpassRequest{Prompt: "Enter passphrase for key '/k': "})
	until("the question", func() bool { return len(pj.ssh.asks) == 1 })
	if v := pj.sshAskView(); v == nil {
		t.Fatal("no view")
	}
	pj.sshAskEvent(zp.TextChanged{ID: "sshask.field", Text: "open sesame"})
	pj.sshAskEvent(zp.Submit{ID: "sshask.field"})
	if r := <-r1; r.code != 0 || r.out != "open sesame\n" {
		t.Errorf("passphrase: %+v", r)
	}
	// A host key: Connect answers yes.
	r2 := ask(askpassRequest{Prompt: "Are you sure you want to continue connecting (yes/no/[fingerprint])? "})
	until("the host key", func() bool { return len(pj.ssh.asks) == 1 })
	pj.sshAskEvent(zp.Click{ID: "sshask.yes"})
	if r := <-r2; r.code != 0 || r.out != "yes\n" {
		t.Errorf("host key: %+v", r)
	}
	// Cancelled: the helper fails, so ssh gives up.
	r3 := ask(askpassRequest{Prompt: "me@build's password: "})
	until("the password", func() bool { return len(pj.ssh.asks) == 1 })
	pj.sshAskEvent(zp.Click{ID: "sshask.cancel"})
	if r := <-r3; r.code != 1 || r.out != "" {
		t.Errorf("cancel: %+v", r)
	}
	if len(pj.ssh.asks) != 0 {
		t.Errorf("left: %d", len(pj.ssh.asks))
	}

	// What ssh says goes a line at a time, for the dialog or the status.
	w.Write([]byte("Pushed a login request to your device.\nWaiting"))
	w.Write([]byte(" for you...\n"))
	until("the notes", func() bool { return len(pj.ssh.notes) == 2 })
	if n := pj.sshNotesSince(time.Now().Add(-time.Minute), "build:2222"); len(n) != 2 || n[1] != "Waiting for you..." {
		t.Errorf("notes %q", n)
	}
	if !strings.Contains(pj.statusMsg, "build:2222: Waiting for you...") {
		t.Errorf("status %q", pj.statusMsg)
	}
}
