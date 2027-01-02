// Package rex is a Rex client, as PuddleJumper's RexClient: connecting to a
// Rex or atlantis server (addresses, TLS trust, the app's hello, clear
// errors), its requests and events, and the terminal data streams. It has
// no idea of tabs or panes (the app maps those).
//
// The control protocol itself is atlantis's pkg/client.
package rex

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/undefinedopcode/atlantis/pkg/client"
)

// Revisions of the API that features need: below them the server refuses
// the method.
const (
	RevUndoClose      = 20 // client.undo_close
	RevZoom           = 21 // session.zoom_block
	RevTransferWindow = 22 // session.transfer_window
	RevFS             = 23 // the fs block's upload_begin and download_begin
	RevIdempotency    = 26 // idempotency_key on creates
	RevAvailability   = 42 // blocks say when they are unavailable
)

// Object is a JSON object, as requests take and replies give.
type Object = map[string]any

// LocalSockets are where this computer's servers listen: atlantis's, then
// Rex's own.
func LocalSockets() []string {
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		run = filepath.Join(os.TempDir(), fmt.Sprintf("runtime-%d", os.Getuid()))
	}
	return []string{filepath.Join(run, "atlantis", "control.sock"), filepath.Join(run, "rex", "server.sock")}
}

// LocalSocket is the local server's socket: the first of LocalSockets
// that's there (atlantis's if neither is).
func LocalSocket() string {
	socks := LocalSockets()
	for _, s := range socks {
		if st, err := os.Stat(s); err == nil && st.Mode()&os.ModeSocket != 0 {
			return s
		}
	}
	return socks[0]
}

// ParseAddress reads a server's address: http(s)://[ACCOUNT@]host[:port]
// (ws and wss too), host:port, ssh://[USER@]host[:port][/socket] (over
// the system's ssh), unix:///path or a bare socket path, or "unix:" (or
// "") for this computer's server.
func ParseAddress(s string) (client.Endpoint, error) {
	s = strings.TrimSpace(s)
	if s == "unix:" || s == "unix://" {
		s = ""
	}
	return client.ParseEndpoint(s, LocalSocket())
}

// Options for Dial.
type Options struct {
	Name           string        // the client's name (default "PuddleJumper")
	Header         http.Header   // a sign-in's headers (Authorization…)
	ReconnectToken string        // an earlier connection's, to be given back the same client
	Trust          *Trust        // certificates trusted by their hash (nil: the system's only)
	Timeout        time.Duration // the connection and each request (0: 10s)
	// An ssh:// server's login: where ssh's messages go (the host's text,
	// a Duo push), and what's added to its environment (SSH_ASKPASS).
	SSHStderr io.Writer
	SSHEnv    []string
}

// Conn is a connection to a server.
type Conn struct {
	*client.Conn
	Endpoint client.Endpoint
}

// Dial connects to a server and says hello, as an app at the newest
// revision this package knows. Signing in is the caller's: a refusal
// comes back as a *client.Refused. A certificate the system doesn't trust
// (and o.Trust doesn't either) comes back as an *UntrustedError.
func Dial(ctx context.Context, ep client.Endpoint, o Options) (*Conn, error) {
	if o.Name == "" {
		o.Name = "PuddleJumper"
	}
	var untrusted *UntrustedError
	co := client.Options{Name: o.Name, Kind: "app", Revision: client.MaxRevision, Timeout: o.Timeout,
		Events: 4096, Header: o.Header, ReconnectToken: o.ReconnectToken, Manual: true,
		SSHStderr: o.SSHStderr, SSHEnv: o.SSHEnv}
	if ep.Socket == "" && !ep.IsSSH() {
		co.HTTPClient = &http.Client{Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: o.Trust.config(hostname(ep), func(e *UntrustedError) { untrusted = e }),
		}}
	}
	c, err := client.Dial(ctx, ep, co)
	if err != nil {
		if untrusted != nil {
			untrusted.Endpoint = ep
			return nil, untrusted
		}
		return nil, explain(ep, err)
	}
	return &Conn{Conn: c, Endpoint: ep}, nil
}

