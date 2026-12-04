package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/atlantis/pkg/client"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Signing in to a Rex server, as PuddleJumper does: a server that refuses
// a connection says how it takes sign-ins.
//
//   - Through an identity-aware proxy (Cloudflare Access and the like):
//     the server's sign-in command (Settings › Servers) or
//     $PUDDLEJUMPER_AUTH_COMMAND, run with ATLANTIS_SERVER set, prints
//     the headers every connection carries.
//   - With an SSH key: ssh-agent's keys, certificates first. When none
//     may and the server takes certificates, the server's certificate
//     login command (or $PUDDLEJUMPER_CERT_LOGIN_COMMAND) gets a new one
//     and they're tried again, once; without one, the error says what the
//     certificates on disk show.
//   - With OIDC: in the browser, with the identity provider the server
//     names (PKCE, a loopback redirect); the ID token goes on connections,
//     and the refresh token renews it without the browser, kept in the
//     keychain for the next run (rexkeychain.go). A server that takes
//     both is tried with SSH first (no browser), then OIDC.
//
// A sign-in is kept for the app's run, per server, and used by every
// connection to it (a session's, the session picker's). The Servers menu
// says who the current session is connected as, and Sign Out forgets the
// sign-in and leaves the server's sessions waiting, with a Sign In button.

const (
	authCommandEnv      = "PUDDLEJUMPER_AUTH_COMMAND"
	certLoginCommandEnv = "PUDDLEJUMPER_CERT_LOGIN_COMMAND"
)

// rexSignIn is a sign-in to one server.
type rexSignIn struct {
	header  http.Header // a sign-in command's (an auth proxy's)
	token   string      // an SSH key's
	with    string      // what signed in: a key, a certificate
	expires time.Time   // when the token runs out (zero: unknown)
	cert    bool        // with a certificate (a new one's needed after)

	// OIDC's.
	idToken    string
	refresh    string // renews it without the browser
	issuer     string
	who        string    // whom the ID token names
	idExpires  time.Time // when the ID token runs out
	keychained bool      // the refresh token was looked for in the keychain
}

// rexSignIns are the app's sign-ins, by server; connections use them
// from their own goroutines.
type rexSignIns struct {
	mu sync.Mutex
	m  map[string]*rexSignIn
}

// signInKey is a server as its sign-ins are kept: its http(s) address
// without an account.
func signInKey(ep client.Endpoint) string {
	if ep.IsSSH() {
		return ep.SSH.String() // ssh signs in itself
	}
	if ep.Socket != "" {
		return "unix:" + ep.Socket
	}
	u := strings.TrimSuffix(ep.URL, "/api/control")
	if scheme, rest, ok := strings.Cut(u, "://"); ok {
		if _, host, ok := strings.Cut(rest, "@"); ok {
			rest = host
		}
		u = strings.Replace(strings.Replace(scheme, "wss", "https", 1), "ws", "http", 1) + "://" + rest
	}
	return u
}

func (r *rexSignIns) get(ep client.Endpoint) *rexSignIn {
	r.mu.Lock()
	defer r.mu.Unlock()
	in := r.m[signInKey(ep)]
	if in != nil && in.token != "" && !in.expires.IsZero() && time.Now().After(in.expires) {
		in.token = "" // run out: signed in again when refused
	}
	if in != nil && in.idToken != "" && time.Now().After(in.idExpires.Add(-30*time.Second)) {
		in.idToken = "" // renewed (with the refresh token) when refused
	}
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

func (r *rexSignIns) update(ep client.Endpoint, f func(in *rexSignIn)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil {
		r.m = map[string]*rexSignIn{}
	}
	k := signInKey(ep)
	in := r.m[k]
	if in == nil {
		in = &rexSignIn{}
		r.m[k] = in
	}
	f(in)
}

func (r *rexSignIns) forget(ep client.Endpoint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.m, signInKey(ep))
}

// signedIn reports whether the app has a sign-in to the server.
func (r *rexSignIns) signedIn(ep client.Endpoint) bool {
	in := r.get(ep)
	return in != nil && (in.token != "" || len(in.header) > 0 || in.idToken != "" || in.refresh != "")
}

