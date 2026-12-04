package rex

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/undefinedopcode/atlantis/pkg/client"
)

func TestParseAddress(t *testing.T) {
	for _, s := range []string{"", "unix:", "unix://"} {
		ep, err := ParseAddress(s)
		if err != nil || ep.Socket != LocalSocket() {
			t.Errorf("%q: %+v %v", s, ep, err)
		}
	}
	ep, err := ParseAddress(" https://bob@box.example:8443 ")
	if err != nil || ep.URL != "wss://box.example:8443/api/control" || ep.Account != "bob" {
		t.Errorf("%+v %v", ep, err)
	}
	if ep, _ := ParseAddress("/tmp/x.sock"); ep.Socket != "/tmp/x.sock" {
		t.Errorf("path: %+v", ep)
	}
}

func dialQuick(ep client.Endpoint, o Options) (*Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	o.Timeout = 3 * time.Second
	return Dial(ctx, ep, o)
}

// A certificate the system doesn't trust is offered by its hash; trusted,
// it's let through; a different one for the host is said to have changed.
func TestTrust(t *testing.T) {
	hs := httptest.NewTLSServer(http.NotFoundHandler())
	defer hs.Close()
	ep, err := ParseAddress(hs.URL)
	if err != nil {
		t.Fatal(err)
	}
	trust, err := LoadTrust(filepath.Join(t.TempDir(), "trust.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = dialQuick(ep, Options{Trust: trust})
	var u *UntrustedError
	if !errors.As(err, &u) || u.Changed || len(u.SHA256) != 64 || u.Host == "" {
		t.Fatalf("not offered: %v (%+v)", err, u)
	}
	if err := trust.Add(u.Host, u.SHA256); err != nil {
		t.Fatal(err)
	}
	again, err := LoadTrust(trust.path) // saved
	if err != nil || again.Trusted(u.Host) != u.SHA256 {
		t.Fatalf("not saved: %v", err)
	}
	_, err = dialQuick(ep, Options{Trust: again})
	if errors.As(err, &u) {
		t.Fatalf("still untrusted: %v", err)
	}
	again.Add(u.Host, strings.Repeat("0", 64))
	_, err = dialQuick(ep, Options{Trust: again})
	if !errors.As(err, &u) || !u.Changed {
		t.Fatalf("change not noticed: %v", err)
	}
	if f := Fingerprint("ab01"); f != "AB:01" {
		t.Errorf("fingerprint %q", f)
	}
}

// https:// to a server without TLS says so.
func TestNoTLS(t *testing.T) {
	hs := httptest.NewServer(http.NotFoundHandler())
	defer hs.Close()
	ep, _ := ParseAddress(strings.Replace(hs.URL, "http://", "https://", 1))
	_, err := dialQuick(ep, Options{})
	if err == nil || !strings.Contains(err.Error(), "answered without TLS; try http://") {
		t.Fatalf("%v", err)
	}
}

// testServer runs atlantis on a socket of its own (skipping the test if
// there's no atlantis), with nothing of the user's: no TCP, no restore,
// its own state and configuration (and, by XDG_CONFIG_HOME, no accounts).
func testServer(t *testing.T) client.Endpoint {
	t.Helper()
	bin, err := exec.LookPath("atlantis")
	if err != nil {
		t.Skip("no atlantis to test against")
	}
	dir, err := os.MkdirTemp("", "pjrex")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	cmd := exec.Command(bin, "serve", "-socket", sock, "-listen", "", "-restore=false", "-shell", "/bin/sh",
		"-state-dir", filepath.Join(dir, "state"), "-config", filepath.Join(dir, "init.lua"))
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir, "XDG_STATE_HOME="+dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 100; i++ { // until it answers
		if c, err := net.Dial("unix", sock); err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return client.Endpoint{Socket: sock}
}

// A real server: the app's hello, its revision, and a create sent twice
// with one key making one session.
func TestDialServer(t *testing.T) {
	ep := testServer(t)
	c, err := dialQuick(ep, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if !c.Has(RevIdempotency) || c.InstanceID() == "" {
		t.Fatalf("revision %d, instance %q", c.Revision(), c.InstanceID())
	}
	ctx := context.Background()
	if _, err := c.Call(ctx, "server.status", nil); err != nil {
		t.Fatal(err)
	}
	r1, key, err := c.Create(ctx, "session.create", Object{"label": "pjtest"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := c.CreateAgain(ctx, "session.create", Object{"label": "pjtest"}, key)
	if err != nil {
		t.Fatal(err)
	}
	if r1["session_id"] == nil || r1["session_id"] != r2["session_id"] {
		t.Fatalf("two sessions: %v / %v", r1, r2)
	}
}

// An ssh:// address: its host as shown, and no TLS for it.
func TestSSHAddress(t *testing.T) {
	ep, err := ParseAddress(" ssh://me@build:2222/run/x.sock ")
	if err != nil || !ep.IsSSH() {
		t.Fatal(ep, err)
	}
	if h := hostOf(ep); h != "build:2222" {
		t.Errorf("hostOf %q", h)
	}
	if h := hostname(ep); h != "build" {
		t.Errorf("hostname %q", h)
	}
}
