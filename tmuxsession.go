package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/ghostty"

	"github.com/undefinedopcode/puddle-jumper/tmux"
)

// A tmux session shown natively, as PuddleJumper's TmuxSession: each tmux
// window a tab, each pane a pane, laid out in exactly the cells tmux
// gives them.
//
// tmux owns the truth. Panes hold no process: their output comes through
// control mode, their keystrokes go back with send-keys. What the user
// does (new tab, split, close, switching tab or pane) becomes tmux
// commands, and the tabs change when tmux says they have; so it's all
// there next time, here or in any tmux client, and detaching or quitting
// leaves the programs running.

const (
	tmuxEarlyLimit = 1 << 20 // output kept for a pane not made yet
	tmuxSendChunk  = 128     // bytes a send-keys
)

type tmuxSession struct {
	pj      *jumper
	label   string   // how menus name it: "main", "host: main"
	argv    []string // the control-mode client
	host    string   // "" for this computer
	ws      *workspace
	profile string // its panes' profile (their font)
	ctl     *tmux.Client

	// The app's goroutine's.
	name          string
	sessionID     int
	windows       map[int]*tmuxWindow
	panes         map[int]*pane
	active        int // tmux's current window, as last reported
	selects       int // select-window commands out
	selected      int // the window the last selects
	attaching     bool
	answersStatus bool
	area          [2]float32 // the shown tab's room, in pixels
	cell          [2]float32 // a cell, in pixels
	cells         [2]int     // the client size last sent
	ended         bool
	detaching     bool
	owners        map[int]string // a pane's program that reported status (OSC 7501)
	foresee       *foreseen      // the client sized for a split on its way
	listing       bool           // adding the windows listed at attach
	probe         *pane          // a blank terminal, for the cell size

	// Shared with the client's reader goroutine.
	mu        sync.Mutex
	sources   map[int]*paneSource
	early     map[int][]byte
	restoring map[int]bool
}

// foreseen is a window's frames once a split on its way is made.
type foreseen struct {
	window int
	panes  int // the window's, before
	over   [2]float32
}

type tmuxWindow struct {
	tab    *tab
	name   string
	layout tmux.Layout
	active int // the pane tmux made active before its layout came, or -1
}

// attachTmux attaches to a session (creating it if it isn't there), its
// tabs going in the current workspace. host "" is this computer;
// otherwise ssh runs tmux there.
func (pj *jumper) attachTmux(host, name string) error {
	return pj.attachTmuxIn(pj.space(), host, name)
}

func (pj *jumper) attachTmuxIn(ws *workspace, host, name string) error {
	for _, s := range pj.tmux {
		if s.host == host && s.name == name && !s.ended {
			if t := s.tabOf(s.active); t != nil {
				pj.goToTab(t.id)
			}
			return nil
		}
	}
	argv := append(tmuxCommand(), "-u", "-C", "new-session", "-A", "-s", name)
	label := name
	if host != "" {
		argv = append([]string{"ssh", "-T", "-o", "BatchMode=yes", host, "--"}, shellQuote(argv)...)
		label = host + ": " + name
	}
	s := &tmuxSession{pj: pj, label: label, argv: argv, host: host, name: name, ws: ws,
		profile: pj.settings.DefaultProfile, sessionID: -1, active: -1, selected: -1, attaching: true,
		windows: map[int]*tmuxWindow{}, panes: map[int]*pane{}, owners: map[int]string{},
		sources: map[int]*paneSource{}, early: map[int][]byte{}, restoring: map[int]bool{}}
	s.cell = pj.cell
	ctl, err := tmux.Start(argv, s.event)
	if err != nil {
		return err
	}
	s.ctl = ctl
	pj.tmux = append(pj.tmux, s)
	return nil
}

// tmuxCommand is how tmux is run: $PUDDLEJUMPER_TMUX (a socket of its
// own, say), or plain tmux.
func tmuxCommand() []string {
	if c := strings.Fields(os.Getenv("PUDDLEJUMPER_TMUX")); len(c) > 0 {
		return c
	}
	return []string{"tmux"}
}

