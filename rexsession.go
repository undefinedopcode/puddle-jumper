package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/ghostty"

	"github.com/undefinedopcode/atlantis/pkg/client"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Rex sessions, as PuddleJumper's RexSession: a session on a Rex (or
// atlantis) server, each of its windows a tab and each block in a
// window's tiled layout a pane. The server's view is the truth: what's
// done to the tabs is asked of the server, and the view it then gives
// makes the tabs as they are.

var iconRex = connection("rex-tab-icon")

const rexShellFlavor = "com.superlogical.terminal.shell"

// rexShell is the layout of a new pane: a shell.
func rexShell() rex.Object { return rex.Object{"block": rex.Object{"flavor": rexShellFlavor}} }

type rexSession struct {
	startTried bool // this computer's server started (or asked about) for it
	pj         *jumper
	addr       string // the server, as given
	host       string // where it is, for the tab cards: "" for this computer
	id         string // its session_id
	label      string // its name
	ws         *workspace
	profile    string // its panes' profile
	conn       *rex.Conn
	trust      *rex.Trust

	// The app's goroutine's.
	windows   map[string]*rexWindow
	panes     map[string]*pane // by block
	streams   map[string]*rex.Stream
	revision  float64 // the last view's
	active    string  // the server's active window, as last seen
	attached  bool
	ended     bool
	viewing   bool                 // a view asked for
	viewAgain bool                 // and another after it
	splits    map[string]*pane     // by split_id, kept from view to view (a drag goes on)
	dragged   map[string]time.Time // splits this client resized, and when
	resizing  map[string]bool      // a resize waiting to go
	focusing  int                  // focus asked for and not answered: views until then are stale
	closedAt  time.Time            // a pane or window last closed here (Undo Close)
	show      string               // a window to show once it's here (moved here)

	// Offline (rexoffline.go).
	connecting bool            // a connection on its way
	offline    bool            // the server went away: waiting for it
	restored   bool            // reopened from the last run: a server away is waited for
	attempt    int             // tries since it went
	retryAt    time.Time       // the next ("" once they've all failed)
	retryGen   int             // the retry scheduled, so an older one's dropped
	lastErr    error           // why the last failed
	creates    []pendingCreate // lost with a connection, to send again
	spare      *pane           // a layout with no block in it (it shouldn't happen)

	// Signing in (rexsignin.go).
	auth        rexAuth        // how the server's signed in to
	principal   map[string]any // who the connection's signed in as (server.whoami)
	signedOut   bool           // signed out: waiting for Sign In
	needsSignIn bool           // refused: retrying won't help until Sign In

	// Owners and clipboard writes (rexowners.go).
	clientID string                // this client's, as the server knows it
	owners   map[string]string     // the blocks' owners, by block
	down     map[string]*blockDown // the blocks that are unavailable (rexavail.go)
	taking   map[string]bool       // blocks being taken over

	// The keymap and scripts (rexkeys.go).
	keymap                     rexKeymap
	keymapPending, keymapAgain bool
	scriptsSent                bool
}

type rexWindow struct {
	tab       *tab
	label     string
	tiled     *pane       // the tiled layer's panes (nil: none tiled)
	floats    []*rexFloat // floating layers, the topmost last
	zoom      *pane       // a block zoomed over the whole window
	tiledZoom *pane       // one zoomed in the tiled layer (floats still over it)
	area      [2]float32  // the tab's room, in pixels
	blank     *pane       // its pane while it has none (waiting for the server)
}

// rexFloat is a floating layer: its panes, where it is (a fraction of the
// window: x, y, width, height).
type rexFloat struct {
	layer  string
	bounds [4]float32
	root   *pane
	moved  time.Time // this client moved it: views from before keep its place
}

var _ remoteSession = (*rexSession)(nil)

// attachRex attaches to a session on a Rex server (a new one if session
// is ""), its windows going in the current workspace as tabs.
func (pj *jumper) attachRex(addr, session string) error {
	return pj.attachRexIn(pj.space(), addr, session)
}

func (pj *jumper) attachRexIn(ws *workspace, addr, session string) error {
	ep, err := rex.ParseAddress(addr)
	if err != nil {
		return err
	}
	for _, s := range pj.rex {
		if s.addr == addr && s.id == session && session != "" && !s.ended {
			if w := s.windows[s.active]; w != nil {
				pj.goToTab(w.tab.id)
			}
			return nil
		}
	}
	s := pj.newRexSession(ws, addr, session, ep)
	s.connecting = true
	go s.connect(ep)
	return nil
}

