package main

// An ssh:// server's login, in the app. atlantis's client runs the system
// ssh, so the user's keys, agent and ~/.ssh/config apply; with no terminal
// to ask on, ssh's questions (a key's passphrase, a password, a host key to
// accept, a Duo passcode) come through SSH_ASKPASS: this program, run by
// ssh with the question as its argument and PUDDLEJUMPER_ASKPASS set, hands
// it to the running app over a socket of the app's own and prints the
// answer. Only ssh's own runs have those set, not the panes' shells.
//
// What ssh says meanwhile (the host's banner, "Pushed a login request to
// your device") is shown in the New Rex Tab dialog while it connects,
// beside a question, or else as a status line.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

const askpassEnv = "PUDDLEJUMPER_ASKPASS"

type askpassRequest struct {
	Prompt string `json:"prompt"`
	Kind   string `json:"kind,omitempty"` // SSH_ASKPASS_PROMPT: "", "confirm" or "none"
}

type askpassReply struct {
	OK     bool   `json:"ok"`
	Answer string `json:"answer,omitempty"`
}

// runAskpass is main's when ssh runs this program as SSH_ASKPASS: the
// question goes to the app at sock; its answer is printed (a confirmation
// is the exit status). 1: cancelled, or no app to ask.
func runAskpass(sock string) int {
	return askpass(sock, askpassRequest{Prompt: strings.Join(os.Args[1:], " "), Kind: os.Getenv("SSH_ASKPASS_PROMPT")}, os.Stdout)
}

func askpass(sock string, req askpassRequest, out io.Writer) int {
	c, err := net.Dial("unix", sock)
	if err != nil {
		fmt.Fprintln(os.Stderr, "puddle-jumper askpass:", err)
		return 1
	}
	defer c.Close()
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return 1
	}
	var r askpassReply
	if err := json.NewDecoder(c).Decode(&r); err != nil || !r.OK {
		return 1
	}
	if req.Kind == "" {
		fmt.Fprintln(out, r.Answer)
	}
	return 0
}

// sshAsk is one of ssh's questions, waiting for the user.
type sshAsk struct {
	prompt, kind string
	answer       string // typed so far
	reply        chan askpassReply
}

// yesNo: a question answered yes or no (a host key to accept).
func (a *sshAsk) yesNo() bool { return strings.Contains(a.prompt, "(yes/no") }

type sshNote struct {
	host, text string
	at         time.Time
}

// sshLogins is the app's side: the socket, the questions waiting (the
// first shown), what ssh said lately.
type sshLogins struct {
	once  sync.Once
	env   []string // SSH_ASKPASS and the rest; nil if the socket failed
	asks  []*sshAsk
	notes []sshNote
}

// sshLoginFor is an ssh:// server's: where ssh's messages go, and its
// environment for asking.
func (pj *jumper) sshLoginFor(addr string) (io.Writer, []string) {
	pj.ssh.once.Do(func() { pj.ssh.env = pj.startAskpass() })
	return &sshNoteWriter{pj: pj, host: hostOfAddress(addr)}, pj.ssh.env
}

// startAskpass listens for this program's askpass runs.
func (pj *jumper) startAskpass() []string {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("puddle-jumper: ssh logins can't ask: %v", err)
		return nil
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "puddlejumper")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Printf("puddle-jumper: ssh logins can't ask: %v", err)
		return nil
	}
	sock := filepath.Join(dir, fmt.Sprintf("askpass-%d.sock", os.Getpid()))
	os.Remove(sock) // an earlier run's, with this pid
	l, err := net.Listen("unix", sock)
	if err != nil {
		log.Printf("puddle-jumper: ssh logins can't ask: %v", err)
		return nil
	}
	os.Chmod(sock, 0o600)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go pj.serveAskpass(c)
		}
	}()
	// force: ask here even when started from a terminal, whose prompts
	// nobody would see.
	return []string{"SSH_ASKPASS=" + exe, "SSH_ASKPASS_REQUIRE=force", askpassEnv + "=" + sock}
}

// serveAskpass hands one question to the app and its answer back. The
// question goes when ssh ends the helper (as it does a "none" one, a
// notice, when it's done).
func (pj *jumper) serveAskpass(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	var req askpassRequest
	line, err := r.ReadBytes('\n')
	if err != nil || json.Unmarshal(line, &req) != nil {
		return
	}
	a := &sshAsk{prompt: strings.TrimSpace(req.Prompt), kind: req.Kind, reply: make(chan askpassReply, 1)}
	gone := make(chan struct{})
	go func() {
		io.Copy(io.Discard, r)
		close(gone)
	}()
	pj.post(func() {
		pj.ssh.asks = append(pj.ssh.asks, a)
		if len(pj.ssh.asks) == 1 {
			pj.focusTo = "sshask.field"
		}
	})
	select {
	case rep := <-a.reply:
		json.NewEncoder(c).Encode(rep)
	case <-gone:
		pj.post(func() { pj.dropAsk(a) })
	}
}