// shellQuote quotes argv for ssh's remote shell.
func shellQuote(argv []string) []string {
	out := make([]string, len(argv))
	for i, a := range argv {
		out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return out
}

// event takes the client's events on its reader goroutine: output goes
// straight to its pane; the rest to the app's goroutine.
func (s *tmuxSession) event(e tmux.Event) {
	if o, ok := e.(tmux.Output); ok {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.restoring[o.Pane] {
			return // in the capture on its way
		}
		if src := s.sources[o.Pane]; src != nil {
			src.feed(o.Data)
			return
		}
		if len(s.early[o.Pane]) < tmuxEarlyLimit {
			s.early[o.Pane] = append(s.early[o.Pane], o.Data...)
		}
		return
	}
	s.pj.post(func() { s.handle(e) })
}

// command sends a tmux command, its reply (if any) run on the app's
// goroutine.
func (s *tmuxSession) command(cmd string, reply tmux.Reply) {
	if reply == nil {
		s.ctl.Command(cmd, nil)
		return
	}
	s.ctl.Command(cmd, func(ok bool, lines []string) { s.pj.post(func() { reply(ok, lines) }) })
}

func (s *tmuxSession) handle(e tmux.Event) {
	if s.ended {
		return
	}
	switch e := e.(type) {
	case tmux.Ready:
		s.ready()
	case tmux.WindowAdd:
		if s.windows[e.Window] != nil {
			return
		}
		w := e.Window
		s.command("display-message -p -t "+tmux.Window(w)+" '#{window_layout} #{window_name}'", func(ok bool, lines []string) {
			if ok && len(lines) > 0 {
				layout, name, _ := strings.Cut(lines[0], " ")
				s.addWindow(w, layout, name, false)
			}
		})
	case tmux.LayoutChange:
		w := s.windows[e.Window]
		if w == nil {
			s.addWindow(e.Window, e.Layout, "", false)
			return
		}
		if l, err := tmux.ParseLayout(e.Layout); err == nil {
			w.layout = l
			s.applyLayout(e.Window)
		}
	case tmux.WindowClose:
		s.removeWindow(e.Window)
	case tmux.WindowRenamed:
		if w := s.windows[e.Window]; w != nil {
			w.name = e.Name
			w.tab.name = e.Name
		}
	case tmux.SessionWindowChanged:
		if s.sessionID >= 0 && e.Session != s.sessionID {
			return // another session's
		}
		s.active = e.Window
		if s.selects > 0 && e.Window != s.selected {
			return // on its way to the one selected since
		}
		s.activate(e.Window)
	case tmux.WindowPaneChanged:
		w, p := s.windows[e.Window], s.panes[e.Pane]
		if w != nil && p == nil {
			w.active = e.Pane // a new pane: its layout comes next
		}
		if w != nil && p != nil {
			s.focusPane(e.Pane)
		}
	case tmux.SessionChanged:
		s.sessionID, s.name = e.Session, e.Name
	case tmux.Pause:
		s.resync(e.Pane)
	case tmux.SubscriptionChanged:
		if e.Name != "pj-command" || e.Pane < 0 {
			return
		}
		// Away from the program that reported: it has ended.
		if owner, ok := s.owners[e.Pane]; ok && owner != e.Value {
			delete(s.owners, e.Pane)
			if p := s.panes[e.Pane]; p != nil {
				p.clearStatus()
			}
		}
	case tmux.Exited:
		s.end(e.Reason)
	}
}

var versionRE = regexp.MustCompile(`(\d+)\.(\d+)`)

func (s *tmuxSession) ready() {
	s.command("display-message -p '#{version}'", func(ok bool, lines []string) {
		if !ok || len(lines) == 0 {
			return
		}
		m := versionRE.FindStringSubmatch(lines[0])
		if m == nil {
			return
		}
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		at := func(a, b int) bool { return major > a || major == a && minor >= b }
		// tmux answers the program status query itself from 3.9.
		s.answersStatus = at(3, 9)
		if at(3, 2) {
			// Flow control: a pane we fall behind on is paused, and
			// resynced, rather than queued without limit.
			s.command("refresh-client -f pause-after=5", nil)
			// Each pane's program, so its status records can go with it.
			s.command("refresh-client -B 'pj-command:%*:#{pane_current_command}'", nil)
		}
	})
	s.restoreWindows()
}

func (s *tmuxSession) restoreWindows() {
	s.command("list-windows -F '#{window_id} #{window_active} #{window_layout} #{window_name}'", func(ok bool, lines []string) {
		if !ok {
			return
		}
		// The size once, for every window's frames, rather than as each
		// comes; before the captures, so the history fits.
		s.listing = true
		for _, line := range lines {
			f := strings.SplitN(line, " ", 4)
			if len(f) < 3 {
				continue
			}
			name := ""
			if len(f) == 4 {
				name = f[3]
			}
			s.addWindow(tmux.ParseID(f[0]), f[2], name, f[1] == "1")
		}
		s.listing = false
		s.sendClientSize()
		s.command("list-panes -s -F '#{pane_id} #{alternate_on} #{cursor_x} #{cursor_y} #{pane_height} #{pane_active}'", func(ok bool, lines []string) {
			listed := map[int]bool{}
			if ok {
				for _, line := range lines {
					f := strings.Fields(line)
					if len(f) < 5 {
						continue
					}
					id := tmux.ParseID(f[0])
					x, _ := strconv.Atoi(f[2])
					y, _ := strconv.Atoi(f[3])
					h, _ := strconv.Atoi(f[4])
					listed[id] = true
					s.restorePane(id, f[1] == "1", x, y, h)
					if len(f) > 5 && f[5] == "1" {
						s.focusPane(id) // each window's active pane, as tmux has it
					}
				}
			}
			// Anything still held that tmux didn't list will never get
			// a capture: let its output through.
			s.mu.Lock()
			for id := range s.restoring {
				if !listed[id] {
					delete(s.restoring, id)
				}
			}
			s.mu.Unlock()
			s.attaching = false
			s.ws.release(s)
		})
	})
}

// restorePane draws a pane's history and screen as they are now, from a
// capture: with colours (-e) and wrapped lines joined (-J) to rewrap at
// its width; a full-screen program's screen alone, on the alternate
// screen, with each line's blanks (-N), which hold its background.
func (s *tmuxSession) restorePane(id int, alternate bool, x, y, height int) {
	s.mu.Lock()
	s.restoring[id] = true
	s.mu.Unlock()
	cmd := "capture-pane -p -e -J -S - -t " + tmux.Pane(id)
	if alternate {
		cmd = "capture-pane -p -e -N -t " + tmux.Pane(id)
	}
	s.ctl.Command(cmd, func(ok bool, lines []string) {
		// On the reader goroutine: the capture goes in before any output
		// after it.
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.restoring, id)
		src := s.sources[id]
		if !ok || src == nil {
			return
		}
		var b []byte
		if alternate {
			b = append(b, "\x1b[?1049h\x1b[H\x1b[2J"...)
		}
		b = append(b, strings.Join(lines, "\r\n")...)
		b = append(b, cursorAt(x, y, height)...)
		src.feed(b)
	})
}

