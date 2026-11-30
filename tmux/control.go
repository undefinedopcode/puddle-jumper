// Package tmux is a tmux control-mode client (tmux -C), as PuddleJumper's
// TmuxControl: the protocol, with no idea of tabs or panes (the app maps
// those).
//
// tmux speaks a line protocol on stdout: replies to commands, framed by
// %begin and %end or %error, and notifications (%output, %layout-change,
// %window-add …) between them. Commands go to its stdin, one a line,
// answered in order, so replies are matched to them with a queue.
package tmux

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// Reply receives a command's answer: whether tmux took it, and the lines
// it printed (or its error).
type Reply func(ok bool, lines []string)

// Event is one of the notifications below, or Ready or Exited.
type Event interface{ isEvent() }

type (
	// Ready: the client is attached (tmux finished its startup command).
	Ready struct{}
	// Exited: the client is gone (detached, the session ended, the
	// connection lost); Reason may be empty.
	Exited struct{ Reason string }
	// Output is a pane's output.
	Output struct {
		Pane int
		Data []byte
	}
	WindowAdd     struct{ Window int }
	WindowClose   struct{ Window int }
	WindowRenamed struct {
		Window int
		Name   string
	}
	LayoutChange struct {
		Window int
		Layout string
	}
	// SessionWindowChanged: a session's current window changed (any
	// session's: tmux tells every control client).
	SessionWindowChanged struct{ Session, Window int }
	WindowPaneChanged    struct{ Window, Pane int }
	// SessionChanged: the session this client is attached to.
	SessionChanged struct {
		Session int
		Name    string
	}
	// SubscriptionChanged: a format subscribed to with refresh-client -B
	// changed, for Pane (-1: not a pane's).
	SubscriptionChanged struct {
		Name  string
		Pane  int
		Value string
	}
	// Pause: flow control dropped Pane's output; it waits for continue.
	Pause struct{ Pane int }
)

func (Ready) isEvent()                {}
func (Exited) isEvent()               {}
func (Output) isEvent()               {}
func (WindowAdd) isEvent()            {}
func (WindowClose) isEvent()          {}
func (WindowRenamed) isEvent()        {}
func (LayoutChange) isEvent()         {}
func (SessionWindowChanged) isEvent() {}
func (WindowPaneChanged) isEvent()    {}
func (SessionChanged) isEvent()       {}
func (SubscriptionChanged) isEvent()  {}
func (Pause) isEvent()                {}

// Client is a running control-mode client.
type Client struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	handle func(Event)

	mu      sync.Mutex
	pending []Reply
	closed  bool // stdin closed, or the client gone

	// Read by the reader goroutine only.
	ready      bool
	exitReason string
	stderr     bytes.Buffer
}

// Start runs a control-mode client (argv: e.g. tmux -C new-session -A -s
// main, or the same behind ssh). handle gets every event, in order, on
// the client's reader goroutine, which waits for it: it should be quick,
// and must not wait on the Client's replies. Replies run there too.
func Start(argv []string, handle func(Event)) (*Client, error) {
	if len(argv) == 0 {
		return nil, errors.New("tmux: no command")
	}
	c := &Client{handle: handle}
	c.cmd = exec.Command(argv[0], argv[1:]...)
	// Its own session: a ^C to the app's terminal mustn't reach it, nor a
	// tmux server it starts.
	c.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.cmd.Stderr = &c.stderr
	var err error
	if c.stdin, err = c.cmd.StdinPipe(); err != nil {
		return nil, err
	}
	out, err := c.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.cmd.Start(); err != nil {
		return nil, fmt.Errorf("running %s: %w", argv[0], err)
	}
	go c.read(out)
	return c, nil
}

// Command sends a tmux command; reply, if not nil, gets its answer.
func (c *Client) Command(cmd string, reply Reply) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		if reply != nil {
			reply(false, nil)
		}
		return
	}
	// Queued and written together, so the queue is in the order tmux
	// reads them.
	c.pending = append(c.pending, reply)
	_, err := io.WriteString(c.stdin, strings.ReplaceAll(cmd, "\n", " ")+"\n")
	c.mu.Unlock()
	if err != nil {
		log.Printf("tmux: writing a command: %v", err)
	}
}

// Detach leaves the session running and ends this client.
func (c *Client) Detach() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	io.WriteString(c.stdin, "detach-client\n")
	c.stdin.Close()
	c.closed = true
}

func (c *Client) read(out io.Reader) {
	r := bufio.NewReaderSize(out, 64<<10)
	var (
		inBlock bool
		ours    bool
		number  string
		lines   []string
	)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
			switch {
			case inBlock:
				// A block ends with %end or %error with its number;
				// anything else, even a line starting with %, is data.
				if bytes.HasPrefix(line, []byte("%end ")) || bytes.HasPrefix(line, []byte("%error ")) {
					if f := fields(string(line), 4); len(f) >= 3 && f[2] == number {
						inBlock = false
						c.finish(ours, !bytes.HasPrefix(line, []byte("%error ")), lines)
						lines = nil
						continue
					}
				}
				lines = append(lines, string(line))
			case bytes.HasPrefix(line, []byte("%begin ")):
				// %begin <time> <number> <flags>: flags bit 1 is a command
				// this client sent (not the one it started with).
				f := fields(string(line), 4)
				inBlock, lines = true, nil
				number = field(f, 2)
				flags, _ := strconv.Atoi(field(f, 3))
				ours = flags&1 != 0
			case len(line) > 0 && line[0] == '%':
				c.notify(line)
			}
		}
		if err != nil {
			break
		}
	}
	waitErr := c.cmd.Wait()
	c.mu.Lock()
	c.closed = true
	pending := c.pending
	c.pending = nil
	c.mu.Unlock()
	for _, reply := range pending { // never to be answered
		if reply != nil {
			reply(false, nil)
		}
	}
	reason := c.exitReason
	if reason == "" {
		reason = strings.TrimSpace(c.stderr.String())
	}
	if reason == "" && waitErr != nil {
		reason = waitErr.Error()
	}
	c.handle(Exited{Reason: reason})
}