// answerAsk answers the question shown.
func (pj *jumper) answerAsk(rep askpassReply) {
	if len(pj.ssh.asks) == 0 {
		return
	}
	a := pj.ssh.asks[0]
	a.reply <- rep
	pj.dropAsk(a)
}

func (pj *jumper) dropAsk(a *sshAsk) {
	for i, x := range pj.ssh.asks {
		if x == a {
			pj.ssh.asks = append(pj.ssh.asks[:i], pj.ssh.asks[i+1:]...)
			break
		}
	}
	if len(pj.ssh.asks) > 0 {
		pj.focusTo = "sshask.field"
	} else if pj.rexConnect == nil {
		pj.refocus()
	}
}

// sshNoteWriter takes ssh's messages, a line at a time.
type sshNoteWriter struct {
	pj      *jumper
	host    string
	mu      sync.Mutex
	partial string
}

func (w *sshNoteWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.partial += string(p)
	for {
		line, rest, ok := strings.Cut(w.partial, "\n")
		if !ok {
			break
		}
		w.partial = rest
		if line = strings.TrimSpace(line); line != "" {
			host := w.host
			w.pj.post(func() { w.pj.sshNoted(host, line) })
		}
	}
	return len(p), nil
}

// sshNoted keeps a line ssh said, and shows it where it'll be seen.
func (pj *jumper) sshNoted(host, text string) {
	pj.ssh.notes = append(pj.ssh.notes, sshNote{host: host, text: text, at: time.Now()})
	if n := len(pj.ssh.notes); n > 20 {
		pj.ssh.notes = pj.ssh.notes[n-20:]
	}
	d := pj.rexConnect
	if len(pj.ssh.asks) == 0 && (d == nil || d.stage != "connecting" || hostOfAddress(d.addr) != host) {
		pj.showStatus(host+": "+text, 8*time.Second)
	}
}

// sshNotesSince are the lines ssh said since t (about host, or any: "").
func (pj *jumper) sshNotesSince(t time.Time, host string) []string {
	var out []string
	for _, n := range pj.ssh.notes {
		if n.at.After(t) && (host == "" || n.host == host) {
			out = append(out, n.text)
		}
	}
	if len(out) > 6 {
		out = out[len(out)-6:]
	}
	return out
}

// sshAskView is the question shown, over the rest.
func (pj *jumper) sshAskView() *zp.El {
	t := pj.theme
	if len(pj.ssh.asks) == 0 {
		return zp.Modal(t, "sshask", false, zp.Col())
	}
	a := pj.ssh.asks[0]
	note := func(s string) *zp.El { return zp.Text(s).Size(t.FontSize - 1).Fg(t.TextDim).Wrap() }
	rows := []*zp.El{zp.Text("SSH Login").Bold().Size(t.FontSize + 2)}
	for _, n := range pj.sshNotesSince(time.Now().Add(-time.Minute), "") {
		rows = append(rows, note(n))
	}
	rows = append(rows, zp.Text(a.prompt).Wrap())
	cancel := zp.Button(t, "sshask.cancel", "Cancel")
	var ok *zp.El
	switch {
	case a.kind == "none": // a notice (touch your security key): ssh ends it
		ok = zp.PrimaryButton(t, "sshask.ok", "Hide")
		cancel = nil
	case a.kind == "confirm":
		ok = zp.PrimaryButton(t, "sshask.ok", "Allow")
	case a.yesNo():
		ok = zp.PrimaryButton(t, "sshask.yes", "Connect")
		rows = append(rows, note("Connect only if you know this is the host's key."))
	default:
		rows = append(rows, zp.TextInput(t, "sshask.field", a.answer).Masked().W(zp.Px(360)))
		ok = zp.PrimaryButton(t, "sshask.ok", "OK")
	}
	buttons := []*zp.El{zp.Spacer()}
	if cancel != nil {
		buttons = append(buttons, cancel)
	}
	rows = append(rows, zp.Row(append(buttons, ok)...).Gap(8).Margin(6, 0, 0, 0))
	if n := len(pj.ssh.asks); n > 1 {
		rows = append(rows, note(fmt.Sprintf("%d more questions from ssh after this one.", n-1)))
	}
	return zp.Modal(t, "sshask", true, zp.Col(rows...).Gap(12).W(zp.Px(460)))
}

// sshAskEvent handles the question's events.
func (pj *jumper) sshAskEvent(ev zp.Event) bool {
	if len(pj.ssh.asks) == 0 {
		return false
	}
	a := pj.ssh.asks[0]
	switch e := ev.(type) {
	case zp.TextChanged:
		if e.ID != "sshask.field" {
			return false
		}
		a.answer = e.Text
	case zp.Submit:
		if e.ID != "sshask.field" {
			return false
		}
		pj.answerAsk(askpassReply{OK: true, Answer: a.answer})
	case zp.Click:
		switch e.ID {
		case "sshask.ok":
			pj.answerAsk(askpassReply{OK: true, Answer: a.answer})
		case "sshask.yes":
			pj.answerAsk(askpassReply{OK: true, Answer: "yes"})
		case "sshask", "sshask.cancel":
			pj.answerAsk(askpassReply{OK: false})
		default:
			return false
		}
	default:
		return false
	}
	return true
}