// cursorAt puts the cursor where tmux has it, after a capture of a pane
// height rows high: counted up from the capture's last line, which is
// the screen's last row. (Not from the top: the terminal may be a row or
// two taller than tmux's pane just then, and history fills it from the
// bottom.)
func cursorAt(x, y, height int) string {
	s := "\x1b[0m\r"
	if up := height - 1 - y; up > 0 { // CUU 0 would move one
		s += fmt.Sprintf("\x1b[%dA", up)
	}
	return s + fmt.Sprintf("\x1b[%dG", x+1)
}

// resync catches a paused pane up: continue, and redraw its screen from a
// capture (which has whatever arrives meanwhile).
func (s *tmuxSession) resync(id int) {
	s.command("refresh-client -A '"+tmux.Pane(id)+":continue'", nil)
	s.redraw(id)
}

// redraw draws a pane's screen afresh from a capture, its cursor where
// tmux has it; a full-screen program's on the alternate screen.
func (s *tmuxSession) redraw(id int) {
	s.command("display-message -p -t "+tmux.Pane(id)+" '#{cursor_x} #{cursor_y} #{alternate_on} #{pane_height}'", func(ok bool, lines []string) {
		if !ok || len(lines) == 0 {
			return
		}
		f := strings.Fields(lines[0])
		if len(f) < 4 {
			return
		}
		x, _ := strconv.Atoi(f[0])
		y, _ := strconv.Atoi(f[1])
		h, _ := strconv.Atoi(f[3])
		screen := "\x1b[?1049l"
		if f[2] == "1" {
			screen = "\x1b[?1049h"
		}
		s.ctl.Command("capture-pane -p -e -N -t "+tmux.Pane(id), func(ok bool, lines []string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if src := s.sources[id]; ok && src != nil {
				src.feed([]byte(screen + "\x1b[0m\x1b[H\x1b[2J" + strings.Join(lines, "\r\n") + cursorAt(x, y, h)))
			}
		})
	})
}

// addWindow makes a window's tab, or for one known already takes its
// name and whether it's current.
func (s *tmuxSession) addWindow(id int, layout, name string, active bool) {
	if id < 0 {
		return
	}
	if active {
		s.active = id
	}
	if w := s.windows[id]; w != nil {
		if name != "" && name != w.name {
			w.name, w.tab.name = name, name
		}
		if active {
			s.activate(id)
		}
		return
	}
	l, err := tmux.ParseLayout(layout)
	if err != nil {
		log.Printf("puddle-jumper: tmux window @%d: %v", id, err)
		return
	}
	if name == "" {
		name = "tmux"
	}
	t := &tab{id: s.pj.id("tab"), name: name, tmux: s, remote: s, window: id}
	s.windows[id] = &tmuxWindow{tab: t, name: name, layout: l, active: -1}
	s.applyLayout(id)
	s.ws.tabs = append(s.ws.tabs, t)
	if len(s.ws.tabs) == 1 {
		s.ws.active = 0
	}
	// tmux may have made it current before it was described here.
	if id == s.active {
		s.activate(id)
	}
	s.pj.tmuxWindowCame(s, t)
}

// activate shows the tab of tmux's current window; not while it's
// reattaching at startup (the tab saved as shown is).
func (s *tmuxSession) activate(id int) {
	t := s.tabOf(id)
	if t == nil || s.ws.held(s) {
		return
	}
	for i, o := range s.ws.tabs {
		if o != t {
			continue
		}
		if s.ws == s.pj.space() {
			s.pj.show(i)
		} else {
			s.ws.active = i
		}
	}
}

func (s *tmuxSession) tabOf(window int) *tab {
	if w := s.windows[window]; w != nil {
		return w.tab
	}
	return nil
}

// windowOf is a tab's tmux window, or -1.
func (s *tmuxSession) windowOf(t *tab) int {
	for id, w := range s.windows {
		if w.tab == t {
			return id
		}
	}
	return -1
}

// removeWindow takes a window's tab away (tmux closed it).
func (s *tmuxSession) removeWindow(id int) {
	w := s.windows[id]
	if w == nil {
		return
	}
	delete(s.windows, id)
	for _, p := range w.tab.root.leaves() {
		s.dropPane(p)
	}
	s.pj.dropTab(w.tab)
}