// header is what a connection to the server carries.
func (in *rexSignIn) headers() http.Header {
	if in == nil {
		return nil
	}
	h := in.header.Clone()
	for _, t := range []string{in.idToken, in.token} {
		if t != "" && (h == nil || h.Get("Authorization") == "") {
			if h == nil {
				h = http.Header{}
			}
			h.Set("Authorization", "Bearer "+t)
		}
	}
	return h
}

// rexAuth is how a server's signed in to: its saved commands (or the
// environment's), read on the app's goroutine for a dial to use.
type rexAuth struct {
	ins       *rexSignIns
	trust     *rex.Trust
	command   string // the sign-in command (an auth proxy's)
	certLogin string // the certificate login command
	keys      keychain
	browser   func(url string) error
	// An ssh:// server's login (sshlogin.go): ssh's messages, and its
	// SSH_ASKPASS.
	sshStderr io.Writer
	sshEnv    []string
}

// rexAuthFor is how addr is signed in to.
func (pj *jumper) rexAuthFor(addr string) rexAuth {
	if pj.keychain == nil {
		pj.keychain = secretService{}
	}
	if pj.browser == nil {
		pj.browser = openBrowser
	}
	a := rexAuth{ins: &pj.rexSignIns, trust: pj.trust(), keys: pj.keychain, browser: pj.browser,
		command: os.Getenv(authCommandEnv), certLogin: os.Getenv(certLoginCommandEnv)}
	if ep, err := rex.ParseAddress(addr); err == nil && ep.IsSSH() {
		a.sshStderr, a.sshEnv = pj.sshLoginFor(addr)
	}
	for _, sv := range pj.settings.Servers {
		if sv.Kind == "rex" && sameRexAddress(sv.Address, addr) {
			if c := strings.TrimSpace(sv.SignIn); c != "" {
				a.command = c
			}
			if c := strings.TrimSpace(sv.CertLogin); c != "" {
				a.certLogin = c
			}
		}
	}
	return a
}

// options are Dial's for ep: the sign-in's headers, the trust, ssh's.
func (a rexAuth) options(ep client.Endpoint) rex.Options {
	return rex.Options{Trust: a.trust, Header: a.ins.get(ep).headers(), SSHStderr: a.sshStderr, SSHEnv: a.sshEnv}
}

// sameRexAddress reports whether two addresses name one server.
func sameRexAddress(a, b string) bool {
	ea, err1 := rex.ParseAddress(a)
	eb, err2 := rex.ParseAddress(b)
	return err1 == nil && err2 == nil && signInKey(ea) == signInKey(eb) && ea.Account == eb.Account
}

// dial connects to a server, signing in as it asks to (off the app's
// goroutine: a sign-in may wait on a browser, or a passphrase).
func (a rexAuth) dial(ctx context.Context, ep client.Endpoint) (*rex.Conn, error) {
	c, err := rex.Dial(ctx, ep, a.options(ep))
	var r *client.Refused
	if err == nil || !errors.As(err, &r) || ep.Socket != "" || ep.IsSSH() {
		return c, err
	}
	signedIn, why := false, err
	switch {
	// Something in front of the server answered (no reason of the
	// server's own): an auth proxy, or the server takes an ID token a
	// command prints.
	case (r.Message == "" && r.Code == "" && len(r.Methods) == 0) || (r.Offers("oidc") && a.command != ""):
		if a.command == "" {
			what := r.Proxy
			if what == "" {
				what = fmt.Sprintf("HTTP %d: something in front of the server answered", r.Status)
			}
			return nil, &signInError{fmt.Errorf("%s: %s; set the server's sign-in command (Settings › Servers) to one that signs in through it", ep, what)}
		}
		base := strings.TrimSuffix(signInKey(ep), "/")
		h, err := client.RunAuthCommand(ctx, a.command, base)
		if err != nil {
			return nil, &signInError{fmt.Errorf("%s: %w", ep, err)}
		}
		a.ins.update(ep, func(in *rexSignIn) { in.header = h })
		signedIn = true
	case r.Offers("ssh"):
		in, err := client.SignInSSHWith(ctx, ep, client.SSHOptions{HTTPClient: rex.HTTPClient(ep, a.trust),
			CertLoginCommand: a.certLogin, CertLoginSetting: "the server's certificate login command (Settings › Servers)"})
		if err != nil && r.Offers("oidc") {
			if oerr := a.signInOIDC(ctx, ep); oerr != nil {
				return nil, &signInError{fmt.Errorf("%s: %s; signing in with an SSH key: %v; with OIDC: %w", ep, refusalText(r), err, oerr)}
			}
			signedIn = true
			break
		}
		if err != nil {
			return nil, &signInError{fmt.Errorf("%s: %s; signing in: %w", ep, refusalText(r), err)}
		}
		a.ins.update(ep, func(s *rexSignIn) {
			s.token, s.expires, s.cert = in.Token, in.Expires, in.Certificate != nil
			s.with = "SSH key " + in.Fingerprint
			if in.Comment != "" {
				s.with += " (" + in.Comment + ")"
			}
			if c := in.Certificate; c != nil {
				s.with = fmt.Sprintf("SSH certificate “%s” (%s)", c.KeyID, strings.Join(c.Principals, ", "))
			}
		})
		signedIn = true
	case r.Offers("oidc"):
		if err := a.signInOIDC(ctx, ep); err != nil {
			return nil, &signInError{fmt.Errorf("%s: %s; signing in: %w", ep, refusalText(r), err)}
		}
		signedIn = true
	}
	if !signedIn {
		return nil, &signInError{why}
	}
	c, err = rex.Dial(ctx, ep, a.options(ep))
	if errors.As(err, &r) {
		return nil, &signInError{err}
	}
	return c, err
}

