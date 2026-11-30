package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
	"golang.org/x/sys/unix"
)

// Asking before quitting, or closing a workspace, while programs run in
// its terminals (PuddleJumper's "confirm close with running processes").

// running is a program running in a pane: what it is, and where.
type running struct {
	program string // "" if unknown
	where   string // the tab's title
}

func (r running) String() string {
	p := r.program
	if p == "" {
		p = "a program"
	}
	if r.where != "" {
		p += " (" + r.where + ")"
	}
	return p
}

// busyOf reports the program in a pane's foreground, if it isn't the
// shell at its prompt. (A variable, for tests.)
var busyOf = func(p *pane) (string, bool) {
	if p.term == nil {
		return "", false
	}
	shell, fg := p.term.Pid(), p.term.ForegroundPid()
	if shell <= 0 || fg <= 0 {
		return "", false
	}
	ref := shell // a shell that isn't its own group leader is still at its prompt
	if g, err := unix.Getpgid(shell); err == nil && g > 0 {
		ref = g
	}
	if fg == ref {
		return "", false
	}
	b, _ := os.ReadFile("/proc/" + strconv.Itoa(fg) + "/comm")
	return strings.TrimSpace(string(b)), true
}

// runningIn lists the programs running in workspaces' panes.
func runningIn(ws ...*workspace) []running {
	var out []running
	for _, w := range ws {
		for _, t := range w.tabs {
			for _, p := range t.root.leaves() {
				if prog, ok := busyOf(p); ok {
					out = append(out, running{program: prog, where: tabTitle(t)})
				}
			}
		}
	}
	return out
}

func listOf(rs []running) string {
	var lines []string
	for _, r := range rs {
		lines = append(lines, r.String())
	}
	return strings.Join(lines, "\n")
}

// quit closes the window, first asking if programs are running.
func (pj *jumper) quit() {
	if pj.settings.ConfirmClose {
		if rs := runningIn(pj.spaces...); len(rs) > 0 {
			pj.quitting = rs
			return
		}
	}
	pj.saveSettings()
	pj.win.Close()
}

// quitBox asks before quitting with programs running.
func (pj *jumper) quitBox() *zp.El {
	m := zp.Message{Title: "Quit PuddleJumper?", Buttons: []zp.MessageButton{
		{ID: "quit.cancel", Label: "Cancel", Default: true}, // the safe default
		{ID: "quit.ok", Label: "Quit Anyway", Kind: zp.ButtonDanger},
	}}
	switch rs := pj.quitting; {
	case len(rs) == 1:
		m.Text = fmt.Sprintf("A program is still running in one terminal: quitting will terminate %s. Any unsaved work will be lost.", rs[0])
	case len(rs) > 1:
		m.Text = fmt.Sprintf("Programs are still running in %d terminals. Quitting will terminate them, and any unsaved work will be lost.", len(rs))
		m.Detail = listOf(rs)
	}
	return zp.MessageBox(pj.theme, "quit.box", pj.quitting != nil, m)
}

// quitEvent handles the quit box's events.
func (pj *jumper) quitEvent(ev zp.Event) bool {
	e, ok := ev.(zp.Click)
	if !ok || pj.quitting == nil {
		return false
	}
	switch e.ID {
	case "quit.ok":
		pj.quitting = nil
		pj.saveSettings()
		pj.win.Close()
	case "quit.cancel", "quit.box":
		pj.quitting = nil
		pj.refocus()
	default:
		return false
	}
	return true
}