// newRexSession is a session not connected yet, in ws.
func (pj *jumper) newRexSession(ws *workspace, addr, session string, ep client.Endpoint) *rexSession {
	s := &rexSession{pj: pj, addr: addr, id: session, ws: ws, profile: pj.settings.DefaultProfile,
		windows: map[string]*rexWindow{}, panes: map[string]*pane{}, streams: map[string]*rex.Stream{}, revision: -1,
		splits: map[string]*pane{}, dragged: map[string]time.Time{}, resizing: map[string]bool{}}
	if ep.Socket == "" {
		s.host = hostOfAddress(addr)
	}
	s.trust = pj.trust()
	s.auth = pj.rexAuthFor(addr)
	pj.rex = append(pj.rex, s)
	return s
}

// hostOfAddress is the host an address names, for showing.
func hostOfAddress(addr string) string {
	h := addr
	if _, rest, ok := strings.Cut(h, "://"); ok {
		h = rest
	}
	if _, rest, ok := strings.Cut(h, "@"); ok {
		h = rest
	}
	h, _, _ = strings.Cut(h, "/")
	return h
}

// trust is the certificates trusted by their hash, loaded once.
func (pj *jumper) trust() *rex.Trust {
	if pj.rexTrust == nil {
		dir, err := os.UserConfigDir()
		if err != nil {
			dir = os.TempDir()
		}
		t, err := rex.LoadTrust(filepath.Join(dir, "puddlejumper", "rex-trust.json"))
		if err != nil {
			log.Printf("puddle-jumper: %v", err)
		}
		pj.rexTrust = t
	}
	return pj.rexTrust
}

// connect connects, makes the session if there isn't one, and attaches
// (from a goroutine of its own).
func (s *rexSession) connect(ep client.Endpoint) {
	// Long enough for a sign-in in the browser (a certificate login).
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	// A failure to reach the server leaves a session it had (one attached
	// before, or restored) waiting for it; anything else ends it.
	fail := func(err error, away bool) {
		s.pj.post(func() {
			if s.ended {
				return
			}
			s.connecting = false
			if s.pj.offerStart(s, err) { // no server here: start one?
				return
			}
			if refusedErr(err) {
				s.needsSignIn = true
			}
			if away && (s.offline || s.restored) {
				s.goOffline(err)
				return
			}
			s.end(err.Error())
		})
	}
	c, err := s.auth.dial(ctx, ep)
	if err != nil {
		var u *rex.UntrustedError
		fail(err, !errors.As(err, &u))
		return
	}
	id := s.id
	if id == "" {
		r, _, err := c.Create(ctx, "session.create", rex.Object{"initial_windows": []any{rex.Object{"layout": rexShell()}}})
		if err != nil {
			c.Close()
			fail(fmt.Errorf("could not make a session: %w", err), false)
			return
		}
		id, _ = r["session_id"].(string)
	}
	r, err := c.Call(ctx, "session.attach", rex.Object{"session_id": id})
	if err != nil {
		c.Close()
		switch code := rexCode(err); {
		case code == "session_not_found" || code == "not_found":
			fail(fmt.Errorf("the session is no longer on %s", s.where()), false)
		case code == "":
			fail(err, true) // the connection, not the server, failed
		default:
			fail(fmt.Errorf("could not attach: %w", err), false)
		}
		return
	}
	view, _ := r["view"].(map[string]any)
	s.pj.post(func() {
		if s.ended {
			c.Close()
			return
		}
		s.attachedTo(c, id, view)
	})
	go s.events(c, id)
}

