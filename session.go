package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The session: the workspaces, tabs and split layouts open, saved as they
// change and reopened at the next start, each pane with a fresh shell in
// its directory and with its profile. The format is PuddleJumper's
// (tabs it has that this doesn't yet, like tmux and Rex, are left out),
// so its saved session is read the first time.

type sessionFile struct {
	Version    int            `json:"version"`
	Current    int            `json:"current"`
	Workspaces []sessionSpace `json:"workspaces"`
}

type sessionSpace struct {
	ID         string       `json:"id"`
	Name       string       `json:"name"`
	Colour     string       `json:"colour"`
	Root       string       `json:"root"`
	CurrentTab int          `json:"currentTab"`
	Tabs       []sessionTab `json:"tabs"`
	// tmux sessions attached in it, reattached if they're still running
	// (PuddleJumper's: label and command; Host and Session ours).
	Tmux []sessionTmux `json:"tmux,omitempty"`
	// Rex sessions attached in it (or waiting for their server).
	Rex []sessionRex `json:"rex,omitempty"`
	// Shown: the tmux or Rex window shown (CurrentTab is then the next
	// tab of a kind saved in Tabs, for PuddleJumper).
	Shown *sessionShown `json:"shown,omitempty"`
}

type sessionTmux struct {
	Label   string   `json:"label"`
	Command []string `json:"command"`
	Host    string   `json:"host,omitempty"`
	Session string   `json:"session,omitempty"`
}

// runningTmux reports whether a tmux session by a name is running here;
// tmux is asked the first time it's needed.
func runningTmux() func(name string) bool {
	var names []string
	asked := false
	return func(name string) bool {
		if name == "" {
			return false
		}
		if !asked {
			names, asked = tmuxSessions(), true
		}
		return slices.Contains(names, name)
	}
}

// name is the tmux session's name: as saved, or the command's -s.
func (st sessionTmux) name() string {
	if st.Session != "" {
		return st.Session
	}
	for i, a := range st.Command {
		if a == "-s" && i+1 < len(st.Command) {
			return strings.Trim(st.Command[i+1], "'")
		}
	}
	return ""
}

type sessionTab struct {
	Title  string       `json:"title"`
	Layout *sessionNode `json:"layout,omitempty"` // nil: a kind of tab not restored here
}

// sessionNode is a pane: a terminal (Dir, Profile), or a split of Panes
// ("right": side by side; "down": stacked) with their Sizes.
type sessionNode struct {
	Active  *int           `json:"active,omitempty"` // the layout's root: the focused terminal, in order
	Dir     string         `json:"dir,omitempty"`
	Profile string         `json:"profile,omitempty"`
	Split   string         `json:"split,omitempty"`
	Sizes   []float64      `json:"sizes,omitempty"`
	Panes   []sessionNode  `json:"panes,omitempty"`
	Resume  *sessionResume `json:"resume,omitempty"` // a terminal's program to start again
	URL     string         `json:"url,omitempty"`    // a web pane's page
}

func sessionPath() (string, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "puddle-jumper", "session.json"), nil
}

// session is the app's state, to save.
func (pj *jumper) session() sessionFile {
	s := sessionFile{Version: 1, Current: pj.cur}
	for _, w := range pj.spaces {
		ss := sessionSpace{ID: w.id, Name: w.name, Colour: w.colour, Root: w.root, CurrentTab: w.active, Tabs: []sessionTab{}}
		for _, t := range pj.tmux {
			if t.ws == w && !t.ended {
				ss.Tmux = append(ss.Tmux, sessionTmux{Label: t.label, Command: t.argv, Host: t.host, Session: t.name})
			}
		}
		ss.Rex = pj.rexSaved(w)
		ss.Shown = shownOf(w)
		for i, t := range w.tabs {
			if t.remote != nil { // the session has it; the attachment is saved
				if i < w.active {
					ss.CurrentTab--
				}
				continue
			}
			n := pj.saveNode(t.root)
			active := max(0, indexOf(t.root.leaves(), t.focus))
			n.Active = &active
			ss.Tabs = append(ss.Tabs, sessionTab{Title: t.name, Layout: &n})
		}
		s.Workspaces = append(s.Workspaces, ss)
	}
	return s
}