func (c *Client) finish(ours, ok bool, lines []string) {
	if !ours {
		// The startup command's reply: attached.
		if !c.ready {
			c.ready = true
			c.handle(Ready{})
		}
		return
	}
	c.mu.Lock()
	var reply Reply
	if len(c.pending) > 0 {
		reply = c.pending[0]
		c.pending = c.pending[1:]
	}
	c.mu.Unlock()
	if reply != nil {
		reply(ok, lines)
	}
}

func (c *Client) notify(line []byte) {
	name, _, _ := bytes.Cut(line, []byte(" "))
	s := string(line)
	switch string(name) {
	case "%output":
		// %output %<pane> <escaped data>
		rest := line[len(name):]
		rest = bytes.TrimPrefix(rest, []byte(" "))
		id, data, _ := bytes.Cut(rest, []byte(" "))
		c.handle(Output{Pane: parseID(string(id)), Data: Unescape(data)})
	case "%extended-output":
		// %extended-output %<pane> <age> … : <escaped data>
		if i := bytes.Index(line, []byte(" : ")); i > 0 {
			c.handle(Output{Pane: parseID(field(fields(s, 3), 1)), Data: Unescape(line[i+3:])})
		}
	case "%layout-change":
		if f := fields(s, 5); len(f) >= 3 {
			c.handle(LayoutChange{Window: parseID(f[1]), Layout: f[2]})
		}
	case "%window-add":
		c.handle(WindowAdd{Window: parseID(field(fields(s, 2), 1))})
	case "%window-close", "%unlinked-window-close":
		c.handle(WindowClose{Window: parseID(field(fields(s, 2), 1))})
	case "%window-renamed":
		if f := fields(s, 3); len(f) == 3 {
			c.handle(WindowRenamed{Window: parseID(f[1]), Name: f[2]})
		}
	case "%session-window-changed":
		f := fields(s, 3)
		c.handle(SessionWindowChanged{Session: parseID(field(f, 1)), Window: parseID(field(f, 2))})
	case "%window-pane-changed":
		f := fields(s, 3)
		c.handle(WindowPaneChanged{Window: parseID(field(f, 1)), Pane: parseID(field(f, 2))})
	case "%session-changed":
		if f := fields(s, 3); len(f) == 3 {
			c.handle(SessionChanged{Session: parseID(f[1]), Name: f[2]})
		}
	case "%subscription-changed":
		// %subscription-changed name $session @window index %pane … : value
		if head, value, ok := strings.Cut(s, " : "); ok {
			f := strings.Split(head, " ")
			pane := -1
			if p := field(f, 5); strings.HasPrefix(p, "%") {
				pane = parseID(p)
			}
			c.handle(SubscriptionChanged{Name: field(f, 1), Pane: pane, Value: value})
		}
	case "%pause":
		c.handle(Pause{Pane: parseID(field(fields(s, 2), 1))})
	case "%exit":
		// %exit [reason]; the client ends right after.
		if f := fields(s, 2); len(f) == 2 {
			c.exitReason = f[1]
		}
	}
	// Others (%sessions-changed, %client-detached, %continue …) need nothing.
}

// fields splits on single spaces into at most max fields, the last
// keeping its spaces.
func fields(s string, max int) []string {
	return strings.SplitN(s, " ", max)
}

func field(f []string, i int) string {
	if i < len(f) {
		return f[i]
	}
	return ""
}

// parseID reads "%12", "@3" or "$1" as 12, 3 or 1; -1 if it isn't one.
func parseID(s string) int {
	if len(s) < 2 {
		return -1
	}
	n, err := strconv.Atoi(s[1:])
	if err != nil {
		return -1
	}
	return n
}

// ParseID is parseID for the app: tmux's "%12", "@3" or "$1".
func ParseID(s string) int { return parseID(s) }

// Pane and Window are tmux's targets for an ID: "%3", "@2".
func Pane(id int) string   { return "%" + strconv.Itoa(id) }
func Window(id int) string { return "@" + strconv.Itoa(id) }

// Quote quotes an argument for a tmux command line: double quotes, in
// which tmux takes \ as an escape and expands $.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		if r == '"' || r == '\\' || r == '$' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

// Unescape undoes %output's escaping: \ooo (octal) for control bytes and
// the backslash.
func Unescape(b []byte) []byte {
	if bytes.IndexByte(b, '\\') < 0 {
		return append([]byte(nil), b...)
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] == '\\' && i+3 < len(b) && octal(b[i+1]) && octal(b[i+2]) && octal(b[i+3]) {
			out = append(out, (b[i+1]-'0')<<6|(b[i+2]-'0')<<3|(b[i+3]-'0'))
			i += 3
			continue
		}
		out = append(out, b[i])
	}
	return out
}

func octal(c byte) bool { return c >= '0' && c <= '7' }
