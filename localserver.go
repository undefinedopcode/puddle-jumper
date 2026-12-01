package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/undefinedopcode/atlantis/pkg/client"
	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// This computer's Rex server: atlantis, or Rex's own. PuddleJumper's Qt
// app only connects to one; this one can start it, as `atlantis server
// start --json` (or `rex server start --json`) does: the server runs
// detached, with only its socket, and its sessions outlive the app, as
// tmux's do.
//
//   - Connecting to it with none running asks to start one (or starts it,
//     or doesn't, as Settings › Servers says).
//   - It can be started with the app.
//   - Settings › Servers shows whether it's running, with Start, Stop and
//     Show Log. A server the app didn't start is stopped only once asked.

// localServer is what's known of this computer's server.
type localServer struct {
	checked, checking bool
	running           bool
	socket            string
	pid               int
	server, version   string // as server.status says
	starting          bool
	stopping          bool
	err               string // the last start's or stop's failure
	ours              int    // the pid of the server the app started
	log               string // its log, as start said
	confirmStop       bool
}

// startAsk is a session waiting for an answer: start a server for it?
type startAsk struct {
	s   *rexSession
	err error // why it couldn't connect
}

// localKind is which server: as set, else the one installed (atlantis's
// first).
func (pj *jumper) localKind() string {
	switch k := pj.settings.LocalServer; k {
	case "atlantis", "rex":
		return k
	}
	if _, err := findServer("atlantis", ""); err != nil {
		if _, err := findServer("rex", ""); err == nil {
			return "rex"
		}
	}
	return "atlantis"
}

// findServer is the server's program: the path set, else on PATH, else
// where installs put it (an app started from the desktop may not have
// the shell's PATH).
func findServer(kind, set string) (string, error) {
	if set = strings.TrimSpace(set); set != "" {
		p := expandHome(set)
		if st, err := os.Stat(p); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			return "", fmt.Errorf("%s isn't a program", set)
		}
		return p, nil
	}
	if p, err := exec.LookPath(kind); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	for _, d := range []string{filepath.Join(home, "go", "bin"), filepath.Join(home, ".local", "bin"), "/usr/local/bin", "/usr/bin"} {
		p := filepath.Join(d, kind)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s isn't installed (not on PATH): set its program in Settings › Servers", kind)
}

// localSock is the socket this computer's server listens on.
func (pj *jumper) localSock() string {
	if s := strings.TrimSpace(pj.settings.LocalSocket); s != "" {
		return expandHome(s)
	}
	if pj.localKind() == "rex" {
		return rex.LocalSockets()[1]
	}
	return rex.LocalSockets()[0]
}

// serverArgs are a server command's: the socket, for atlantis, if it isn't
// its own default.
func (pj *jumper) serverArgs(kind string, args ...string) []string {
	if args[1] == "start" {
		args = append(args, strings.Fields(pj.settings.LocalFlags)...)
	}
	if kind == "atlantis" && strings.TrimSpace(pj.settings.LocalSocket) != "" {
		flag := "--socket"
		if args[1] != "start" {
			flag = "--server"
		}
		args = append(args, flag, pj.localSock())
	}
	return args
}

// checkLocal asks the socket's server how it is.
func (pj *jumper) checkLocal() {
	if pj.local.checking {
		return
	}
	pj.local.checking = true
	sock := pj.localSock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		st := localServer{socket: sock}
		if c, err := rex.Dial(ctx, socketEP(sock), rex.Options{Name: "puddle-jumper-status"}); err == nil {
			st.running = true
			if r, err := c.Call(ctx, "server.status", nil); err == nil {
				f, _ := r["pid"].(float64)
				st.pid = int(f)
				st.server, _ = r["server"].(string)
				st.version, _ = r["version"].(string)
			}
			c.Close()
		}
		pj.post(func() {
			l := &pj.local
			l.checking, l.checked = false, true
			l.running, l.socket, l.pid, l.server, l.version = st.running, st.socket, st.pid, st.server, st.version
		})
	}()
}