// applyLayout makes a window's panes as tmux lays them out: panes it no
// longer has go, new ones are made.
func (s *tmuxSession) applyLayout(id int) {
	w := s.windows[id]
	if w == nil {
		return
	}
	keep := map[int]bool{}
	for _, p := range w.layout.Panes() {
		keep[p] = true
	}
	if w.tab.root != nil {
		for _, p := range w.tab.root.leaves() {
			if !keep[p.tmuxPane] {
				s.dropPane(p)
			}
		}
	}
	if f := s.foresee; f != nil && f.window == id && len(w.layout.Panes()) != f.panes {
		s.foresee = nil // the split's come
	}
	focus := w.tab.focus
	w.tab.root = s.tree(w.layout, nil)
	s.resized(&w.layout)
	w.tab.layout = &w.layout
	if p := s.panes[w.active]; w.active >= 0 && p != nil {
		focus, w.active = p, -1 // tmux's choice (a split's new pane)
	}
	if focus == nil || w.tab.root.find(focus.id) == nil {
		focus = w.tab.root.leaves()[0]
	}
	if w.tab == s.pj.current() {
		s.pj.focus(w.tab, focus)
	} else {
		w.tab.focus = focus
	}
	// A new shape may need more room for the panes' frames.
	if !s.listing {
		s.sendClientSize()
	}
}

// focusPane makes a pane its tab's focus.
func (s *tmuxSession) focusPane(id int) {
	p := s.panes[id]
	if p == nil {
		return
	}
	for _, w := range s.windows {
		if w.tab.root == nil || w.tab.root.find(p.id) == nil {
			continue
		}
		if w.tab == s.pj.current() {
			s.pj.focus(w.tab, p)
		} else {
			w.tab.focus = p
		}
	}
}

// resized redraws the panes tmux has resized: programs redraw for tmux's
// cursor, which only matches if the screen is tmux's. (While attaching,
// the capture coming does it.)
func (s *tmuxSession) resized(l *tmux.Layout) {
	if !l.Leaf() {
		for i := range l.Kids {
			s.resized(&l.Kids[i])
		}
		return
	}
	p := s.panes[l.Pane]
	if p == nil {
		return
	}
	size := [2]int{l.Cols, l.Rows}
	if p.tmuxSize == size {
		return
	}
	known := p.tmuxSize != [2]int{}
	p.tmuxSize = size
	if !known && s.attaching {
		return
	}
	// Once the sizes settle (a drag resizes many times).
	p.tmuxGen++
	gen, id := p.tmuxGen, l.Pane
	time.AfterFunc(150*time.Millisecond, func() {
		s.pj.post(func() {
			if q := s.panes[id]; q == p && p.tmuxGen == gen && !s.ended {
				s.redraw(id)
			}
		})
	})
}

// tree is a layout as the app's binary splits (for walking the panes and
// moving between them; it's drawn from the layout itself).
func (s *tmuxSession) tree(l tmux.Layout, parent *pane) *pane {
	if l.Leaf() {
		p := s.paneFor(l.Pane, l.Cols, l.Rows)
		p.parent = parent
		return p
	}
	kids := l.Kids
	n := &pane{id: s.pj.id("split"), vertical: !l.Across, parent: parent}
	n.a = s.tree(kids[0], n)
	if len(kids) == 2 {
		n.b = s.tree(kids[1], n)
	} else {
		rest := l
		rest.Kids = kids[1:]
		n.b = s.tree(rest, n)
	}
	size := func(k tmux.Layout) float32 {
		if l.Across {
			return float32(k.Cols)
		}
		return float32(k.Rows)
	}
	n.ratio = size(kids[0]) / max(1, size(l))
	return n
}

// paneFor is the pane for a tmux pane, made if it's new.
func (s *tmuxSession) paneFor(id, cols, rows int) *pane {
	if p := s.panes[id]; p != nil {
		return p
	}
	src := &paneSource{s: s, id: id}
	src.cond = sync.NewCond(&src.mu)
	term, err := ghostty.Start(ghostty.Options{Source: src, NoReplies: true, Scrollback: s.pj.settings.Scrollback})
	if err != nil {
		log.Printf("puddle-jumper: tmux pane %%%d: %v", id, err)
	} else if cols > 0 && rows > 0 {
		// tmux's size from the start: output come before the pane was
		// made (a new shell's prompt, over ssh) is fed in at once, and
		// drawn at another size would reflow wrong (a right-hand prompt
		// wrapping, the cursor astray).
		cw, chh := s.cell[0], s.cell[1]
		if cw <= 0 {
			cw, chh = 8, 16
		}
		term.Resize(cols, rows, cw, chh)
	}
	p := &pane{id: s.pj.id("pane"), profile: s.profile, term: term, tmuxPane: id, inTmux: true, scrollback: s.pj.settings.Scrollback}
	s.panes[id] = p
	s.mu.Lock()
	s.sources[id] = src
	early := s.early[id]
	delete(s.early, id)
	if s.attaching {
		s.restoring[id] = true // its history comes from a capture, which has this
	} else if len(early) > 0 {
		src.feed(early)
	}
	s.mu.Unlock()
	return p
}

// dropPane closes a pane tmux no longer has.
func (s *tmuxSession) dropPane(p *pane) {
	s.mu.Lock()
	delete(s.sources, p.tmuxPane)
	delete(s.restoring, p.tmuxPane)
	s.mu.Unlock()
	delete(s.panes, p.tmuxPane)
	delete(s.owners, p.tmuxPane)
	if p.term != nil {
		p.term.Close()
	}
}

