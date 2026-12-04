package main

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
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
	"sync"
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
	me, _ := user.Current()
	return tcpServer(t, keyLine, `{"version": 1, "accounts": {"`+me.Username+`": {"principals": []}}}`)
}

// tcpServer is a server on loopback TCP. With an accounts policy, only
// whom it names (and the account's own keys) may connect; without,
// anyone on loopback, as anonymous. extra are more flags.
func tcpServer(t *testing.T, keyLine, policy string, extra ...string) string {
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
	if policy != "" {
		os.WriteFile(accounts, []byte(policy), 0o600)
	}
	args := []string{"serve", "-socket", filepath.Join(d, "s"), "-listen", fmt.Sprintf("127.0.0.1:%d", port),
		"-authorized-keys", keys, "-shell", "/bin/sh", "-state-dir", filepath.Join(d, "state"), "-config", filepath.Join(d, "init.lua")}
	if policy != "" { // given, the file must be there
		args = append(args, "-accounts", accounts)
	}
	args = append(args, extra...)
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
	backend, _ := url.Parse(tcpServer(t, "", ""))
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

// testIdP is an identity provider: discovery, keys, an authorization
// endpoint that signs alice in at once, a token endpoint (PKCE checked,
// refresh tokens renewing).
type testIdP struct {
	*httptest.Server
	key       *ecdsa.PrivateKey
	mu        sync.Mutex
	challenge string
	refreshes int
}

func newTestIdP(t *testing.T) *testIdP {
	p := &testIdP{}
	p.key, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	b64 := base64.RawURLEncoding
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		iss := p.URL
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": iss, "authorization_endpoint": iss + "/authorize",
				"token_endpoint": iss + "/token", "jwks_uri": iss + "/jwks"})
		case "/jwks":
			json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "EC", "crv": "P-256", "kid": "k1", "alg": "ES256",
				"x": b64.EncodeToString(p.key.X.FillBytes(make([]byte, 32))), "y": b64.EncodeToString(p.key.Y.FillBytes(make([]byte, 32)))}}})
		case "/authorize":
			q := r.URL.Query()
			p.mu.Lock()
			p.challenge = q.Get("code_challenge")
			p.mu.Unlock()
			back, _ := url.Parse(q.Get("redirect_uri"))
			back.RawQuery = url.Values{"code": {"the-code"}, "state": {q.Get("state")}}.Encode()
			http.Redirect(w, r, back.String(), http.StatusFound)
		case "/token":
			r.ParseForm()
			p.mu.Lock()
			defer p.mu.Unlock()
			if r.Form.Get("grant_type") == "refresh_token" {
				if r.Form.Get("refresh_token") != "refresh-1" {
					w.WriteHeader(400)
					return
				}
				p.refreshes++
			} else if sum := sha256.Sum256([]byte(r.Form.Get("code_verifier"))); b64.EncodeToString(sum[:]) != p.challenge {
				w.WriteHeader(400)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"id_token": p.token("alice@example.com"), "refresh_token": "refresh-1"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *testIdP) token(email string) string {
	b64 := base64.RawURLEncoding
	head, _ := json.Marshal(map[string]any{"alg": "ES256", "kid": "k1"})
	body, _ := json.Marshal(map[string]any{"iss": p.URL, "aud": "app", "sub": "sub-" + email, "email": email,
		"exp": time.Now().Add(time.Hour).Unix()})
	signed := b64.EncodeToString(head) + "." + b64.EncodeToString(body)
	d := sha256.Sum256([]byte(signed))
	r, s, _ := ecdsa.Sign(rand.Reader, p.key, d[:])
	return signed + "." + b64.EncodeToString(append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...))
}

// followBrowser is a browser that follows the sign-in's redirects.
func followBrowser(opened *int) func(string) error {
	return func(u string) error {
		*opened++
		go func() {
			if resp, err := http.Get(u); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
}

// A server that takes OIDC (and SSH keys, none of which may): signed in in
// the browser, the refresh token kept in the keychain; the next run renews
// with it without the browser; Sign Out drops it.
func TestRexOIDCSignIn(t *testing.T) {
	home(t)
	t.Setenv("SSH_AUTH_SOCK", "") // no keys: on to OIDC
	idp := newTestIdP(t)
	cfg := filepath.Join(t.TempDir(), "oidc.jsonc")
	os.WriteFile(cfg, []byte(`{"version": 1, "issuers": [{"issuer": "`+idp.URL+`", "client_id": "app", "jwks_url": "`+idp.URL+`/jwks"}]}`), 0o600)
	me, _ := user.Current()
	addr := tcpServer(t, "", `{"version": 1, "accounts": {"`+me.Username+`": {"principals": ["oidc:alice@example.com"]}}}`, "-oidc", cfg)
	keys := &memKeychain{}
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	pj.keychain = keys
	opened := 0
	pj.browser = followBrowser(&opened)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachRex(addr, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "attached", func() bool { return len(pj.rex) == 1 && pj.rex[0].principal != nil || len(pj.rex) == 0 })
	if len(pj.rex) == 0 {
		t.Fatal("the session ended")
	}
	s := pj.rex[0]
	if opened != 1 || s.principal["kind"] != "oidc" || s.principal["email"] != "alice@example.com" {
		t.Fatalf("opened %d, principal %v", opened, s.principal)
	}
	ep, _ := rex.ParseAddress(addr)
	if iss, refresh, _ := keys.read(oidcKey(ep)); iss != idp.URL || refresh != "refresh-1" {
		t.Fatalf("keychain %q %q", iss, refresh)
	}
	pj.show(0)
	m := pj.serversMenu(func(id, label string, run func()) zp.MenuBarItem { return zp.MenuBarItem{ID: id, Label: label} })
	var how string
	for _, it := range m.Items {
		if it.ID == "srv.how" {
			how = it.Label
		}
	}
	if !strings.Contains(how, "OIDC, 127.0.0.1") || !strings.Contains(how, "renewed by itself") {
		t.Fatalf("how %q", how)
	}

	// The next run: renewed with the keychain's, no browser.
	pj2 := testJumper(t)
	pj2.theme = &zp.DarkTheme
	pj2.posts = make(chan func(), 256)
	pj2.keychain = keys
	pj2.browser = func(string) error { t.Error("the browser opened"); return nil }
	pj2.spaces = []*workspace{{id: "w", name: "W"}}
	pj2.chooseRexSession(addr, "")
	pump(t, pj2, "the sessions", func() bool { return pj2.rexConnect.stage != "connecting" })
	if d := pj2.rexConnect; d.stage != "pick" || idp.refreshes != 1 {
		t.Fatalf("stage %s: %s (refreshes %d)", d.stage, d.err, idp.refreshes)
	}

	// Signed out: the keychain's forgotten too.
	pj.signOut(s)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, refresh, _ := keys.read(oidcKey(ep)); refresh == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still in the keychain")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// An ssh:// server signs in with ssh: its sign-ins are kept apart by
// its whole address.
func TestSignInKeySSH(t *testing.T) {
	a, _ := rex.ParseAddress("ssh://me@build:2222/run/x.sock")
	b, _ := rex.ParseAddress("ssh://you@build:2222/run/x.sock")
	if signInKey(a) != "ssh://me@build:2222/run/x.sock" || signInKey(a) == signInKey(b) {
		t.Errorf("%q %q", signInKey(a), signInKey(b))
	}
}