// oidcKey is a server's item in the keychain, as PuddleJumper names it.
func oidcKey(ep client.Endpoint) string {
	k := signInKey(ep)
	if _, rest, ok := strings.Cut(k, "://"); ok {
		k = rest
	}
	return "oidc " + strings.TrimSuffix(k, "/")
}

// signInOIDC signs in with the server's identity provider: renewed with
// the refresh token from this run (or the keychain's) if it can be, else
// in the browser.
func (a rexAuth) signInOIDC(ctx context.Context, ep client.Endpoint) error {
	old := a.ins.get(ep)
	o := client.OIDCOptions{HTTPClient: rex.HTTPClient(ep, a.trust), Open: a.browser}
	if old != nil && old.refresh != "" {
		o.Issuer, o.RefreshToken = old.issuer, old.refresh
	} else if a.keys != nil && (old == nil || !old.keychained) {
		o.Issuer, o.RefreshToken, _ = a.keys.read(oidcKey(ep))
		a.ins.update(ep, func(in *rexSignIn) { in.keychained = true })
	}
	in, err := client.SignInOIDC(ctx, ep, o)
	if err != nil {
		return err
	}
	a.ins.update(ep, func(s *rexSignIn) {
		s.idToken, s.refresh, s.issuer, s.who, s.idExpires = in.IDToken, in.RefreshToken, in.Issuer, in.Who, in.Expires
	})
	// Kept for the next run: a new refresh token (some providers send one
	// with every renewal), or the first.
	if a.keys != nil && in.RefreshToken != "" && in.RefreshToken != o.RefreshToken {
		if err := a.keys.write(oidcKey(ep), in.Issuer, in.RefreshToken); err != nil {
			log.Printf("puddle-jumper: the sign-in to %s is kept for this run only: %v", ep, err)
		}
	}
	return nil
}

func refusalText(r *client.Refused) string {
	if r.Message != "" {
		return r.Message
	}
	return fmt.Sprintf("refused (%d)", r.Status)
}

// signInError is a server refusing a connection, signing in or not:
// trying again won't help until something changes (Sign In tries).
type signInError struct{ err error }

func (e *signInError) Error() string { return e.err.Error() }
func (e *signInError) Unwrap() error { return e.err }

// refusedErr reports whether err is a refusal (not the server away).
func refusedErr(err error) bool {
	var s *signInError
	var r *client.Refused
	return errors.As(err, &s) || errors.As(err, &r)
}

// ------------------------------------------------------------ who am I --

// fetchPrincipal asks who the session's connection is signed in as.
func (s *rexSession) fetchPrincipal() {
	c := s.conn
	if c == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r, err := c.Call(ctx, "server.whoami", nil)
		s.pj.post(func() {
			if s.conn != c {
				return
			}
			s.principal = nil
			if err == nil { // a server without it: nothing shown
				s.principal, _ = r["principal"].(map[string]any)
			}
		})
	}()
}

// rexIdentity is a principal as the Servers menu shows it.
type rexIdentity struct {
	who, how, until string
}