// sendInput types bytes into a pane: send-keys -H, so all the terminal
// sends (keys, pastes, mouse reports) arrives as it would from a pty.
func (s *tmuxSession) sendInput(id int, b []byte) {
	for len(b) > 0 {
		n := min(len(b), tmuxSendChunk)
		var cmd strings.Builder
		cmd.WriteString("send-keys -t " + tmux.Pane(id) + " -H")
		for _, c := range b[:n] {
			fmt.Fprintf(&cmd, " %02x", c)
		}
		s.ctl.Command(cmd.String(), nil)
		b = b[n:]
	}
}

// setArea takes the shown tab's room; the client size follows.
func (s *tmuxSession) setAreaSize(w, h float32) {
	if w <= 0 || h <= 0 || [2]float32{w, h} == s.area {
		return
	}
	s.area = [2]float32{w, h}
	s.sendClientSize()
}

// setCell takes the cell size its panes report.
func (s *tmuxSession) setCell(w, h float32) {
	if w <= 0 || h <= 0 || [2]float32{w, h} == s.cell {
		return
	}
	s.cell = [2]float32{w, h}
	s.sendClientSize()
}

// sendClientSize tells tmux how many cells fit: the room less what the
// panes' frames take in the window needing most (the size is every
// window's).
func (s *tmuxSession) sendClientSize() {
	if s.area[0] <= 0 || s.cell[0] <= 0 || s.ended {
		return
	}
	var over [2]float32
	for id, w := range s.windows {
		o := s.pj.tmuxOverflow(&w.layout)
		if f := s.foresee; f != nil && f.window == id {
			o = f.over // a split on its way
		}
		over = [2]float32{max(over[0], o[0]), max(over[1], o[1])}
	}
	if len(s.windows) == 0 {
		over = s.pj.tmuxChrome()
	}
	cells := [2]int{
		max(10, int((s.area[0]-over[0])/s.cell[0])),
		max(3, int((s.area[1]-over[1])/s.cell[1])),
	}
	if cells == s.cells {
		return
	}
	s.cells = cells
	s.command(fmt.Sprintf("refresh-client -C %dx%d", cells[0], cells[1]), nil)
}

// end is the client gone: its tabs go.
func (s *tmuxSession) end(reason string) {
	if s.ended {
		return
	}
	s.ended = true
	s.ws.release(s)
	for id := range s.windows {
		s.removeWindow(id)
	}
	if s.probe != nil && s.probe.term != nil {
		s.probe.term.Close()
	}
	for i, o := range s.pj.tmux {
		if o == s {
			s.pj.tmux = append(s.pj.tmux[:i], s.pj.tmux[i+1:]...)
			break
		}
	}
	if reason != "" && !s.detaching && reason != "detached" && !strings.HasPrefix(reason, "detached") {
		s.pj.reportErr(fmt.Errorf("tmux %s: %s", s.label, reason))
	}
}

func (s *tmuxSession) detach() {
	s.detaching = true
	s.ctl.Detach()
}

// What the user does to a tmux tab, carried out by tmux.

func (s *tmuxSession) newWindow() {
	s.command("new-window -c '#{pane_current_path}'", nil)
}

func (s *tmuxSession) split(p *pane, across bool) {
	// The client sized for the new pane's frame first, so the pane starts
	// at its size: resized just after it starts, a shell redraws its
	// prompt, leaving copies behind.
	// Until the split's layout comes: tmux reports the window's layout
	// again, as resized, before it (after the command's reply).
	for id, w := range s.windows {
		if w.tab.root != nil && w.tab.root.find(p.id) != nil {
			s.foresee = &foreseen{window: id, panes: len(w.layout.Panes()),
				over: s.pj.tmuxOverflowSplit(&w.layout, p.tmuxPane, across)}
			s.sendClientSize()
		}
	}
	dir := "-v"
	if across {
		dir = "-h"
	}
	f := s.foresee
	s.command("split-window "+dir+" -t "+tmux.Pane(p.tmuxPane)+" -c '#{pane_current_path}'", func(ok bool, _ []string) {
		if !ok && s.foresee == f { // no split coming
			s.foresee = nil
			s.sendClientSize()
		}
	})
}

func (s *tmuxSession) killPane(p *pane) { s.command("kill-pane -t "+tmux.Pane(p.tmuxPane), nil) }

func (s *tmuxSession) killWindow(t *tab) {
	if w := s.windowOf(t); w >= 0 {
		s.command("kill-window -t "+tmux.Window(w), nil)
	}
}

func (s *tmuxSession) renameWindow(t *tab, name string) {
	if w := s.windowOf(t); w >= 0 {
		s.command("rename-window -t "+tmux.Window(w)+" "+tmux.Quote(name), nil)
	}
}

func (s *tmuxSession) splitMoved(*tab, *pane) {} // tmux's dividers are its own (tmuxDragEvent)

func (s *tmuxSession) selectPane(p *pane) {
	s.command("select-pane -t "+tmux.Pane(p.tmuxPane), nil)
}

// selectWindow makes a tab's window tmux's current one. While attaching,
// tmux's current window is to be shown, not changed; and a tab shown
// because tmux switched to it needs no select.
func (s *tmuxSession) selectWindow(t *tab) {
	w := s.windowOf(t)
	if w < 0 || s.attaching || (w == s.active && s.selects == 0) {
		return
	}
	s.selects++
	s.selected = w
	s.command("select-window -t "+tmux.Window(w), func(bool, []string) {
		if s.selects--; s.selects > 0 {
			return
		}
		// Reports held back meanwhile: follow tmux's current window again.
		s.command("display-message -p '#{window_id}'", func(ok bool, lines []string) {
			if !ok || len(lines) == 0 || s.selects > 0 {
				return
			}
			s.active = tmux.ParseID(lines[0])
			s.activate(s.active)
		})
	})
}

