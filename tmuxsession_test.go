package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/ghostty"

	"github.com/undefinedopcode/puddle-jumper/tmux"
)

// tmuxServer starts a tmux server of the test's own (its own socket, no
// config), with a session "t" of two windows, the first split; the app
// is pointed at it.
func tmuxServer(t *testing.T) func(args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	sock := fmt.Sprintf("pjapp%d", os.Getpid())
	base := []string{"tmux", "-L", sock, "-f", "/dev/null"}
	run := func(args ...string) string {
		out, err := exec.Command(base[0], append(base[1:], args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Setenv("PUDDLEJUMPER_TMUX", strings.Join(base, " "))
	run("new-session", "-d", "-s", "t", "-n", "one", "-x", "80", "-y", "24", "sh")
	t.Cleanup(func() { exec.Command(base[0], append(base[1:], "kill-server")...).Run() })
	run("split-window", "-h", "-t", "t:one", "sh")
	run("new-window", "-t", "t:", "-n", "two", "sh")
	run("select-window", "-t", "t:one")
	return run
}

// pump runs what the tmux client posts until ok, or fails.
func pump(t *testing.T, pj *jumper, what string, ok func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !ok() {
		select {
		case f := <-pj.posts:
			f()
		case <-time.After(20 * time.Millisecond): // tmux changed without a word
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestTmuxSession(t *testing.T) {
	run := tmuxServer(t)
	pj := testJumper(t)
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachTmux("", "t"); err != nil {
		t.Fatal(err)
	}
	s := pj.tmux[0]
	t.Cleanup(func() { s.ctl.Detach() })

	// Each window a tab, tmux's current one shown; the split's panes.
	pump(t, pj, "the windows", func() bool { return len(w.tabs) == 2 && !s.attaching })
	one := w.tabs[0]
	if one.name != "one" || w.tabs[1].name != "two" || w.active != 0 {
		t.Fatalf("tabs %q %q, active %d", one.name, w.tabs[1].name, w.active)
	}
	ps := one.root.leaves()
	if len(ps) != 2 || one.root.vertical || !ps[0].inTmux {
		t.Fatalf("panes %d, vertical %v", len(ps), one.root.vertical)
	}
	if r := one.root.ratio; r < 0.45 || r > 0.55 {
		t.Fatalf("ratio %v", r)
	}
	// Focus is tmux's active pane (the split's second).
	if active := run("display-message", "-p", "-t", "t:one", "#{pane_id}"); tmux.Pane(one.focus.tmuxPane) != active {
		t.Fatalf("focus %s, tmux's active %s", tmux.Pane(one.focus.tmuxPane), active)
	}

	// The client is sized from the room shown and the cell, less the
	// frames of the widest window (two side by side).
	s.setCell(10, 20)
	s.setAreaSize(1000, 600)
	over := pj.tmuxOverflow(&s.windows[s.windowOf(one)].layout)
	want := fmt.Sprintf("%dx%d", int((1000-over[0])/10), int((600-over[1])/20))
	pump(t, pj, "the client size "+want, func() bool {
		return run("display-message", "-p", "-t", "t", "#{window_width}x#{window_height}") == want
	})

	// Typing goes in with send-keys; output comes back to the pane.
	got := func(p *pane, text string) func() bool {
		return func() bool { return strings.Contains(paneText(p), text) }
	}
	s.sendInput(ps[0].tmuxPane, []byte("echo hel''lo-tmux\r"))
	pump(t, pj, "the echo", got(ps[0], "hello-tmux"))

	// Splitting asks tmux; the pane comes from its layout.
	// The client is sized for the new pane's frame before it's made: the
	// frames foreseen are the ones the layout then has.
	win := s.windows[s.windowOf(one)]
	foreseen := pj.tmuxOverflowSplit(&win.layout, ps[0].tmuxPane, false)
	pj.focus(one, ps[0]) // the left pane, as clicked
	pj.split(true)
	pump(t, pj, "the split", func() bool { return len(one.root.leaves()) == 3 })
	// Focus follows tmux to the new pane.
	pump(t, pj, "focus on the new pane", func() bool {
		return one.focus != nil && tmux.Pane(one.focus.tmuxPane) == run("display-message", "-p", "-t", "t:one", "#{pane_id}") &&
			one.focus != ps[0]
	})
	if got := pj.tmuxOverflow(&win.layout); got != foreseen {
		t.Fatalf("frames foreseen %v, then %v", foreseen, got)
	}
	// The right pane, beside two frames down, is stretched to match; its
	// cells stay tmux's.
	pj.theme = &zp.DarkTheme
	pj.ct = pj.chrome()
	pj.tmuxView(one)
	if x := ps[1].tmuxExtra; x[0] != 0 || x[1] < pj.tmuxChrome()[1]-s.cell[1]-1 {
		t.Fatalf("right pane's extra %v", x)
	}
	// The dividers are the pane gap, as local panes': the rest of tmux's
	// separator cell goes to the pane before, inside its frame.
	g := pj.settings.PaneGap
	if x := ps[0].tmuxExtra; x != [2]float32{s.cell[0] - min(g, s.cell[0]), s.cell[1] - min(g, s.cell[1])} {
		t.Fatalf("top left pane's extra %v, gap %v", x, g)
	}

	// Dragging the divider right of the left column five cells' worth
	// widens it by five, once the drag ends.
	width := func() int {
		n, _ := strconv.Atoi(run("display-message", "-p", "-t", tmux.Pane(ps[0].tmuxPane), "#{pane_width}"))
		return n
	}
	pump(t, pj, "the panes sized", func() bool { return ps[0].tmuxSize[0] == width() && width() > 0 })
	before := width()
	div := fmt.Sprintf("%s.tdiv.%d", one.id, ps[0].tmuxPane)
	pj.tmuxDragEvent(zp.Drag{ID: div, Phase: zp.DragStart})
	pj.tmuxDragEvent(zp.Drag{ID: div, Phase: zp.DragMove, DX: 22})
	pj.tmuxDragEvent(zp.Drag{ID: div, Phase: zp.DragEnd, DX: 48})
	pump(t, pj, "the resize", func() bool { return width() == before+5 })

	// Another client's new window is a new tab; renamed, the tab follows.
	run("new-window", "-d", "-t", "t:", "-n", "three", "sh")
	pump(t, pj, "the new window", func() bool { return len(w.tabs) == 3 })
	run("rename-window", "-t", "t:three", "renamed")
	pump(t, pj, "the rename", func() bool { return w.tabs[2].name == "renamed" })

	// Showing a tab selects its window; tmux selecting one shows its tab.
	pj.show(1)
	pump(t, pj, "select-window", func() bool { return run("display-message", "-p", "-t", "t", "#{window_name}") == "two" })
	run("select-window", "-t", "t:renamed")
	pump(t, pj, "the tab shown", func() bool { return w.active == 2 })

	// Closing a tab kills its window.
	pj.closeTab(w.tabs[2])
	pump(t, pj, "the window gone", func() bool { return len(w.tabs) == 2 })

	// Saved as the attachment, not as tabs.
	ss := pj.session().Workspaces[0]
	if len(ss.Tabs) != 0 || len(ss.Tmux) != 1 || ss.Tmux[0].name() != "t" {
		t.Fatalf("saved %+v", ss)
	}

	// The last window asks first; detaching leaves it running.
	pj.closeTab(w.tabs[0])
	pj.closeTab(w.tabs[0])
	pump(t, pj, "killing the second last", func() bool { return len(w.tabs) == 1 })
	pj.closeTab(w.tabs[0])
	if pj.tmuxClosing == nil {
		t.Fatal("closing the last window didn't ask")
	}
	pj.tmuxCloseEvent(clickOn("tmuxclose.detach"))
	pump(t, pj, "the detach", func() bool { return len(w.tabs) == 0 && len(pj.tmux) == 0 })
	if n := run("list-windows", "-t", "t", "-F", "x"); n != "x" {
		t.Fatalf("windows left %q", n)
	}
}

func TestTmuxOverflow(t *testing.T) {
	pj := testJumper(t)
	l, err := tmux.ParseLayout("b25d,80x24,0,0{40x24,0,0,1,39x24,41,0[39x12,41,0,2,39x11,41,13,3]}")
	if err != nil {
		t.Fatal(err)
	}
	c := pj.tmuxChrome()
	o := pj.tmuxOverflow(&l)
	if o[0] != 2*c[0] || o[1] != 2*c[1] {
		t.Fatalf("overflow %v, chrome %v", o, c)
	}
}

func paneText(p *pane) string {
	if p.term == nil {
		return ""
	}
	return p.term.Text()
}

func clickOn(id string) zp.Click { return zp.Click{ID: id} }

// A pane restored into a terminal taller than tmux's pane: history fills
// it from the bottom, and the cursor goes where tmux has it counted from
// there (it used to land a row or more above).
func TestTmuxCursorAfterCapture(t *testing.T) {
	src := &paneSource{}
	src.cond = sync.NewCond(&src.mu)
	term, err := ghostty.Start(ghostty.Options{Source: src, NoReplies: true})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Resize(40, 12, 8, 16)
	var lines []string
	for i := range 20 {
		lines = append(lines, fmt.Sprint("history ", i))
	}
	lines = append(lines, "top", "sh$ ")
	for range 8 {
		lines = append(lines, "")
	}
	// tmux's pane: 10 rows, the cursor after the prompt on its second.
	src.feed([]byte(strings.Join(lines, "\r\n") + cursorAt(4, 1, 10)))
	deadline := time.Now().Add(3 * time.Second)
	var sc zp.TermScreen
	for {
		term.Update(&sc)
		if sc.Cursor.X == 4 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The screen's last 10 rows are tmux's: its row 1 is our row 3.
	if sc.Cursor.X != 4 || sc.Cursor.Y != 3 {
		t.Fatalf("cursor at %d,%d, want 4,3", sc.Cursor.X, sc.Cursor.Y)
	}
}