// describe says who p is, how they signed in, and until when.
func describePrincipal(ep client.Endpoint, p map[string]any, in *rexSignIn) rexIdentity {
	str := func(k string) string { v, _ := p[k].(string); return v }
	list := func(k string) []string {
		var out []string
		l, _ := p[k].([]any)
		for _, v := range l {
			out = append(out, fmt.Sprint(v))
		}
		return out
	}
	kind := str("kind")
	id := rexIdentity{who: str("display")}
	switch kind {
	case "peer", "unix":
		id.how = "this computer's user"
	case "tailscale":
		id.how = "Tailscale"
		if t := list("tags"); len(t) > 0 {
			id.how += ", tagged " + strings.Join(t, ", ")
		}
	case "ssh":
		id.how = "SSH key " + str("fingerprint")
	case "ssh-cert":
		id.how = "SSH certificate for " + strings.Join(list("cert_principals"), ", ")
		if ca := str("ca"); ca != "" {
			if len(ca) > 19 {
				ca = ca[:19] + "…"
			}
			id.how += ", from CA " + ca
		}
	case "oidc":
		iss := str("issuer")
		if _, h, ok := strings.Cut(iss, "://"); ok {
			iss, _, _ = strings.Cut(h, "/")
		}
		id.how = "auth proxy, " + iss
		if in != nil && in.idToken != "" {
			id.how = "OIDC, " + iss
			when := in.idExpires.Local().Format("15:04, Jan 2")
			if in.refresh != "" {
				id.until = "until " + when + ", renewed by itself"
			} else {
				id.until = "until " + when + ", then signs in again in the browser"
			}
		}
	case "anonymous":
		id.who, id.how = "anonymous", "not signed in"
	default:
		id.how = kind
	}
	if id.who == "anonymous" {
		id.how = "not signed in"
	}
	if id.who == "" {
		id.who = str("subject")
	}
	if id.who == "" {
		id.who = kind
	}
	if in != nil && in.token != "" && !in.expires.IsZero() && time.Until(in.expires) > 0 {
		if in.cert {
			id.until = "until " + in.expires.Local().Format("15:04, Jan 2") + ", then a new certificate is needed"
		} else {
			id.until = "until " + in.expires.Local().Format("15:04, Jan 2") + ", then signs in again with the key"
		}
	}
	return id
}

// signOut forgets the app's sign-in to s's server and leaves its sessions
// there waiting, with a Sign In button.
func (pj *jumper) signOut(s *rexSession) {
	ep, err := rex.ParseAddress(s.addr)
	if err != nil {
		return
	}
	pj.rexSignIns.forget(ep)
	pj.forgetKeychain(ep)
	for _, o := range pj.rex {
		if o.ended || !sameRexAddress(o.addr, s.addr) {
			continue
		}
		o.signedOut, o.principal = true, nil
		o.goOffline(errors.New("signed out"))
	}
}

// signInItems are the Servers menu's: who the session's connected as,
// and signing out.
func (pj *jumper) signInItems(s *rexSession, item func(id, label string, run func()) zp.MenuBarItem) []zp.MenuBarItem {
	ep, err := rex.ParseAddress(s.addr)
	if err != nil {
		return nil
	}
	var out []zp.MenuBarItem
	host := s.where()
	if s.attached && len(s.principal) > 0 {
		id := describePrincipal(ep, s.principal, pj.rexSignIns.get(ep))
		who := item("srv.who", "Signed in to "+amp(host)+" as "+amp(id.who), nil)
		who.Disabled = true
		how := id.how
		if id.until != "" {
			how += " · " + id.until
		}
		hw := item("srv.how", amp(how), nil)
		hw.Disabled = true
		out = append(out, zp.MenuBarItem{Separator: true}, who, hw)
	}
	if pj.rexSignIns.signedIn(ep) {
		out = append(out, item("srv.signout", "Sign &Out of "+amp(host), func() { pj.signOut(s) }))
	}
	return out
}

// amp escapes a menu label's ampersands (a single one marks a mnemonic).
func amp(s string) string { return strings.ReplaceAll(s, "&", "&&") }

// forgetKeychain drops a server's refresh token from the keychain.
func (pj *jumper) forgetKeychain(ep client.Endpoint) {
	if pj.keychain == nil {
		pj.keychain = secretService{}
	}
	k, key := pj.keychain, oidcKey(ep)
	go k.remove(key)
}