// statusReported: a program in a pane said what it's doing; which one,
// so its going ends what it said.
func (s *tmuxSession) statusReported(p *pane) {
	id := p.tmuxPane
	s.command("display-message -p -t "+tmux.Pane(id)+" '#{pane_current_command}'", func(ok bool, lines []string) {
		if ok && len(lines) > 0 {
			s.owners[id] = lines[0]
		}
	})
}

// paneSource is a tmux pane as a terminal's program: output fed from
// control mode, input sent back as send-keys.
type paneSource struct {
	s      *tmuxSession
	id     int
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	closed bool
}

func (p *paneSource) feed(b []byte) {
	p.mu.Lock()
	if !p.closed {
		p.buf = append(p.buf, b...)
		p.cond.Signal()
	}
	p.mu.Unlock()
}

func (p *paneSource) Read(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.buf) == 0 && !p.closed {
		p.cond.Wait()
	}
	if len(p.buf) == 0 {
		return 0, io.EOF
	}
	n := copy(b, p.buf)
	p.buf = p.buf[n:]
	if len(p.buf) == 0 {
		p.buf = nil
	}
	return n, nil
}

func (p *paneSource) Write(b []byte) (int, error) {
	p.s.sendInput(p.id, append([]byte(nil), b...))
	return len(b), nil
}

// Resize does nothing: tmux sizes panes (from the client size).
func (p *paneSource) Resize(cols, rows, width, height int) error { return nil }

func (p *paneSource) Close() error {
	p.mu.Lock()
	p.closed = true
	p.cond.Broadcast()
	p.mu.Unlock()
	return nil
}

// probePane is a pane of nothing, in the session's panes' profile, whose
// terminal tells the cell size before any pane is drawn.
func (s *tmuxSession) probePane() *pane {
	if s.probe == nil {
		src := &paneSource{s: s, id: -1}
		src.cond = sync.NewCond(&src.mu)
		term, _ := ghostty.Start(ghostty.Options{Source: src, NoReplies: true})
		s.probe = &pane{id: "tmux.probe", profile: s.profile, term: term}
	}
	return s.probe
}

// tmuxSessions lists this computer's tmux sessions, for the menu; nil if
// there's no server (or no tmux).
func tmuxSessions() []string {
	out, err := runQuiet(append(tmuxCommand(), "list-sessions", "-F", "#{session_name}"), 2*time.Second)
	if err != nil {
		return nil
	}
	var names []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			names = append(names, l)
		}
	}
	return names
}

// runQuiet runs a command for its output, giving up after timeout.
func runQuiet(argv []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
	return string(out), err
}

// tmuxPaneChrome is what a pane's frame takes round its cells: the card's
// border and padding, the title strip, and the terminal's padding (as
// paneView and terminal draw them), plus half a pixel so rounding can't
// lose a cell.
func (pj *jumper) tmuxChrome() [2]float32 {
	pad := pj.settings.Padding
	return [2]float32{2*1 + 2*4 + 2*(pad+2) + 0.5, 2*1 + 30 + 4 + 2*(pad*0.75) + 0.5}
}

// tmuxOverflow is what a layout's frames take past its cells (tmux counts
// the separators, drawn a cell wide): every pane's frame across a row of
// panes side by side, the most of a stack's.
func (pj *jumper) tmuxOverflow(l *tmux.Layout) [2]float32 {
	if l.Leaf() {
		return pj.tmuxChrome()
	}
	var o [2]float32
	for i := range l.Kids {
		k := pj.tmuxOverflow(&l.Kids[i])
		if l.Across {
			o = [2]float32{o[0] + k[0], max(o[1], k[1])}
		} else {
			o = [2]float32{max(o[0], k[0]), o[1] + k[1]}
		}
	}
	return o
}

// tmuxOverflowSplit is tmuxOverflow once pane is split, across (side by
// side) or not.
func (pj *jumper) tmuxOverflowSplit(l *tmux.Layout, pane int, across bool) [2]float32 {
	if l.Leaf() {
		c := pj.tmuxChrome()
		switch {
		case l.Pane != pane:
			return c
		case across:
			return [2]float32{2 * c[0], c[1]}
		default:
			return [2]float32{c[0], 2 * c[1]}
		}
	}
	var o [2]float32
	for i := range l.Kids {
		k := pj.tmuxOverflowSplit(&l.Kids[i], pane, across)
		if l.Across {
			o = [2]float32{o[0] + k[0], max(o[1], k[1])}
		} else {
			o = [2]float32{max(o[0], k[0]), o[1] + k[1]}
		}
	}
	return o
}

