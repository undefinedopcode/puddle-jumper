package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/ghostty"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// A Rex server going away, as PuddleJumper's: the session's tabs keep
// their last screens under a note, and it's tried again after 1, 2, 4, 8
// and 15 seconds, then every 30, ten times in all (Reconnect tries at
// once; Close Tabs leaves the session on the server). Back, it's attached
// again: the same session (atlantis and Rex keep sessions over a
// restart), the panes picking up where the server is. A session the
// server no longer has closes.
//
// And over a restart of the app: the sessions attached in each workspace
// are saved (as PuddleJumper saves them) and attached to again, quietly;
// a server that isn't there yet has their windows wait as tabs under
// their saved names.

// rexRetries are the waits before each try.
var rexRetries = []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second,
	30 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}

// createAgainFor is how long a create lost with its connection is sent
// again (with its key) to the server that may have made it.
const createAgainFor = 5 * time.Minute

// pendingCreate is a create whose answer the connection lost.
type pendingCreate struct {
	method   string
	payload  rex.Object
	key      string
	at       time.Time
	instance string
}

// attachedTo takes a connection the session is attached on: the first, or
// one after the server came back.
func (s *rexSession) attachedTo(c *rex.Conn, id string, view map[string]any) {
	back := s.offline
	s.conn, s.id, s.attached, s.connecting, s.offline = c, id, true, false, false
	s.signedOut, s.needsSignIn = false, false
	s.retryGen++
	s.lastErr = nil
	s.fetchPrincipal()
	if back {
		// A restarted server counts its views from the start again; focus
		// asked for on the old connection has no answer coming.
		s.revision, s.focusing = -1, 0
		log.Printf("puddle-jumper: Rex %s: reconnected to %s", s.label, s.where())
	}
	for b, st := range s.streams {
		// A stream the server ended as it went (a server may close them
		// all as it shuts down): the pane's made again, from a new one.
		if back && st.Err() != nil {
			s.dropPane(b, s.panes[b])
			continue
		}
		st.SetConn(c)
	}
	s.clientID = c.ClientID()
	s.applyView(view)
	s.requestBlocks()
	s.sendScripts(nil) // then the keymap
	// Creates the old connection lost the answers to, to the same server.
	keep := s.creates
	s.creates = nil
	for _, pc := range keep {
		if time.Since(pc.at) < createAgainFor && pc.instance == c.InstanceID() {
			s.createAgain(pc)
		}
	}
}

// goOffline holds the session: the server's gone away.
func (s *rexSession) goOffline(err error) {
	if s.ended {
		return
	}
	if !s.offline {
		log.Printf("puddle-jumper: Rex %s: lost %s: %v", s.label, s.where(), err)
	}
	if s.conn != nil {
		s.conn.Close()
	}
	s.conn, s.attached, s.offline, s.connecting, s.lastErr = nil, false, true, false, err
	for _, st := range s.streams {
		st.SetConn(nil)
	}
	if s.signedOut || s.needsSignIn {
		// Trying again won't help: Sign In does.
		s.retryGen++
		s.retryAt = time.Time{}
		return
	}
	s.scheduleRetry()
}

// scheduleRetry tries again after the next wait, or gives up after the
// last (Reconnect tries again).
func (s *rexSession) scheduleRetry() {
	s.retryGen++
	if s.attempt >= len(rexRetries) {
		s.retryAt = time.Time{}
		return
	}
	wait := rexRetries[s.attempt]
	s.retryAt = time.Now().Add(wait)
	gen := s.retryGen
	time.AfterFunc(wait, func() {
		s.pj.post(func() {
			if gen == s.retryGen && s.offline && !s.ended {
				s.attempt++
				s.reconnect()
			}
		})
	})
	s.tick(gen)
}

// tick redraws the countdown each second while it runs.
func (s *rexSession) tick(gen int) {
	time.AfterFunc(time.Second, func() {
		s.pj.post(func() {
			if gen == s.retryGen && s.offline && !s.ended {
				s.tick(gen)
			}
		})
	})
}

// reconnect tries the server now.
func (s *rexSession) reconnect() {
	if s.ended || s.connecting {
		return
	}
	ep, err := rex.ParseAddress(s.addr)
	if err != nil {
		s.end(err.Error())
		return
	}
	s.retryGen++
	s.connecting = true
	s.auth = s.pj.rexAuthFor(s.addr)
	go s.connect(ep)
}

// createAgain sends a create again with its key: the server makes it if
// it didn't the first time.
func (s *rexSession) createAgain(pc pendingCreate) {
	c := s.conn
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := c.CreateAgain(ctx, pc.method, pc.payload, pc.key); err != nil {
			s.pj.post(func() { s.pj.reportErr(fmt.Errorf("Rex %s: %w", pc.method, err)) })
		}
	}()
}