// events hands the server's events to the app's goroutine, until the
// connection ends.
func (s *rexSession) events(c *rex.Conn, id string) {
	for e := range c.Events() {
		outer, _ := e["payload"].(map[string]any)
		kind, _ := outer["type"].(string)
		body, _ := outer["payload"].(map[string]any)
		switch kind {
		case "session_event":
			if body["session_id"] != id {
				continue
			}
			ev, _ := body["event"].(map[string]any)
			switch ev["type"] {
			case "session_view_changed", "block_closed":
				s.pj.post(s.fetchView)
			case "block_owner_changed":
				p, _ := ev["payload"].(map[string]any)
				block, _ := p["block_id"].(string)
				owner, _ := p["owner"].(string)
				s.pj.post(func() { s.setOwner(block, owner) })
			case "block_availability_changed":
				p, _ := ev["payload"].(map[string]any)
				block, _ := p["block_id"].(string)
				s.pj.post(func() {
					s.setAvailability(block, obj(p["availability"]))
					s.fetchView() // a view asked for before this may yet come
				})
			case "block_event":
				p, _ := ev["payload"].(map[string]any)
				block, _ := p["block_id"].(string)
				if p["name"] == "clipboard_written" {
					cw, _ := p["payload"].(map[string]any)
					s.pj.post(func() { s.clipboardWritten(block, cw) })
				}
			case "session_destroyed":
				s.pj.post(func() { s.end("") })
			}
		case "client_perform_requested":
			call, _ := body["call_id"].(string)
			action, _ := body["action"].(string)
			block := ""
			if body["session_id"] == id {
				block, _ = body["block_id"].(string)
			}
			args := obj(body["args"])
			if call != "" {
				s.pj.post(func() { s.performRequested(call, action, args, block) })
			}
		case "client_prompt_requested":
			call, _ := body["call_id"].(string)
			pr := obj(body["prompt"])
			if call != "" {
				s.pj.post(func() { s.promptRequested(call, pr) })
			}
		case "client_prompt_ended":
			call, _ := body["call_id"].(string)
			s.pj.post(func() { s.promptEnded(call) })
		case "client_call_requested":
			if call, _ := body["call_id"].(string); call != "" {
				s.pj.post(func() {
					s.replyCall(call, nil, rex.Object{"code": "not_supported", "message": "PuddleJumper can't reach other servers for actions"})
				})
			}
		case "keymap_changed":
			hash, _ := body["hash"].(string)
			s.pj.post(func() {
				if !s.keymap.loaded || hash != s.keymap.hash {
					s.fetchKeymap()
				}
			})
		case "session_destroyed":
			if body["session_id"] == s.id {
				s.pj.post(func() { s.end("") })
			}
		}
	}
	err := c.Err()
	s.pj.post(func() {
		if s.conn == c && !s.ended {
			s.goOffline(err) // its tabs wait for the server
		}
	})
}

// where is the server, for messages.
func (s *rexSession) where() string {
	if s.host != "" {
		return s.host
	}
	return "this computer's server"
}

// fetchView asks for the session's view, one request at a time.
func (s *rexSession) fetchView() {
	if s.ended || !s.attached {
		return
	}
	if s.viewing {
		s.viewAgain = true
		return
	}
	s.viewing = true
	c, id := s.conn, s.id
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		v, err := c.Call(ctx, "session.view", rex.Object{"session_id": id})
		s.pj.post(func() {
			s.viewing = false
			if s.ended {
				return
			}
			if err != nil {
				if code := rexCode(err); code == "session_not_found" || code == "not_found" {
					s.end("")
				}
				return
			}
			s.applyView(v)
			if s.viewAgain {
				s.viewAgain = false
				s.fetchView()
			}
		})
	}()
}

// applyView makes the tabs and panes as the view has them: windows and
// blocks it no longer has go, new ones are made, and the server's active
// window is shown if it changed.
func (s *rexSession) applyView(v map[string]any) {
	if v == nil {
		return
	}
	rev, _ := v["revision"].(float64)
	if rev < s.revision {
		return // an older view than one applied
	}
	s.revision = rev
	if l, ok := v["label"].(string); ok {
		s.label = l
	}
	wins, _ := v["windows"].([]any)
	seen := map[string]bool{}
	blocks := map[string]bool{}
	splits := map[string]bool{}
	var order []*tab
	for _, wv := range wins {
		w, _ := wv.(map[string]any)
		id, _ := w["window_id"].(string)
		if id == "" || len(layersOf(w)) == 0 {
			continue
		}
		seen[id] = true
		rw := s.windows[id]
		label, _ := w["label"].(string)
		if rw == nil {
			rw = &rexWindow{tab: &tab{id: s.pj.id("tab"), remote: s, rexWindow: id}}
			s.windows[id] = rw
		}
		rw.label = label
		rw.tab.name = label
		if defaultLabel(label) {
			rw.tab.name = "" // the focused pane's title, as a new tab's
		}
		t := rw.tab
		focus := t.focus
		s.ownersFrom(w)
		s.layers(rw, w, blocks, splits)
		// The server's focus, unless this client's asked for its own since.
		if fb, _ := w["focused_block_id"].(string); fb != "" && s.panes[fb] != nil && s.focusing == 0 {
			focus = s.panes[fb]
		}
		if focus == nil || t.root.find(focus.id) == nil {
			focus = t.root.leaves()[0]
		}
		if t == s.pj.current() {
			s.pj.focus(t, focus)
		} else {
			t.focus = focus
		}
		order = append(order, t)
	}
	for id, rw := range s.windows {
		if !seen[id] {
			delete(s.windows, id)
			s.pj.dropTab(rw.tab)
			if rw.blank != nil && rw.blank.term != nil {
				rw.blank.term.Close()
			}
		}
	}
	for b, p := range s.panes {
		if !blocks[b] {
			s.dropPane(b, p)
		}
	}
	for id := range s.splits {
		if !splits[id] {
			delete(s.splits, id)
			delete(s.dragged, id)
		}
	}
	s.placeTabs(order)
	if a, _ := v["active_window_id"].(string); a != "" && a != s.active && s.focusing == 0 {
		s.active = a
		if rw := s.windows[a]; rw != nil {
			s.activate(rw.tab)
		}
	}
	s.ws.release(s) // its first view placed: it follows the server's active window from now
	if rw := s.windows[s.show]; rw != nil {
		s.show = ""
		s.pj.goToTab(rw.tab.id)
	}
	if len(s.windows) == 0 {
		s.end("")
	}
}