// tmuxView draws a tmux tab's layout: each pane exactly its cells and
// frame, a cell between them, in the room the area reports.
func (pj *jumper) tmuxView(tb *tab) *zp.El {
	s := tb.tmux
	ch := pj.tmuxChrome()
	// A part's size: its cells, its panes' frames and the dividers.
	var natural func(l *tmux.Layout) [2]float32
	natural = func(l *tmux.Layout) [2]float32 {
		if l.Leaf() {
			return [2]float32{float32(l.Cols)*s.cell[0] + ch[0], float32(l.Rows)*s.cell[1] + ch[1]}
		}
		var n [2]float32
		for i := range l.Kids {
			k := natural(&l.Kids[i])
			if l.Across {
				n = [2]float32{n[0] + k[0], max(n[1], k[1])}
			} else {
				n = [2]float32{max(n[0], k[0]), n[1] + k[1]}
			}
		}
		if l.Across {
			n[0] += float32(len(l.Kids)-1) * s.cell[0]
		} else {
			n[1] += float32(len(l.Kids)-1) * s.cell[1]
		}
		return n
	}
	// Each part drawn at size: a part beside a taller one (more frames
	// down it) stretches to match, the room going below its terminal's
	// cells, which stay tmux's; likewise across. The last part of a row or
	// stack takes what's left along it. tmux's separators are a cell: the
	// dividers are drawn the pane gap, as local panes' are, the rest of the
	// cell going to the part before.
	gap := [2]float32{min(pj.settings.PaneGap, s.cell[0]), min(pj.settings.PaneGap, s.cell[1])}
	var lay func(l *tmux.Layout, size [2]float32) *zp.El
	lay = func(l *tmux.Layout, size [2]float32) *zp.El {
		if l.Leaf() {
			p := s.panes[l.Pane]
			if p == nil {
				return zp.Col()
			}
			n := natural(l)
			p.tmuxExtra = [2]float32{max(0, size[0]-n[0]), max(0, size[1]-n[1])}
			return pj.paneView(tb, p).Grow(0).Shrink(0).W(zp.Px(size[0])).H(zp.Px(size[1]))
		}
		var kids []*zp.El
		left := size
		if l.Across {
			left[0] -= natural(l)[0]
		} else {
			left[1] -= natural(l)[1]
		}
		for i := range l.Kids {
			if i > 0 {
				kids = append(kids, pj.tmuxDivider(tb, &l.Kids[i-1], l.Across, gap))
			}
			k := natural(&l.Kids[i])
			if l.Across {
				k[1] = size[1]
			} else {
				k[0] = size[0]
			}
			if i < len(l.Kids)-1 {
				if l.Across {
					k[0] += s.cell[0] - gap[0]
				} else {
					k[1] += s.cell[1] - gap[1]
				}
			}
			if i == len(l.Kids)-1 {
				if l.Across {
					k[0] += max(0, left[0])
				} else {
					k[1] += max(0, left[1])
				}
			}
			kids = append(kids, lay(&l.Kids[i], k))
		}
		if l.Across {
			return zp.Row(kids...).Align(zp.Start).Shrink(0)
		}
		return zp.Col(kids...).Align(zp.Start).Shrink(0)
	}
	var content *zp.El
	switch {
	case tb.layout != nil && s.cell[0] > 0:
		content = lay(tb.layout, natural(tb.layout))
	case tb.root != nil:
		// The cell size isn't known until a terminal in the panes' font is
		// drawn: a blank one meanwhile, so it reports it. (Not the panes:
		// drawn at a size not tmux's, they'd lose what was restored to
		// them.)
		content = pj.terminal(s.probePane()).ID(tb.id + ".probe").Grow(1)
	default:
		content = zp.Col()
	}
	// The glow's room inside the clip: the panes go to the area's edges.
	return zp.Col(content).ID(tb.id + ".area").ReportSize().Grow(1).MinW(zp.Px(0)).MinH(zp.Px(0)).Clip().
		Padding(pj.glowPad())
}

// tmuxDivider is the cell between two of a layout's parts: dragged, it
// resizes the part before it.
func (pj *jumper) tmuxDivider(tb *tab, before *tmux.Layout, across bool, gap [2]float32) *zp.El {
	ct := pj.ct
	id := fmt.Sprintf("%s.tdiv.%d", tb.id, edgePane(before, across))
	d := zp.Col().ID(id).Draggable().Self(zp.Stretch).Shrink(0).Radius(2).
		Transition(ct.Transition / 2).Hover(func(st *zp.Style) { st.Background = ct.Border })
	if across {
		return d.W(zp.Px(gap[0])).Cursor(zp.CursorResizeCol)
	}
	return d.H(zp.Px(gap[1])).Cursor(zp.CursorResizeRow)
}

// edgePane is a pane as wide (across) or as tall as a layout's part, next
// to the divider after it: resizing it resizes the part. (tmux never puts
// a part across in one across.)
func edgePane(l *tmux.Layout, across bool) int {
	for !l.Leaf() {
		if l.Across == across {
			l = &l.Kids[len(l.Kids)-1]
		} else {
			l = &l.Kids[0]
		}
	}
	return l.Pane
}

// tmuxDrag is a divider being dragged.
type tmuxDrag struct {
	session *tmuxSession
	pane    int
	across  bool
	base    int // the part's cells when the drag started
	cells   int // asked for
	gen     int
}

