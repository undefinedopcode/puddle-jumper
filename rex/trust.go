package rex

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/undefinedopcode/atlantis/pkg/client"
)

// Trust is the certificates trusted by their hash, as ssh's known hosts
// are: a server whose certificate the system doesn't trust (self-signed,
// a private CA's) is offered to be trusted by its SHA-256, and is from
// then on, while it keeps that certificate. Kept in a JSON file, a host
// to its certificate's hash.
type Trust struct {
	path  string
	mu    sync.Mutex
	hosts map[string]string
}

// LoadTrust reads the trust file at path (none there: none trusted).
func LoadTrust(path string) (*Trust, error) {
	t := &Trust{path: path, hosts: map[string]string{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return t, nil
	}
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(b, &t.hosts); err != nil {
		return t, fmt.Errorf("%s: %w", path, err)
	}
	return t, nil
}

// Trusted is the hash trusted for host, or "".
func (t *Trust) Trusted(host string) string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.hosts[strings.ToLower(host)]
}

// Add trusts sum (hex SHA-256) for host, in place of any before, and
// saves the file.
func (t *Trust) Add(host, sum string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.hosts[strings.ToLower(host)] = strings.ToLower(sum)
	b, err := json.MarshalIndent(t.hosts, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o700); err != nil {
		return err
	}
	tmp := t.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, t.path)
}

// UntrustedError is a server's certificate that neither the system nor
// the Trust trusts: the UI can offer to trust it by its hash.
type UntrustedError struct {
	Endpoint client.Endpoint
	Host     string // the name it was asked for
	SHA256   string // its certificate's hash, hex
	Subject  string // whom it says it's for
	// Changed: a different certificate was trusted for the host. It may
	// have been renewed, or someone may be in between.
	Changed bool
	Reason  error // why the system doesn't trust it
}

func (e *UntrustedError) Error() string {
	if e.Changed {
		return fmt.Sprintf("%s's certificate has changed since it was trusted (SHA-256 %s)", e.Host, Fingerprint(e.SHA256))
	}
	return fmt.Sprintf("%s's certificate isn't trusted (%v); SHA-256 %s", e.Host, e.Reason, Fingerprint(e.SHA256))
}

// Fingerprint writes a hex hash in colon-separated pairs, as browsers do.
func Fingerprint(sum string) string {
	var b strings.Builder
	for i := 0; i+1 < len(sum); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(strings.ToUpper(sum[i : i+2]))
	}
	return b.String()
}

// config is the TLS configuration that trusts what the system does, and
// what t does by hash; a certificate neither trusts goes to untrusted.
func (t *Trust) config(host string, untrusted func(*UntrustedError)) *tls.Config {
	return &tls.Config{
		InsecureSkipVerify: true, // VerifyConnection does it
		VerifyConnection: func(cs tls.ConnectionState) error {
			if cs.ServerName != "" {
				host = cs.ServerName // as asked for (not an address: no SNI)
			}
			err := verifySystem(cs.PeerCertificates, host)
			if err == nil {
				return nil
			}
			leaf := cs.PeerCertificates[0]
			h := sha256.Sum256(leaf.Raw)
			sum := hex.EncodeToString(h[:])
			was := t.Trusted(host)
			if was == sum {
				return nil
			}
			e := &UntrustedError{Host: host, SHA256: sum, Subject: subjectOf(leaf), Changed: was != "", Reason: err}
			untrusted(e)
			return e
		},
	}
}

func subjectOf(c *x509.Certificate) string {
	if len(c.DNSNames) > 0 {
		return strings.Join(c.DNSNames, ", ")
	}
	return c.Subject.CommonName
}