// startLocal starts this computer's server (if none is running), then
// tells then (if set) how it went.
func (pj *jumper) startLocal(then func(error)) {
	l := &pj.local
	kind := pj.localKind()
	bin, err := findServer(kind, pj.settings.LocalServerPath)
	if err != nil {
		l.err = err.Error()
		if then != nil {
			then(err)
		}
		return
	}
	l.starting, l.err = true, ""
	args := pj.serverArgs(kind, "server", "start", "--json")
	go func() {
		out, err := runServerCmd(bin, args, 30*time.Second)
		var r struct {
			Already bool   `json:"already_running"`
			Pid     int    `json:"pid"`
			Socket  string `json:"socket"`
			Log     string `json:"log"`
		}
		if err == nil {
			// The last line that's JSON: a warning may come first.
			lines := strings.Split(strings.TrimSpace(out), "\n")
			if json.Unmarshal([]byte(lines[len(lines)-1]), &r) != nil && json.Unmarshal([]byte(out), &r) != nil {
				err = fmt.Errorf("%s server start said: %s", kind, clip(strings.TrimSpace(out), 400))
			}
		}
		pj.post(func() {
			l.starting = false
			if err != nil {
				l.err = err.Error()
			} else {
				if !r.Already {
					l.ours = r.Pid
				}
				if r.Log != "" {
					l.log = r.Log
				}
				pj.showStatus(map[bool]string{true: "The server on this computer was running already", false: "Started " + kind + " on this computer"}[r.Already], 6*time.Second)
			}
			pj.checkLocal()
			if then != nil {
				then(err)
			}
		})
	}()
}

// stopLocal stops this computer's server: its programs end (its sessions
// are saved for the next start, as it's set up). One the app didn't start
// is stopped only once asked.
func (pj *jumper) stopLocal(asked bool) {
	l := &pj.local
	if !asked && (l.ours == 0 || l.ours != l.pid) {
		l.confirmStop = true
		return
	}
	kind := pj.localKind()
	bin, err := findServer(kind, pj.settings.LocalServerPath)
	if err != nil {
		l.err = err.Error()
		return
	}
	l.stopping, l.err = true, ""
	args := pj.serverArgs(kind, "server", "stop")
	go func() {
		_, err := runServerCmd(bin, args, 30*time.Second)
		pj.post(func() {
			l.stopping = false
			if err != nil {
				l.err = err.Error()
			} else {
				l.ours = 0
				pj.showStatus("Stopped the server on this computer", 6*time.Second)
			}
			pj.checkLocal()
		})
	}()
}

// runServerCmd runs a server command: its output, or what it said went
// wrong (atlantis prints the end of its log when a start fails).
func runServerCmd(bin string, args []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	// The server it starts may keep what it was given; don't wait on it.
	cmd.WaitDelay = 2 * time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("%s %s: %s", filepath.Base(bin), strings.Join(args[:2], " "), clip(msg, 2000))
	}
	return out.String(), nil
}

// localLog is the server's log, as start said, else where atlantis keeps
// it.
func (pj *jumper) localLog() string {
	if pj.local.log != "" {
		return pj.local.log
	}
	if pj.localKind() != "atlantis" {
		return ""
	}
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "atlantis", "server.log")
}

// notRunning reports whether a dial failed for want of a server: no
// socket, or no one at it.
func notRunning(err error) bool {
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	m := err.Error()
	return strings.Contains(m, "no such file or directory") || strings.Contains(m, "connection refused")
}

// offerStart is a session's first connection failing for want of this
// computer's server: start one, as set; it reports whether it took the
// failure.
func (pj *jumper) offerStart(s *rexSession, err error) bool {
	if s.startTried || !notRunning(err) {
		return false
	}
	ep, perr := rex.ParseAddress(s.addr)
	if perr != nil || ep.Socket == "" {
		return false
	}
	ours := ep.Socket == pj.localSock()
	for _, sock := range rex.LocalSockets() {
		ours = ours || ep.Socket == sock
	}
	if !ours {
		return false
	}
	switch pj.settings.StartLocal {
	case "off":
		return false
	case "auto":
		s.startTried = true
		pj.startFor(s, err)
	default:
		if pj.askStart != nil {
			return false
		}
		s.startTried = true
		pj.askStart = &startAsk{s: s, err: err}
	}
	return true
}