// tmuxDragEvent resizes a pane as its divider is dragged: once the drag
// pauses, and when it ends (each resize comes back as a layout, which
// would fight a drag sent every pixel); it reports whether ev was one.
func (pj *jumper) tmuxDragEvent(ev zp.Event) bool {
	e, ok := ev.(zp.Drag)
	if !ok {
		return false
	}
	tabID, rest, found := strings.Cut(e.ID, ".tdiv.")
	if !found {
		return false
	}
	w, i := pj.tabOf(tabID)
	if w == nil || w.tabs[i].tmux == nil {
		return true
	}
	s := w.tabs[i].tmux
	pane, err := strconv.Atoi(rest)
	if err != nil || s.panes[pane] == nil {
		return true
	}
	d := pj.dragging
	if e.Phase == zp.DragStart || d == nil || d.session != s || d.pane != pane {
		p := s.panes[pane]
		across := s.dividerAcross(w.tabs[i], pane)
		base := p.tmuxSize[1]
		if across {
			base = p.tmuxSize[0]
		}
		d = &tmuxDrag{session: s, pane: pane, across: across, base: base, cells: base}
		pj.dragging = d
	}
	px, cell := e.DY, s.cell[1]
	if d.across {
		px, cell = e.DX, s.cell[0]
	}
	if cell <= 0 {
		return true
	}
	d.cells = max(1, d.base+int(math.Round(float64(px/cell))))
	d.gen++
	if e.Phase == zp.DragEnd {
		pj.dragging = nil
		s.resizePane(d)
		return true
	}
	gen := d.gen
	time.AfterFunc(150*time.Millisecond, func() {
		pj.post(func() {
			if pj.dragging == d && d.gen == gen {
				s.resizePane(d)
			}
		})
	})
	return true
}

// dividerAcross is whether a pane's divider in a tab's layout is between
// parts side by side.
func (s *tmuxSession) dividerAcross(t *tab, pane int) bool {
	var find func(l *tmux.Layout) (bool, bool)
	find = func(l *tmux.Layout) (bool, bool) {
		for i := range l.Kids {
			if i < len(l.Kids)-1 && edgePane(&l.Kids[i], l.Across) == pane {
				return l.Across, true
			}
			if a, ok := find(&l.Kids[i]); ok {
				return a, true
			}
		}
		return false, false
	}
	if t.layout == nil {
		return false
	}
	a, _ := find(t.layout)
	return a
}

func (s *tmuxSession) resizePane(d *tmuxDrag) {
	size := [2]int{0, d.cells}
	flag := " -y "
	if d.across {
		size, flag = [2]int{d.cells, 0}, " -x "
	}
	if p := s.panes[d.pane]; p == nil || (d.across && p.tmuxSize[0] == size[0]) || (!d.across && p.tmuxSize[1] == size[1]) {
		return
	}
	s.command("resize-pane -t "+tmux.Pane(d.pane)+flag+strconv.Itoa(d.cells), nil)
}

// closeTmuxTab closes a tmux tab: kills its window, unless it's the
// session's last, which would end the session: that asks first, offering
// to detach instead (the default).
func (pj *jumper) closeTmuxTab(t *tab) {
	s := t.tmux
	if len(s.windows) > 1 {
		s.killWindow(t)
		return
	}
	pj.tmuxClosing = t
}

// tmuxCloseBox asks before closing a session's last window.
func (pj *jumper) tmuxCloseBox() *zp.El {
	m := zp.Message{Title: "Close the tmux session?", Buttons: []zp.MessageButton{
		{ID: "tmuxclose.cancel", Label: "Cancel"},
		{ID: "tmuxclose.kill", Label: "End Session", Kind: zp.ButtonDanger},
		{ID: "tmuxclose.detach", Label: "Detach", Default: true},
	}}
	if t := pj.tmuxClosing; t != nil {
		m.Text = fmt.Sprintf("This is the last window of tmux session %s: closing it ends the session, "+
			"and the programs in it. Detach to leave it running for next time.", t.tmux.label)
	}
	return zp.MessageBox(pj.theme, "tmuxclose.box", pj.tmuxClosing != nil, m)
}

func (pj *jumper) tmuxCloseEvent(ev zp.Event) bool {
	e, ok := ev.(zp.Click)
	if !ok || pj.tmuxClosing == nil || !strings.HasPrefix(e.ID, "tmuxclose.") {
		return false
	}
	t := pj.tmuxClosing
	pj.tmuxClosing = nil
	switch e.ID {
	case "tmuxclose.kill":
		t.tmux.killWindow(t)
	case "tmuxclose.detach":
		t.tmux.detach()
	}
	pj.refocus()
	return true
}

// dropTab takes away a tab whose terminals are gone already (tmux closed
// its window, or the session went). The window stays, even with no tabs.
func (pj *jumper) dropTab(t *tab) {
	w, i := pj.tabOf(t.id)
	if w == nil {
		return
	}
	pj.withdraw(t)
	for _, o := range w.tabs {
		if o.notes.home == t {
			o.notes.home = nil
		}
	}
	if pj.tmuxClosing == t {
		pj.tmuxClosing = nil
	}
	if pj.renaming != nil && pj.renaming.tab == t {
		pj.renaming = nil
	}
	w.tabs = slices.Delete(w.tabs, i, i+1)
	if w.active > i || w.active >= len(w.tabs) {
		w.active = max(0, w.active-1)
	}
	if w == pj.space() && len(w.tabs) > 0 {
		pj.show(w.active)
	}
}

func (p *pane) clearStatus() { p.status = nil }