// defaultLabel reports whether a window's label is the server's own
// ("Window 6edd0540"), not one given.
func defaultLabel(l string) bool {
	id, ok := strings.CutPrefix(l, "Window ")
	if !ok || len(id) != 8 {
		return false
	}
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// layers makes a window's panes: the tiled layer's tree, each floating
// layer's, and the zoom. The tab's root holds them all (a pane in any is
// found in it), the tiled tree first, under "layers" nodes that aren't
// drawn as splits: the window's view draws the layers itself.
func (s *rexSession) layers(rw *rexWindow, w map[string]any, blocks, splits map[string]bool) {
	had := map[string]*rexFloat{}
	for _, f := range rw.floats {
		had[f.layer] = f
	}
	rw.tiled, rw.floats = nil, nil
	for _, lv := range layersOf(w) {
		l, _ := lv.(map[string]any)
		layout, _ := l["layout"].(map[string]any)
		if layout == nil || !hasBlock(layout) {
			continue
		}
		root := s.tree(layout, nil, blocks, splits)
		switch l["kind"] {
		case "tiled":
			rw.tiled = root
		case "floating":
			id, _ := l["layer_id"].(string)
			f := had[id]
			if f == nil {
				f = &rexFloat{layer: id}
			}
			f.root = root
			if b := rectOf(l["bounds"]); b != [4]float32{} && time.Since(f.moved) > time.Second {
				f.bounds = b
			}
			markFloat(root, id)
			rw.floats = append(rw.floats, f)
		}
	}
	root := rw.tiled
	for _, f := range rw.floats {
		if root == nil {
			root = f.root
			continue
		}
		n := &pane{id: s.pj.id("layers"), layers: true, a: root, b: f.root, ratio: 1}
		root.parent, f.root.parent = n, n
		root = n
	}
	if root == nil {
		root = s.blankFor(rw)
	} else if rw.blank != nil {
		rw.blank.term.Close() // its panes have come
		rw.blank = nil
	}
	rw.tab.root = root
	zoomed := func(k string) *pane {
		if b, _ := w[k].(string); b != "" {
			return s.panes[b]
		}
		return nil
	}
	rw.zoom, rw.tiledZoom = zoomed("zoomed_block_id"), zoomed("tiled_zoomed_block_id")
}

// layersOf is a window's layers, bottom first.
func layersOf(w map[string]any) []any {
	l, _ := w["layers"].([]any)
	return l
}

// hasBlock reports whether a layout has a block in it.
func hasBlock(l map[string]any) bool {
	if b, _ := l["block_id"].(string); b != "" {
		return true
	}
	sp, _ := l["split"].(map[string]any)
	for _, k := range []string{"before", "after"} {
		if kid, _ := sp[k].(map[string]any); kid != nil && hasBlock(kid) {
			return true
		}
	}
	return false
}

// markFloat notes a floating layer's panes as its.
func markFloat(p *pane, layer string) {
	p.rexLayer = layer
	if !p.leaf() {
		markFloat(p.a, layer)
		markFloat(p.b, layer)
	}
}

// rectOf reads a rect as Rex sends it, [x, y, w, h].
func rectOf(v any) [4]float32 {
	a, _ := v.([]any)
	var r [4]float32
	if len(a) != 4 {
		return r
	}
	for i := range a {
		f, _ := a[i].(float64)
		r[i] = float32(f)
	}
	return r
}

// tiledLayout is a window's tiled layer's layout.
func tiledLayout(w map[string]any) map[string]any {
	layers, _ := w["layers"].([]any)
	for _, lv := range layers {
		l, _ := lv.(map[string]any)
		if l["kind"] == "tiled" {
			layout, _ := l["layout"].(map[string]any)
			return layout
		}
	}
	return nil
}

// placeTabs puts the session's tabs in the view's order.
func (s *rexSession) placeTabs(order []*tab) {
	w := s.ws
	var shown *tab
	if w.active >= 0 && w.active < len(w.tabs) {
		shown = w.tabs[w.active]
	}
	mine := map[*tab]bool{}
	for _, t := range order {
		mine[t] = true
	}
	var slots []int
	for i, t := range w.tabs {
		if mine[t] {
			slots = append(slots, i)
		}
	}
	// Those here keep these places, in the view's order; new ones go at
	// the end; ones moved to another workspace stay there.
	var here []*tab
	for _, t := range order {
		if o, _ := s.pj.tabOf(t.id); o == nil || o == w {
			here = append(here, t)
		}
	}
	for i, t := range here {
		if i < len(slots) {
			w.tabs[slots[i]] = t
		} else {
			w.tabs = append(w.tabs, t)
		}
	}
	if shown != nil {
		if i := slices.Index(w.tabs, shown); i >= 0 {
			w.active = i
		}
	} else if len(w.tabs) > 0 {
		w.active = 0
		if w == s.pj.space() {
			s.pj.show(0)
		}
	}
}

// activate shows t, the server's active window, switching to its
// workspace: another client or a script chose it. The window asks for
// attention if it isn't the active one (it can't raise itself).
func (s *rexSession) activate(t *tab) {
	w, i := s.pj.tabOf(t.id)
	if w == nil || s.ws.held(s) { // reattaching at startup: the tab saved as shown stays
		return
	}
	if w.active == i && w == s.pj.space() {
		return
	}
	if w != s.pj.space() {
		s.pj.switchTo(slices.Index(s.pj.spaces, w))
	}
	w.active = i
	t.unseen = false
	s.pj.focus(t, t.focus)
	if s.pj.win != nil && !s.pj.winFocused {
		s.pj.win.RequestAttention()
	}
}

// tree is a layout as the app's binary splits, the blocks in it noted.
func (s *rexSession) tree(l map[string]any, parent *pane, blocks, splits map[string]bool) *pane {
	if b, _ := l["block_id"].(string); b != "" {
		blocks[b] = true
		p := s.paneFor(b)
		p.parent, p.rexLayer = parent, ""
		return p
	}
	sp, _ := l["split"].(map[string]any)
	before, _ := sp["before"].(map[string]any)
	after, _ := sp["after"].(map[string]any)
	if before == nil || after == nil {
		// Not a split we know: the first block in it, if any.
		for _, k := range []string{"before", "after"} {
			if kid, _ := sp[k].(map[string]any); kid != nil {
				return s.tree(kid, parent, blocks, splits)
			}
		}
		if s.spare == nil {
			s.spare = s.blankPane()
		}
		s.spare.parent = parent
		return s.spare
	}
	ratio, _ := sp["ratio"].(float64)
	if ratio <= 0 || ratio >= 1 {
		ratio = 0.5
	}
	// The same split keeps its pane (and its ID, which a drag holds on to).
	id, _ := sp["split_id"].(string)
	n := s.splits[id]
	if n == nil || id == "" {
		n = &pane{id: s.pj.id("split"), rexSplit: id}
		if id != "" {
			s.splits[id] = n
		}
	}
	n.rexLayer = ""
	splits[id] = true
	n.parent, n.vertical = parent, sp["direction"] == "vertical"
	// A split being dragged here keeps the drag's ratio: views from
	// before it would pull it back.
	if at, ok := s.dragged[id]; !ok || time.Since(at) > time.Second {
		n.ratio = float32(ratio)
	}
	n.a = s.tree(before, n, blocks, splits)
	n.b = s.tree(after, n, blocks, splits)
	return n
}

// paneFor is a block's pane, made (its stream opened) if it's new.
func (s *rexSession) paneFor(block string) *pane {
	if p := s.panes[block]; p != nil {
		return p
	}
	st := rex.OpenStream(s.conn, s.id, block)
	p := &pane{}
	st.OnMarker = func(m rex.Object) {
		// The block's size, which another client may have set.
		if m["type"] == "resize" {
			cols, _ := m["cols"].(float64)
			rows, _ := m["rows"].(float64)
			s.pj.post(func() { p.rexScreen = [2]int{int(cols), int(rows)} })
		}
	}
	term, err := ghostty.Start(ghostty.Options{Source: rexSource{st}, NoReplies: true, Scrollback: s.pj.settings.Scrollback})
	if err != nil {
		log.Printf("puddle-jumper: Rex block %s: %v", block, err)
	}
	*p = pane{id: s.pj.id("pane"), profile: s.profile, term: term, rexBlock: block, inRex: true,
		scrollback: s.pj.settings.Scrollback}
	s.panes[block] = p
	s.streams[block] = st
	s.sendTheme(p, st)
	return p
}

// syncThemes tells the server each pane's colours as they change (its
// scheme, profile or the desktop's light or dark).
func (s *rexSession) syncThemes() {
	for block, p := range s.panes {
		if st := s.streams[block]; st != nil {
			s.sendTheme(p, st)
		}
	}
}

// sendTheme tells the server the pane's colours: it answers programs'
// colour queries itself. Unchanged colours aren't sent again.
func (s *rexSession) sendTheme(p *pane, st *rex.Stream) {
	cs, _, _ := s.pj.paneScheme(p)
	var palette []string
	for i, c := range cs.Palette {
		palette = append(palette, fmt.Sprintf("%d=%s", i, strings.TrimPrefix(c.Hex(), "#")))
	}
	st.SetTheme(cs.Foreground.Hex(), cs.Background.Hex(), palette)
}

// dropPane closes a block's pane: the server no longer has it.
func (s *rexSession) dropPane(block string, p *pane) {
	delete(s.panes, block)
	delete(s.down, block)
	if st := s.streams[block]; st != nil {
		st.Close()
		delete(s.streams, block)
	}
	if p.term != nil {
		p.term.Close()
	}
}

// end lets the session go: its tabs and panes, and the connection.
// reason, if any, is reported.
func (s *rexSession) end(reason string) {
	if s.ended {
		return
	}
	s.ended = true
	s.ws.release(s)
	s.retryGen++ // no more tries
	for id, rw := range s.windows {
		delete(s.windows, id)
		s.pj.dropTab(rw.tab)
		if rw.blank != nil && rw.blank.term != nil {
			rw.blank.term.Close()
		}
	}
	if s.spare != nil && s.spare.term != nil {
		s.spare.term.Close()
	}
	for b, p := range s.panes {
		s.dropPane(b, p)
	}
	if s.conn != nil {
		s.conn.Close()
	}
	if i := slices.Index(s.pj.rex, s); i >= 0 {
		s.pj.rex = slices.Delete(s.pj.rex, i, i+1)
	}
	if reason != "" {
		s.pj.reportErr(errors.New("Rex: " + reason))
	}
}

// renameSession gives the session a new name.
func (s *rexSession) renameSession(name string) {
	s.call("session.set_label", rex.Object{"label": name})
}

// detach leaves the session running on the server. done is closed once
// the server has heard (or a short wait has passed).
func (s *rexSession) detach() (done chan struct{}) {
	done = make(chan struct{})
	c, id := s.conn, s.id
	s.conn = nil // end leaves it to this
	s.end("")
	if c == nil {
		close(done)
		return done
	}
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		c.Call(ctx, "session.detach", rex.Object{"session_id": id})
		c.Close()
	}()
	return done
}