// startFor starts the server for a session, then connects it.
func (pj *jumper) startFor(s *rexSession, cause error) {
	s.connecting = true
	pj.startLocal(func(err error) {
		if s.ended {
			return
		}
		s.connecting = false
		if err != nil {
			s.end("couldn't start the server on this computer: " + err.Error())
			return
		}
		s.reconnect()
	})
}

// startAskView is the question.
func (pj *jumper) startAskView() *zp.El {
	kind := pj.localKind()
	m := zp.Message{Title: "No Rex Server Is Running Here", Buttons: []zp.MessageButton{
		{ID: "startask.cancel", Label: "Cancel"},
		{ID: "startask.ok", Label: "Start " + kind, Kind: zp.ButtonPrimary, Default: true},
	}}
	if a := pj.askStart; a != nil {
		m.Text = "Start " + kind + " on this computer? It runs on its own, so its sessions outlive PuddleJumper, as tmux's do. Settings › Servers can start it without asking."
		m.Detail = pj.localSock()
	}
	return zp.MessageBox(pj.theme, "startask", pj.askStart != nil, m)
}

// stopAskView asks before stopping a server the app didn't start.
func (pj *jumper) stopAskView() *zp.El {
	m := zp.Message{Title: "Stop the Server?", Buttons: []zp.MessageButton{
		{ID: "stopask.cancel", Label: "Cancel", Default: true},
		{ID: "stopask.ok", Label: "Stop It", Kind: zp.ButtonDanger},
	}}
	if pj.local.confirmStop {
		m.Text = "PuddleJumper didn't start the server on this computer. Stopping it ends the programs in its sessions, in every app attached to it; it keeps the sessions for its next start if it's set up to."
		m.Detail = pj.localSock()
	}
	return zp.MessageBox(pj.theme, "stopask", pj.local.confirmStop, m)
}

// localEvent handles the questions and Settings › Servers' local server.
func (pj *jumper) localEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.Click:
		switch e.ID {
		case "startask", "startask.cancel":
			if a := pj.askStart; a != nil {
				pj.askStart = nil
				a.s.end(a.err.Error())
			}
		case "startask.ok":
			if a := pj.askStart; a != nil {
				pj.askStart = nil
				pj.startFor(a.s, a.err)
			}
		case "stopask", "stopask.cancel":
			pj.local.confirmStop = false
		case "stopask.ok":
			pj.local.confirmStop = false
			pj.stopLocal(true)
		case "set.local.start":
			pj.startLocal(nil)
		case "set.local.stop":
			pj.stopLocal(false)
		case "set.local.refresh":
			pj.checkLocal()
		case "set.local.log":
			if p := pj.localLog(); p != "" {
				if _, err := os.Stat(p); err != nil {
					pj.local.err = p + " isn't there (yet)"
				} else if openBrowser((&url.URL{Scheme: "file", Path: p}).String()) != nil {
					pj.local.err = "this computer has no app to open " + p
				}
			}
		default:
			return false
		}
		if strings.HasPrefix(e.ID, "startask") || strings.HasPrefix(e.ID, "stopask") {
			pj.refocus()
		}
		return true
	case zp.Selected:
		switch e.ID {
		case "set.local.kind":
			pj.change(func(s *Settings) { s.LocalServer = e.Value })
			pj.checkLocal()
		case "set.local.when":
			pj.change(func(s *Settings) { s.StartLocal = e.Value })
		default:
			return false
		}
		return true
	case zp.Toggled:
		if e.ID != "set.local.launch" {
			return false
		}
		pj.change(func(s *Settings) { s.StartAtLaunch = e.On })
		return true
	case zp.TextChanged:
		switch e.ID {
		case "set.local.path":
			pj.change(func(s *Settings) { s.LocalServerPath = e.Text })
		case "set.local.socket":
			pj.change(func(s *Settings) { s.LocalSocket = e.Text })
		case "set.local.flags":
			pj.change(func(s *Settings) { s.LocalFlags = e.Text })
		default:
			return false
		}
		return true
	case zp.Submit:
		if e.ID == "set.local.socket" || e.ID == "set.local.path" {
			pj.checkLocal()
			return true
		}
	}
	return false
}