func indexOf(ps []*pane, p *pane) int {
	for i, q := range ps {
		if q == p {
			return i
		}
	}
	return -1
}

func (pj *jumper) saveNode(p *pane) sessionNode {
	if p.leaf() {
		if p.web != nil {
			return sessionNode{URL: savedURL(p)}
		}
		return sessionNode{Dir: dirOf(p), Profile: p.profile, Resume: pj.savedResume(p)}
	}
	split := "right"
	if p.vertical {
		split = "down"
	}
	return sessionNode{Split: split,
		Sizes: []float64{float64(round3(p.ratio)), float64(round3(1 - p.ratio))},
		Panes: []sessionNode{pj.saveNode(p.a), pj.saveNode(p.b)}}
}

func round3(f float32) float32 { return float32(int(f*1000+0.5)) / 1000 }

// saveSession writes the session if it changed since it was last written.
func (pj *jumper) saveSession() {
	if len(pj.spaces) == 0 || pj.closing.Load() {
		return
	}
	b, err := json.MarshalIndent(pj.session(), "", " ")
	if err != nil || string(b) == pj.saved {
		return
	}
	path, err := sessionPath()
	if err == nil {
		err = writeFile(path, b)
	}
	if err != nil {
		log.Printf("puddle-jumper: saving the session: %v", err)
		return
	}
	pj.saved = string(b)
}

// writeFile replaces a file whole, making its directory if need be.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readSession reads the saved session; with none yet, PuddleJumper's.
func readSession() (*sessionFile, string, error) {
	path, err := sessionPath()
	if err != nil {
		return nil, "", err
	}
	b, err := os.ReadFile(path)
	from := ""
	switch {
	case errors.Is(err, fs.ErrNotExist):
		conf := puddleJumperConf()
		if conf == "" {
			return nil, "", nil
		}
		q, err := readQSettings(conf)
		if err != nil || q["session/state"] == "" {
			return nil, "", err
		}
		b, from = []byte(qString(q["session/state"])), conf
	case err != nil:
		return nil, "", err
	}
	var s sessionFile
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, "", fmt.Errorf("%s: %w", path, err)
	}
	if from != "" {
		// PuddleJumper's workspaces with nothing to restore here (only
		// Rex or remote desktops, or tmux sessions ended since) wait for
		// those.
		var keep []sessionSpace
		cur := s.Current
		running := runningTmux()
		for i, w := range s.Workspaces {
			if !hasLayouts(w) && len(w.Rex) == 0 && !slices.ContainsFunc(w.Tmux, func(st sessionTmux) bool { return st.Host == "" && running(st.name()) }) {
				if i < s.Current {
					cur--
				}
				continue
			}
			keep = append(keep, w)
		}
		s.Workspaces, s.Current = keep, max(0, min(cur, len(keep)-1))
	}
	return &s, from, nil
}

func hasLayouts(w sessionSpace) bool {
	for _, t := range w.Tabs {
		if t.Layout != nil {
			return true
		}
	}
	return false
}