// destroy ends the session on the server, and its programs.
func (s *rexSession) destroy() {
	if c := s.conn; c != nil {
		c.Go("session.destroy", rex.Object{"session_id": s.id}, nil)
	}
}

func rexCode(err error) string { return client.Code(err) }

// What the user does to a Rex tab, asked of the server: the view it then
// gives does it.

// call sends a request without waiting; a refusal is reported.
func (s *rexSession) call(method string, payload rex.Object) {
	if s.conn == nil || s.ended {
		return
	}
	payload["session_id"] = s.id
	s.conn.Go(method, payload, func(_ rex.Object, err error) {
		if err != nil {
			s.pj.post(func() { s.pj.reportErr(fmt.Errorf("Rex %s: %w", method, err)) })
		}
	})
}

// create sends a request that makes something, with an idempotency key.
func (s *rexSession) create(method string, payload rex.Object) {
	if s.conn == nil || s.ended {
		return
	}
	payload["session_id"] = s.id
	c := s.conn
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, key, err := c.Create(ctx, method, payload)
		if err == nil {
			return
		}
		s.pj.post(func() {
			// The connection went, not the server refusing: it may have
			// been made, or not. Sent again with its key once back.
			if rexCode(err) == "" && c.Has(rex.RevIdempotency) && !s.ended {
				s.creates = append(s.creates, pendingCreate{method: method, payload: payload, key: key,
					at: time.Now(), instance: c.InstanceID()})
				return
			}
			s.pj.reportErr(fmt.Errorf("Rex %s: %w", method, err))
		})
	}()
}