// HTTPClient is for a server's http(s) sign-in: trusting what Dial would.
func HTTPClient(ep client.Endpoint, t *Trust) *http.Client {
	return &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		Proxy:           http.ProxyFromEnvironment,
		TLSClientConfig: t.config(hostname(ep), func(*UntrustedError) {}),
	}}
}

// explain says what a failed connection means, where the error alone
// wouldn't: a server answering without TLS, nobody there.
func explain(ep client.Endpoint, err error) error {
	var rh tls.RecordHeaderError
	if (errors.As(err, &rh) || strings.Contains(err.Error(), "HTTP response to HTTPS client")) && strings.HasPrefix(ep.URL, "wss://") {
		plain := "http://" + strings.TrimPrefix(ep.String(), "wss://")
		return fmt.Errorf("%s answered without TLS; try %s", hostOf(ep), strings.TrimSuffix(plain, "/api/control"))
	}
	return err
}

// Has reports whether the connection's revision has a feature's (Rev…).
func (c *Conn) Has(rev int) bool { return c.Revision() >= rev }

// Call sends a request and waits for its answer.
func (c *Conn) Call(ctx context.Context, method string, payload Object) (Object, error) {
	return c.Conn.Call(ctx, method, payload)
}

// blockMethod is the request that calls a block's own method by its short
// name (write, resize). A full name (com.superlogical.terminal.write) is
// only for that creator's blocks: Rex refuses it on others drawn as
// terminals, such as its file browser and plugins' blocks.
func blockMethod(session, block, method string, args Object) Object {
	if args == nil {
		args = Object{}
	}
	return Object{"session_id": session, "block_id": block, "method": method, "args": args}
}

// CallBlock calls a method of a block, whatever its creator, and waits
// for its answer.
func (c *Conn) CallBlock(ctx context.Context, session, block, method string, args Object) (Object, error) {
	return c.Conn.Call(ctx, "block.method", blockMethod(session, block, method, args))
}

// Create sends a request that makes something (a session, window, split
// or block) with a new idempotency key, which it gives back: sent again
// with the same key (CreateAgain) after the connection drops, the server
// makes nothing twice.
func (c *Conn) Create(ctx context.Context, method string, payload Object) (Object, string, error) {
	key := NewKey()
	r, err := c.CreateAgain(ctx, method, payload, key)
	return r, key, err
}

// CreateAgain is Create with a key from before.
func (c *Conn) CreateAgain(ctx context.Context, method string, payload Object, key string) (Object, error) {
	if c.Has(RevIdempotency) {
		p := make(Object, len(payload)+1)
		for k, v := range payload {
			p[k] = v
		}
		p["idempotency_key"] = key
		payload = p
	}
	return c.Conn.Call(ctx, method, payload)
}

// InstanceID is the running server's: a new one each time it starts (so
// a create is sent again only to the server that may have made it).
func (c *Conn) InstanceID() string {
	id, _ := c.Server()["instance_id"].(string)
	return id
}

// Error is the server's refusal of a call: its code and message.
type Error = client.Error

// NewKey is a fresh idempotency key.
func NewKey() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// hostOf is an endpoint's host:port, or its socket.
func hostOf(ep client.Endpoint) string {
	if ep.IsSSH() {
		if ep.SSH.Port != "" {
			return net.JoinHostPort(ep.SSH.Host, ep.SSH.Port)
		}
		return ep.SSH.Host
	}
	if ep.Socket != "" {
		return ep.Socket
	}
	s := strings.TrimPrefix(strings.TrimPrefix(ep.URL, "wss://"), "ws://")
	h, _, _ := strings.Cut(s, "/")
	return h
}

// hostname is a URL endpoint's host, without the port.
func hostname(ep client.Endpoint) string {
	h := hostOf(ep)
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

// verifySystem checks a chain as the system would, for host.
func verifySystem(certs []*x509.Certificate, host string) error {
	if len(certs) == 0 {
		return errors.New("no certificate")
	}
	opts := x509.VerifyOptions{DNSName: host, Intermediates: x509.NewCertPool()}
	for _, c := range certs[1:] {
		opts.Intermediates.AddCert(c)
	}
	_, err := certs[0].Verify(opts)
	return err
}