// restoreSession reopens the saved session; it reports whether there was
// anything to.
func (pj *jumper) restoreSession() bool {
	s, from, err := readSession()
	if err != nil {
		log.Printf("puddle-jumper: reading the session: %v", err)
	}
	if s == nil || len(s.Workspaces) == 0 {
		return false
	}
	if from != "" {
		log.Printf("puddle-jumper: reopening PuddleJumper's workspaces from %s", from)
	}
	if pj.resumeAllowed() {
		// Helper files left from before go, and the rules are read afresh.
		clearResumeFiles()
		pj.resumeRules(true)
	}
	for _, ss := range s.Workspaces {
		w := &workspace{id: ss.ID, name: ss.Name, colour: ss.Colour, root: ss.Root}
		if w.id == "" {
			w.id = newUUID()
		}
		if w.name == "" {
			w.name = "Workspace"
		}
		for i, st := range ss.Tabs {
			if st.Layout == nil {
				if i < ss.CurrentTab {
					ss.CurrentTab--
				}
				continue
			}
			root := pj.restoreNode(*st.Layout)
			if root == nil {
				continue
			}
			t := &tab{id: pj.id("tab"), root: root, name: st.Title}
			ls := root.leaves()
			t.focus = ls[0]
			if a := st.Layout.Active; a != nil && *a >= 0 && *a < len(ls) {
				t.focus = ls[*a]
			}
			w.tabs = append(w.tabs, t)
		}
		hold := &shownHold{by: map[remoteSession]bool{}}
		for _, sr := range ss.Rex {
			if s := pj.restoreRex(w, sr); s != nil {
				hold.by[s] = true
			}
		}
		w.active = max(0, min(ss.CurrentTab, len(w.tabs)-1))
		if sh := ss.Shown; sh != nil && sh.RexWindow != "" {
			if i := slices.IndexFunc(w.tabs, func(t *tab) bool { return t.rexWindow == sh.RexWindow }); i >= 0 {
				w.active = i
			}
		}
		pj.spaces = append(pj.spaces, w)
		running := runningTmux()
		for _, st := range ss.Tmux {
			// This computer's, if still running; another's isn't
			// reached for at startup.
			if name := st.name(); st.Host == "" && running(name) {
				if err := pj.attachTmuxIn(w, "", name); err != nil {
					log.Printf("puddle-jumper: reattaching tmux %s: %v", name, err)
					continue
				}
				s := pj.tmux[len(pj.tmux)-1]
				hold.by[s] = true
				if sh := ss.Shown; sh != nil && sh.TmuxSession == name {
					hold.tmux, hold.window = name, sh.TmuxWindow
				}
			}
		}
		if len(hold.by) > 0 {
			w.hold = hold
		}
	}
	pj.cur = max(0, min(s.Current, len(pj.spaces)-1))
	return true
}

// restoreNode starts the terminals of a saved layout; a split whose side
// fails to start is just its other side. Splits of more than two panes
// (PuddleJumper's can be) nest.
func (pj *jumper) restoreNode(n sessionNode) *pane {
	switch len(n.Panes) {
	case 0:
		if n.URL != "" {
			return pj.newWebPane(n.URL)
		}
		dir := expandHome(n.Dir)
		if st, err := os.Stat(dir); dir != "" && (err != nil || !st.IsDir()) {
			dir = "" // gone since
		}
		if dir == "/" {
			// Saved by a build that left shells where the Finder (or a
			// launcher) started it, /: where a new one would start instead.
			dir = ""
		}
		p, err := pj.newPane(n.Profile, dir)
		if err != nil {
			log.Printf("puddle-jumper: reopening a pane: %v", err)
			return nil
		}
		pj.restoreResume(p, n.Resume)
		return p
	case 1:
		return pj.restoreNode(n.Panes[0])
	}
	first := n.Panes[0]
	rest := sessionNode{Split: n.Split, Panes: n.Panes[1:]}
	var total, a float64
	for i, s := range n.Sizes {
		if i < len(n.Panes) && s > 0 {
			total += s
			if i == 0 {
				a = s
			} else {
				rest.Sizes = append(rest.Sizes, s)
			}
		}
	}
	ratio := float32(1) / float32(len(n.Panes))
	if total > 0 && a > 0 && len(n.Sizes) == len(n.Panes) {
		ratio = float32(a / total)
	}
	pa, pb := pj.restoreNode(first), pj.restoreNode(rest)
	if pa == nil || pb == nil {
		if pa != nil {
			return pa
		}
		return pb
	}
	s := &pane{id: pj.id("split"), vertical: n.Split == "down", ratio: max(0.05, min(ratio, 0.95)), a: pa, b: pb}
	pa.parent, pb.parent = s, s
	return s
}

// newUUID is a random (version 4) UUID, as PuddleJumper names workspaces.
func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