func (s *rexSession) windowOf(t *tab) string {
	if t.remote == remoteSession(s) {
		return t.rexWindow
	}
	return ""
}

func (s *rexSession) newWindow() {
	s.create("session.new_window", rex.Object{"layout": rexShell(), "focus": true})
}

func (s *rexSession) selectWindow(t *tab) {
	if w := s.windowOf(t); w != "" && w != s.active {
		s.active = w
		s.focus("session.focus_window", rex.Object{"window_id": w})
	}
}

func (s *rexSession) selectPane(p *pane) {
	if p.rexBlock != "" {
		s.focus("session.focus_block", rex.Object{"block_id": p.rexBlock})
	}
}

// focus asks for a focus change; until it's answered, the focus in views
// is older than it and isn't followed.
func (s *rexSession) focus(method string, payload rex.Object) {
	if s.conn == nil || s.ended {
		return
	}
	s.focusing++
	payload["session_id"] = s.id
	s.conn.Go(method, payload, func(rex.Object, error) {
		s.pj.post(func() {
			if s.focusing > 0 {
				s.focusing--
			}
			if s.focusing == 0 && s.attached {
				s.fetchView() // the server's focus, as it now is
			}
		})
	})
}

// splitMoved sends a divider's new place, once a drag settles a little.
func (s *rexSession) splitMoved(t *tab, n *pane) {
	id := n.rexSplit
	if id == "" || n.a == nil || n.b == nil {
		return
	}
	s.dragged[id] = time.Now()
	if s.resizing[id] {
		return
	}
	s.resizing[id] = true
	time.AfterFunc(60*time.Millisecond, func() {
		s.pj.post(func() {
			delete(s.resizing, id)
			if s.splits[id] != n || s.ended {
				return
			}
			before, after := n.a.leaves(), n.b.leaves()
			dir := "horizontal"
			if n.vertical {
				dir = "vertical"
			}
			s.dragged[id] = time.Now()
			s.call("session.resize_pane", rex.Object{"before_block_id": before[len(before)-1].rexBlock,
				"after_block_id": after[0].rexBlock, "direction": dir, "ratio": float64(max(0.05, min(n.ratio, 0.95)))})
		})
	})
}

