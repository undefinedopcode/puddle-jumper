package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// testAgent serves an in-memory ssh-agent with a new key, as
// SSH_AUTH_SOCK; it gives the key's authorized_keys line.
func testAgent(t *testing.T, comment string) string {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	ring := agent.NewKeyring()
	if err := ring.Add(agent.AddedKey{PrivateKey: priv, Comment: comment}); err != nil {
		t.Fatal(err)
	}
	dir, _ := os.MkdirTemp("", "pjagent")
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "a"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { agent.ServeAgent(ring, c); c.Close() }()
		}
	}()
	t.Setenv("SSH_AUTH_SOCK", l.Addr().String())
	sp, _ := ssh.NewPublicKey(pub)
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp))) + " " + comment
}

// A server on TCP that takes the given SSH key; it gives its address.
func sshServer(t *testing.T, keyLine string) string {
	return tcpServer(t, keyLine, true)
}

// tcpServer is a server on loopback TCP; with policy, only the account's
// own keys may connect (else anyone on loopback, anonymous).
func tcpServer(t *testing.T, keyLine string, policy bool) string {
	t.Helper()
	bin := testAtlantis(t)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	d := t.TempDir()
	keys := filepath.Join(d, "authorized_keys")
	os.WriteFile(keys, []byte(keyLine+"\n"), 0o600)
	// Loopback callers are let in as anonymous unless the accounts file
	// leaves them out: this one has only the account's own keys.
	accounts := filepath.Join(d, "accounts.jsonc")
	if policy {
		me, _ := user.Current()
		os.WriteFile(accounts, []byte(`{"version": 1, "accounts": {"`+me.Username+`": {"principals": []}}}`), 0o600)
	}
	args := []string{"serve", "-socket", filepath.Join(d, "s"), "-listen", fmt.Sprintf("127.0.0.1:%d", port),
		"-authorized-keys", keys, "-shell", "/bin/sh", "-state-dir", filepath.Join(d, "state"), "-config", filepath.Join(d, "init.lua")}
	if policy { // given, the file must be there
		args = append(args, "-accounts", accounts)
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+d, "XDG_STATE_HOME="+d)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", addr); err == nil {
			c.Close()
			return "http://" + addr
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the server didn't start")
	return ""
}

// A server that wants an SSH key: signed in with ssh-agent's, the Servers
// menu says as whom; Sign Out leaves the session waiting for Sign In,
// which signs in again. A key it doesn't take: refused, saying why.
func TestRexSignIn(t *testing.T) {
	home(t)
	line := testAgent(t, "pj-test")
	addr := sshServer(t, line)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}

	// The picker signs in first; the session uses the sign-in.
	pj.chooseRexSession(addr, "")
	pump(t, pj, "the sessions", func() bool { return pj.rexConnect.stage != "connecting" })
	if pj.rexConnect.stage != "pick" {
		t.Fatalf("stage %s: %s", pj.rexConnect.stage, pj.rexConnect.err)
	}
	pj.rexConnect = nil
	if err := pj.attachRex(addr, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "attached", func() bool { return len(pj.rex) == 1 && pj.rex[0].attached && pj.rex[0].principal != nil })
	s := pj.rex[0]
	if s.principal["kind"] != "ssh" {
		t.Fatalf("principal %v", s.principal)
	}
	pj.show(0)
	items := func() map[string]zp.MenuBarItem {
		m := pj.serversMenu(func(id, label string, run func()) zp.MenuBarItem { return zp.MenuBarItem{ID: id, Label: label} })
		out := map[string]zp.MenuBarItem{}
		for _, it := range m.Items {
			out[it.ID] = it
		}
		return out
	}
	got := items()
	if !strings.Contains(got["srv.who"].Label, "Signed in to") || !strings.Contains(got["srv.how"].Label, "SSH key SHA256:") ||
		!strings.Contains(got["srv.how"].Label, "then signs in again with the key") || got["srv.signout"].ID == "" {
		t.Fatalf("menu %+v", got)
	}

	// Signed out: waiting, not retrying; Sign In connects again.
	pj.signOut(s)
	if !s.offline || !s.signedOut || !s.retryAt.IsZero() || len(w.tabs) != 1 {
		t.Fatalf("offline %v signed out %v retry %v", s.offline, s.signedOut, s.retryAt)
	}
	if _, ok := items()["srv.signout"]; ok {
		t.Fatal("still offers Sign Out")
	}
	pj.view()
	pj.dispatch(zp.Click{ID: w.tabs[0].id + ".rexoff.retry"})
	pump(t, pj, "signed in again", func() bool { return s.attached && !s.signedOut })

	// Another key: refused, the session not made.
	testAgent(t, "stranger")
	pj.rexSignIns.forget(s.conn.Endpoint)
	pj2 := testJumper(t)
	pj2.theme = &zp.DarkTheme
	pj2.posts = make(chan func(), 256)
	pj2.spaces = []*workspace{{id: "w", name: "W"}}
	pj2.chooseRexSession(addr, "")
	pump(t, pj2, "refused", func() bool { return pj2.rexConnect.stage != "connecting" })
	if d := pj2.rexConnect; d.stage != "failed" || !strings.Contains(d.err, "signing in") {
		t.Fatalf("stage %s: %s", d.stage, d.err)
	}
}

// Behind an auth proxy: refused by the proxy (sent to its sign-in page),
// the server's sign-in command prints the header it lets through.
func TestRexProxySignIn(t *testing.T) {
	home(t)
	backend, _ := url.Parse(tcpServer(t, "", false))
	rp := httputil.NewSingleHostReverseProxy(backend)
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/login":
			w.Write([]byte("<html>Sign in</html>"))
			return
		case r.Header.Get("X-Gate") != "open":
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		rp.ServeHTTP(w, r)
	}))
	defer gate.Close()
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	pj.spaces = []*workspace{{id: "w", name: "W"}}

	// No command: it says what to set.
	t.Setenv(authCommandEnv, "")
	pj.chooseRexSession(gate.URL, "")
	pump(t, pj, "refused", func() bool { return pj.rexConnect.stage != "connecting" })
	if d := pj.rexConnect; d.stage != "failed" || !strings.Contains(d.err, "sign-in command") {
		t.Fatalf("stage %s: %s", d.stage, d.err)
	}

	// The saved server's command: let through.
	ran := filepath.Join(t.TempDir(), "ran")
	pj.settings.Servers = []SavedServer{{ID: "g", Kind: "rex", Address: gate.URL,
		SignIn: `echo "$ATLANTIS_SERVER" > ` + ran + `; echo "X-Gate: open"`}}
	pj.chooseRexSession(gate.URL, "")
	pump(t, pj, "the sessions", func() bool { return pj.rexConnect.stage != "connecting" })
	if d := pj.rexConnect; d.stage != "pick" {
		t.Fatalf("stage %s: %s", d.stage, d.err)
	}
	if b, _ := os.ReadFile(ran); strings.TrimSpace(string(b)) != gate.URL {
		t.Fatalf("ATLANTIS_SERVER %q, want %q", b, gate.URL)
	}
	ep, _ := rex.ParseAddress(gate.URL)
	if !pj.rexSignIns.signedIn(ep) {
		t.Fatal("the headers weren't kept")
	}
}