// localSection is Settings › Servers' This Computer's Server.
func (pj *jumper) localSection() *zp.El {
	t := pj.theme
	s := pj.file
	l := &pj.local
	kind := pj.localKind()
	status := "Checking…"
	switch {
	case l.starting:
		status = "Starting " + kind + "…"
	case l.stopping:
		status = "Stopping…"
	case !l.checked:
	case l.running:
		name := l.server
		if name == "" {
			name = "A server"
		}
		status = strings.TrimSpace(name + " " + l.version)
		if l.pid > 0 {
			status += fmt.Sprintf(" is running (pid %d)", l.pid)
		} else {
			status += " is running"
		}
		if l.ours != 0 && l.ours == l.pid {
			status += ", started by PuddleJumper"
		}
	default:
		status = "No server is running"
	}
	line := zp.Text(status)
	if l.starting || l.stopping || !l.checked {
		line = zp.Row(zp.Spinner(t, 14, ""), line).Gap(8).Align(zp.Center)
	}
	head := zp.Col(line, zp.Text(l.socket).Size(t.FontSize-1).Fg(t.TextDim).Mono().Ellipsis().MinW(zp.Px(0))).Gap(2).Grow(1).MinW(zp.Px(0))
	busy := l.starting || l.stopping
	rows := []*zp.El{
		zp.Row(head,
			zp.IconButton(t, "set.local.refresh", lucide("rotate-cw")).Tooltip("Check again"),
			disable(zp.Button(t, "set.local.log", "Show Log"), pj.localLog() == ""),
			disable(zp.Button(t, "set.local.stop", "Stop"), busy || !l.running),
			disable(zp.PrimaryButton(t, "set.local.start", "Start"), busy || (l.checked && l.running)),
		).Gap(6).Align(zp.Center).Padding(6, 0),
	}
	if l.err != "" {
		rows = append(rows, zp.Col(zp.Text(l.err).Mono().Size(t.FontSize-1).Wrap()).Padding(8, 10).
			Radius(t.ControlRadius).Bg(t.Window.Mix(zp.Hex("#000000"), 0.2)).Border(1, t.Danger))
	}
	kinds := []zp.Option{{Value: "", Label: "Whichever is installed", Detail: kind}, {Value: "atlantis", Label: "atlantis"}, {Value: "rex", Label: "Rex"}}
	when := []zp.Option{{Value: "", Label: "Ask"}, {Value: "auto", Label: "Start it"}, {Value: "off", Label: "Do nothing"}}
	rows = append(rows,
		pj.field("Server", "Which one to start.", zp.Select(t, "set.local.kind", kinds, s.LocalServer).W(zp.Px(240))),
		pj.field("Program", "Empty: found on PATH.", zp.TextInput(t, "set.local.path", s.LocalServerPath).Placeholder(kind).W(zp.Px(240))),
		pj.field("Socket", "atlantis's --socket. Empty: its own.", zp.TextInput(t, "set.local.socket", s.LocalSocket).Placeholder(rex.LocalSockets()[0]).W(zp.Px(240))),
		pj.field("Server flags", "Given to server start: the server's own, such as --listen=:7681.", zp.TextInput(t, "set.local.flags", s.LocalFlags).W(zp.Px(240))),
		pj.field("Connecting with none running", "", zp.Select(t, "set.local.when", when, s.StartLocal).W(zp.Px(240))),
		pj.field("Start it with PuddleJumper", "Its sessions outlive the app either way.", zp.Switch(t, "set.local.launch", "", s.StartAtLaunch)),
	)
	return pj.section("This Computer's Server", rows...)
}

// socketEP is a socket's endpoint.
func socketEP(sock string) client.Endpoint {
	ep, _ := rex.ParseAddress(sock)
	ep.Socket = sock
	return ep
}