func (s *rexSession) split(p *pane, across bool) {
	if p == nil || p.rexBlock == "" {
		return
	}
	dir := "vertical"
	if across {
		dir = "horizontal"
	}
	s.create("session.new_split", rex.Object{"anchor_id": p.rexBlock, "direction": dir, "side": "after",
		"layout": rexShell(), "focus": true})
}

func (s *rexSession) closePane(t *tab, p *pane) {
	if len(t.root.leaves()) == 1 {
		s.closeTab(t)
		return
	}
	s.closedAt = time.Now()
	s.call("block.close", rex.Object{"block_id": p.rexBlock, "undoable": true})
}

// closeTab closes a window; the session's last asks first (End Session,
// or Detach).
func (s *rexSession) closeTab(t *tab) {
	if len(s.windows) > 1 {
		s.closeWindow(t)
		return
	}
	s.pj.rexClosing = t
}

func (s *rexSession) closeWindow(t *tab) {
	if w := s.windowOf(t); w != "" {
		s.closedAt = time.Now()
		s.call("session.close_window", rex.Object{"window_id": w, "undoable": true})
	}
}

func (s *rexSession) rename(t *tab, name string) {
	if w := s.windowOf(t); w != "" {
		s.call("session.set_window_label", rex.Object{"window_id": w, "label": name})
	}
}

// The panes size themselves: each terminal tells the server its size.
func (s *rexSession) setArea(t *tab, w, h float32) {
	if rw := s.windows[t.rexWindow]; rw != nil {
		rw.area = [2]float32{w, h}
	}
}
func (s *rexSession) setCell(float32, float32) {}
func (s *rexSession) statusReported(*pane)     {}
func (s *rexSession) clearHistory(*pane)       {} // the server's copy is its own