// offlineNote is what's over a waiting session's tabs.
func (s *rexSession) offlineNote(t *tab) *zp.El {
	th := s.pj.theme
	text := "Connecting to " + s.where() + "…"
	detail := ""
	button := "Reconnect"
	switch {
	case s.connecting:
	case s.signedOut:
		text = "Signed out of " + s.where() + "."
		detail = "The session is kept on the server while it runs. Sign in to connect again."
		button = "Sign In"
	case s.needsSignIn:
		text = s.where() + " needs a sign-in."
		detail = "Sign In tries again; Close Tabs leaves the session on the server."
		button = "Sign In"
	case !s.retryAt.IsZero():
		secs := int(time.Until(s.retryAt).Seconds() + 0.99)
		text = "Lost the connection to " + s.where() + "."
		detail = fmt.Sprintf("Trying again in %ds (%d of %d).", max(0, secs), s.attempt+1, len(rexRetries))
	default:
		text = s.where() + " isn't answering."
		detail = "Reconnect tries again; Close Tabs leaves the session on the server."
	}
	if s.lastErr != nil && !s.connecting && !s.signedOut {
		detail = strings.TrimSpace(detail + " " + firstLine(s.lastErr.Error()))
	}
	title := zp.Text(text).Bold()
	if s.connecting || !s.retryAt.IsZero() { // working on it
		title = zp.Row(zp.Spinner(th, 16, ""), title).Gap(10).Align(zp.Center)
	}
	box := zp.Col(
		title,
		zp.Text(detail).Size(th.FontSize-1).Fg(th.TextDim).Wrap(),
		zp.Row(zp.Spacer(),
			zp.Button(th, t.id+".rexoff.close", "Close Tabs"),
			disable(zp.PrimaryButton(th, t.id+".rexoff.retry", button), s.connecting)).Gap(8).Margin(4, 0, 0, 0),
	).Gap(8).Padding(16).W(zp.Px(420)).Bg(th.Surface).Radius(10).Border(1, th.Border).
		Shadow(zp.Shadow{Y: 6, Blur: 24, Color: zp.Hex("#000000").WithAlpha(0.45)}).Place(zp.Center, zp.Center)
	return zp.Stack(zp.Col().Grow(1).Bg(zp.Hex("#000000").WithAlpha(0.35)), box).Grow(1)
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

// rexOfflineEvent handles the note's buttons.
func (pj *jumper) rexOfflineEvent(ev zp.Event) bool {
	e, ok := ev.(zp.Click)
	if !ok || !strings.Contains(e.ID, ".rexoff.") {
		return false
	}
	w, i := pj.tabOf(e.ID)
	if w == nil {
		return true
	}
	s := rexOf(w.tabs[i])
	if s == nil {
		return true
	}
	switch {
	case strings.HasSuffix(e.ID, ".retry"):
		s.attempt = 0
		s.signedOut, s.needsSignIn = false, false // Sign In: connects, signing in afresh
		s.reconnect()
	case strings.HasSuffix(e.ID, ".close"):
		s.end("")
	}
	return true
}

// ------------------------------------------------------------- restart --

// sessionRex is a Rex session attached in a workspace, as PuddleJumper
// saves it.
type sessionRex struct {
	Server  string             `json:"server"`
	Session string             `json:"session"`
	Label   string             `json:"label,omitempty"`
	Windows []sessionRexWindow `json:"windows,omitempty"`
}

type sessionRexWindow struct {
	ID    string `json:"id"`
	Label string `json:"label,omitempty"`
}

// rexSaved are the Rex sessions attached in w (or waiting for their
// server), to attach to again.
func (pj *jumper) rexSaved(w *workspace) []sessionRex {
	var out []sessionRex
	for _, s := range pj.rex {
		if s.ws != w || s.ended || s.id == "" {
			continue
		}
		sr := sessionRex{Server: s.addr, Session: s.id, Label: s.label}
		for _, t := range w.tabs {
			if rexOf(t) == s {
				if rw := s.windows[t.rexWindow]; rw != nil {
					sr.Windows = append(sr.Windows, sessionRexWindow{ID: t.rexWindow, Label: rw.label})
				}
			}
		}
		out = append(out, sr)
	}
	return out
}

// restoreRex attaches to a saved session again, its windows waiting as
// tabs under their saved names until the server's view comes.
func (pj *jumper) restoreRex(w *workspace, sr sessionRex) *rexSession {
	if sr.Session == "" {
		return nil
	}
	addr := sr.Server
	if addr == "unix:" || addr == "unix://" {
		addr = ""
	}
	ep, err := rex.ParseAddress(addr)
	if err != nil {
		log.Printf("puddle-jumper: Rex %s: %v", sr.Server, err)
		return nil
	}
	s := pj.newRexSession(w, addr, sr.Session, ep)
	s.label, s.restored = sr.Label, true
	for _, sw := range sr.Windows {
		if sw.ID == "" {
			continue
		}
		rw := &rexWindow{tab: &tab{id: pj.id("tab"), remote: s, rexWindow: sw.ID}, label: sw.Label}
		rw.tab.name = sw.Label
		if defaultLabel(sw.Label) {
			rw.tab.name = ""
		}
		rw.tab.root = s.blankFor(rw)
		rw.tab.focus = rw.tab.root
		s.windows[sw.ID] = rw
		w.tabs = append(w.tabs, rw.tab)
	}
	s.connecting = true
	go s.connect(ep)
	return s
}

// ------------------------------------------------------------ blanks --

// blankFor is a window's pane while it has none (waiting for its server):
// a terminal with nothing in it, kept for the window.
func (s *rexSession) blankFor(rw *rexWindow) *pane {
	if rw.blank == nil {
		rw.blank = s.blankPane()
	}
	rw.blank.parent = nil
	return rw.blank
}

func (s *rexSession) blankPane() *pane {
	term, err := ghostty.Start(ghostty.Options{Source: newIdleSource(), NoReplies: true})
	if err != nil {
		log.Printf("puddle-jumper: a blank pane: %v", err)
	}
	return &pane{id: s.pj.id("pane"), profile: s.profile, term: term, inRex: true}
}

// idleSource is a terminal source with nothing coming, until it's closed.
type idleSource struct {
	once sync.Once
	done chan struct{}
}

func newIdleSource() *idleSource { return &idleSource{done: make(chan struct{})} }

func (i *idleSource) Read([]byte) (int, error) {
	<-i.done
	return 0, io.EOF
}
func (i *idleSource) Write(b []byte) (int, error)     { return len(b), nil }
func (i *idleSource) Resize(int, int, int, int) error { return nil }
func (i *idleSource) Close() error {
	i.once.Do(func() { close(i.done) })
	return nil
}