// view draws a window: its tiled layer, its floating layers over it, or
// the block zoomed over the whole window.
func (s *rexSession) view(t *tab) *zp.El {
	// Its size: where floating layers go, and how far a drag moves one.
	body := zp.Col(s.layersView(t)).ID(t.id + ".area").ReportSize().Grow(1).MinW(zp.Px(0)).MinH(zp.Px(0))
	if s.offline || !s.attached {
		return zp.Stack(body, s.offlineNote(t)).Grow(1)
	}
	return body
}

func (s *rexSession) layersView(t *tab) *zp.El {
	rw := s.windows[t.rexWindow]
	if rw == nil {
		return s.pj.paneView(t, t.root)
	}
	if rw.zoom != nil {
		return s.pj.paneView(t, rw.zoom)
	}
	var layers []*zp.El
	switch {
	case rw.tiledZoom != nil:
		layers = append(layers, s.pj.paneView(t, rw.tiledZoom))
	case rw.tiled != nil:
		layers = append(layers, s.pj.paneView(t, rw.tiled))
	default:
		layers = append(layers, zp.Col().Grow(1))
	}
	for _, f := range rw.floats {
		layers = append(layers, s.floatView(t, rw, f))
	}
	return zp.Stack(layers...).Grow(1)
}

// floatView is a floating layer, where its bounds put it in the window,
// with a grip at its corner to resize it (its title bar moves it).
func (s *rexSession) floatView(t *tab, rw *rexWindow, f *rexFloat) *zp.El {
	area := rw.area
	if area[0] <= 0 || area[1] <= 0 {
		area = [2]float32{max(400, s.pj.winW-s.pj.settings.SidebarWidth), max(300, s.pj.winH-80)}
	}
	b := f.bounds
	x, y, w, h := b[0]*area[0], b[1]*area[1], max(120, b[2]*area[0]), max(80, b[3]*area[1])
	grip := zp.Col().ID("rexfloat."+f.layer+".size").Draggable().Cursor(zp.CursorResizeNWSE).
		W(zp.Px(16)).H(zp.Px(16)).Place(zp.End, zp.End)
	return zp.Stack(s.pj.paneView(t, f.root), grip).Radius(10).
		Shadow(zp.Shadow{Y: 6, Blur: 24, Color: zp.Hex("#000000").WithAlpha(0.45)}).
		W(zp.Px(w)).H(zp.Px(h)).Grow(0).Shrink(0).Place(zp.Start, zp.Start).Margin(y, 0, 0, x)
}

func (s *rexSession) detail() string {
	d := "Rex " + s.label
	if s.host != "" {
		d += " · " + s.host
	}
	return d
}

func (s *rexSession) group(by string) (key, name string, icon *zp.IconImage) {
	switch by {
	case "kind":
		return "kind:rex", "Rex", iconRex
	case "session":
		return "session:rex:" + s.addr + "/" + s.id, s.label, iconRex
	case "host":
		if s.host != "" {
			return "host:" + s.host, s.host, iconRex
		}
		return "host:", "This computer", iconLocal
	}
	return "", "", nil
}

// rexCloseBox asks before closing a session's last window.
func (pj *jumper) rexCloseBox() *zp.El {
	m := zp.Message{Title: "Close the Rex session?", Buttons: []zp.MessageButton{
		{ID: "rexclose.cancel", Label: "Cancel"},
		{ID: "rexclose.end", Label: "End Session", Kind: zp.ButtonDanger},
		{ID: "rexclose.detach", Label: "Detach", Default: true},
	}}
	if t := pj.rexClosing; t != nil {
		if s, ok := t.remote.(*rexSession); ok {
			m.Text = fmt.Sprintf("This is the last window of Rex session %s: closing it ends the session, "+
				"and the programs in it. Detach to leave it running on %s.", s.label, s.where())
		}
	}
	return zp.MessageBox(pj.theme, "rexclose.box", pj.rexClosing != nil, m)
}

func (pj *jumper) rexCloseEvent(ev zp.Event) bool {
	e, ok := ev.(zp.Click)
	if !ok || pj.rexClosing == nil || !strings.HasPrefix(e.ID, "rexclose.") {
		return false
	}
	t := pj.rexClosing
	pj.rexClosing = nil
	if s, ok := t.remote.(*rexSession); ok {
		switch e.ID {
		case "rexclose.end":
			s.destroy()
		case "rexclose.detach":
			s.detach()
		}
	}
	pj.refocus()
	return true
}
