package rex

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/undefinedopcode/atlantis/pkg/client"
)

// Terminal streams (atlantis's docs/protocol.md, "Data channel"): a
// ticket from data.connect opens /api/data; the server welcomes it with a
// resume token, how long a dropped stream is kept, and the stream's nonce,
// then sends a Ghostty snapshot of the terminal, and its output after,
// with Rex's metadata in it (ESC _ rex1;<nonce>;<json> ESC \): the size,
// the colours, the program exiting. A dropped stream is resumed from the
// last byte received while the server keeps it; after that a new one
// starts, with a new snapshot. A block that is unavailable (its plugin is
// down) refuses new streams: they wait for it.

// TerminalProtocol is a terminal stream's subprotocol.
const TerminalProtocol = "rex.data.terminal.v1"

// ErrSnapshot is Read saying a snapshot comes next, to be read (exactly)
// from SnapshotReader.
var ErrSnapshot = errors.New("rex: a snapshot comes next")

const (
	maxWrite   = 32 << 10 // input per request
	maxMarker  = 64 << 10 // metadata longer is taken for output
	freshTries = 5        // new streams in a row that may fail
	rejectBusy = 2        // the server couldn't snapshot yet: try again soon
	closeGone  = 4000     // the block has gone

	// codeUnavailable refuses a stream of a block whose plugin is down.
	codeUnavailable = "block_unavailable"
	unavailableWait = 15 * time.Second // and it's asked for again, if Retry isn't called
)

// Stream is a terminal block's output and input: a ghostty.Source, give
// or take the snapshot (the app turns ErrSnapshot into a ghostty.Snapshot).
type Stream struct {
	Session, Block string
	// OnMarker gets the stream's metadata (resize, theme, child_exited),
	// from the goroutine calling Read.
	OnMarker func(Object)

	mu      sync.Mutex
	cond    *sync.Cond
	conn    *Conn
	ws      *websocket.Conn
	buf     []byte // received and not yet read
	gen     int    // streams opened: each starts with a snapshot
	readGen int    // the stream whose snapshot the reader has had
	nonce   []byte // this stream's, as markers write it
	token   []byte
	offset  uint64 // bytes received on this stream
	grace   time.Duration
	lostAt  time.Time
	ended   bool
	err     error // why it ended (io.EOF: the block went)
	exit    int
	closed  bool
	size    [4]int // the last size sent
	theme   Object // the last colours sent
	themeAs string // them, to compare
	cancel  context.CancelFunc
	out     *outbox       // calls waiting to be sent
	retry   chan struct{} // the block may be available again
}

// OpenStream starts streaming a block of a session the connection is
// attached to. Reads block until the first stream opens.
func OpenStream(c *Conn, session, block string) *Stream {
	s := &Stream{Session: session, Block: block, conn: c, retry: make(chan struct{}, 1)}
	s.cond = sync.NewCond(&s.mu)
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	go s.run(ctx)
	return s
}

// SetConn moves the stream to a new control connection (after a
// reconnect); the data stream carries on, or starts again. nil holds it:
// the server is away, and it waits for the next.
func (s *Stream) SetConn(c *Conn) {
	s.mu.Lock()
	s.conn = c
	s.cond.Broadcast()
	s.mu.Unlock()
	s.Retry()
}

// Retry has a stream that waits for its block to be available ask for it
// again now.
func (s *Stream) Retry() {
	select {
	case s.retry <- struct{}{}:
	default:
	}
}

// Read reads the program's output, the metadata taken out. Each stream
// begins with a snapshot: Read says so with ErrSnapshot, and the next
// Read, after it's been read from SnapshotReader, carries on after it.
func (s *Stream) Read(p []byte) (int, error) {
	var markers []Object
	defer func() {
		if s.OnMarker != nil {
			for _, m := range markers {
				s.OnMarker(m)
			}
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		if s.closed {
			return 0, s.err
		}
		if s.readGen != s.gen {
			s.readGen = s.gen
			return 0, ErrSnapshot
		}
		if len(s.buf) > 0 {
			n, ms, _ := s.filter(p)
			markers = append(markers, ms...)
			if n > 0 || len(ms) > 0 {
				return n, nil
			}
			// Only the start of a marker: wait for the rest.
		}
		if s.ended {
			return 0, s.err
		}
		s.cond.Wait()
	}
}

// filter moves output from buf to p up to the next marker, taking out
// markers at the front; held reports a partial marker waiting for more.
func (s *Stream) filter(p []byte) (n int, markers []Object, held bool) {
	for len(s.buf) > 0 && n < len(p) {
		i := bytes.IndexByte(s.buf, 0x1b)
		if i != 0 {
			if i < 0 {
				i = len(s.buf)
			}
			m := copy(p[n:], s.buf[:i])
			n += m
			s.buf = s.buf[m:]
			continue
		}
		// ESC at the front: a marker of this stream's, or output.
		m, size, partial := s.marker(s.buf)
		switch {
		case partial && !s.ended:
			return n, markers, true
		case m != nil:
			markers = append(markers, m)
			s.buf = s.buf[size:]
		default:
			p[n] = s.buf[0]
			n++
			s.buf = s.buf[1:]
		}
	}
	return n, markers, false
}

// marker reads a marker at the front of b: it and its length, or partial
// if b ends before it could be told, or nil if it's no marker of this
// stream's.
func (s *Stream) marker(b []byte) (m Object, size int, partial bool) {
	head := append([]byte("\x1b_rex1;"), s.nonce...)
	head = append(head, ';')
	k := min(len(b), len(head))
	if !bytes.Equal(b[:k], head[:k]) {
		return nil, 0, false
	}
	if k < len(head) {
		return nil, 0, true
	}
	end := bytes.Index(b[len(head):], []byte("\x1b\\"))
	if end < 0 {
		return nil, 0, len(b) < maxMarker
	}
	body := b[len(head) : len(head)+end]
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, 0, false
	}
	if m["type"] == "child_exited" {
		if c, ok := m["exit_code"].(float64); ok {
			s.exit = int(c)
		}
	}
	return m, len(head) + end + 2, false
}

// SnapshotReader reads the snapshot Read said comes next: the stream's
// bytes as they are, for a decoder that reads no further than it goes.
func (s *Stream) SnapshotReader() io.Reader { return snapReader{s} }

type snapReader struct{ s *Stream }

func (r snapReader) Read(p []byte) (int, error) {
	s := r.s
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.buf) == 0 && s.gen == s.readGen && !s.ended {
		s.cond.Wait()
	}
	if s.gen != s.readGen {
		return 0, errors.New("rex: the stream started again in its snapshot")
	}
	if len(s.buf) == 0 {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, s.buf)
	s.buf = s.buf[n:]
	return n, nil
}

// Opened is how many streams have been opened (each with a snapshot); a
// resumed one isn't another.
func (s *Stream) Opened() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

// ExitCode is the program's exit status, as the stream said.
func (s *Stream) ExitCode() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exit
}

// Err is why the stream ended: io.EOF if the block went, nil while it
// goes on.
func (s *Stream) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

// outbox is a stream's calls waiting to go on a connection. Rex runs a
// block's methods as they arrive, not in order: keys sent before the last
// were answered could swap. So each waits for the answer to the one
// before, and input that's waiting goes together.
type outbox struct {
	conn  *Conn
	calls []blockCall
	busy  bool // one is out, not answered yet
}

type blockCall struct {
	method string
	args   Object
}

// send calls a method of the stream's block, in order, without waiting.
func (s *Stream) send(c *Conn, method string, args Object) {
	s.mu.Lock()
	if s.out == nil || s.out.conn != c {
		s.out = &outbox{conn: c} // what waited for an old connection is lost with it
	}
	o := s.out
	joined := false
	if n := len(o.calls); n > 0 && method == "write" && o.calls[n-1].method == "write" {
		was, _ := o.calls[n-1].args["data"].(string)
		more, _ := args["data"].(string)
		if joined = len(was)+len(more) <= maxWrite; joined {
			o.calls[n-1].args = Object{"data": was + more}
		}
	}
	if !joined {
		o.calls = append(o.calls, blockCall{method, args})
	}
	if o.busy {
		s.mu.Unlock()
		return
	}
	o.busy = true
	s.mu.Unlock()
	s.sendNext(o)
}

// sendNext sends the first call waiting, and the next once it's answered
// (or has failed).
func (s *Stream) sendNext(o *outbox) {
	s.mu.Lock()
	if len(o.calls) == 0 || s.out != o {
		o.busy = false
		s.mu.Unlock()
		return
	}
	call := o.calls[0]
	o.calls = o.calls[1:]
	s.mu.Unlock()
	o.conn.Go("block.method", blockMethod(s.Session, s.Block, call.method, call.args),
		func(Object, error) { s.sendNext(o) })
}

func (s *Stream) control() *Conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn
}

// Write sends input to the program, in order, without waiting.
func (s *Stream) Write(p []byte) (int, error) {
	c := s.control()
	if c == nil {
		return 0, errors.New("rex: no connection")
	}
	for rest := p; len(rest) > 0; {
		n := min(len(rest), maxWrite)
		for n < len(rest) && n > 0 && !utf8.RuneStart(rest[n]) {
			n-- // a whole character in each
		}
		if n == 0 {
			n = min(len(rest), maxWrite)
		}
		s.send(c, "write", Object{"data": string(rest[:n])})
		rest = rest[n:]
	}
	return len(p), nil
}

// Resize tells the server the terminal's size, if it's changed.
func (s *Stream) Resize(cols, rows, width, height int) error {
	cw, ch := 0, 0
	if cols > 0 && rows > 0 {
		cw, ch = width/cols, height/rows
	}
	size := [4]int{cols, rows, cw, ch}
	s.mu.Lock()
	same, c := size == s.size, s.conn
	s.size = size
	s.mu.Unlock()
	if same || c == nil {
		return nil
	}
	s.send(c, "resize", Object{"columns": cols, "rows": rows,
		"cell_width_px": cw, "cell_height_px": ch})
	return nil
}

// SetTheme tells the server the colours shown, so it can answer programs
// asking (OSC 10, 11, 4): #rrggbb, and the palette as "N=rrggbb". The
// same colours again are not sent again.
func (s *Stream) SetTheme(fg, bg string, palette []string) {
	theme := Object{"foreground": fg, "background": bg, "palette": palette}
	as := fmt.Sprint(fg, bg, palette)
	s.mu.Lock()
	same := s.theme != nil && s.themeAs == as
	s.theme, s.themeAs = theme, as
	s.mu.Unlock()
	if same {
		return
	}
	if c := s.control(); c != nil {
		s.send(c, "set_theme", theme)
	}
}

// resend tells a server that has the block afresh (restarted, say) the
// size and colours it was last told.
func (s *Stream) resend(c *Conn) {
	s.mu.Lock()
	size, theme := s.size, s.theme
	s.mu.Unlock()
	if size[0] > 0 && size[1] > 0 {
		s.send(c, "resize", Object{"columns": size[0], "rows": size[1],
			"cell_width_px": size[2], "cell_height_px": size[3]})
	}
	if theme != nil {
		s.send(c, "set_theme", theme)
	}
}

// Close ends the stream (not the block).
func (s *Stream) Close() error {
	s.mu.Lock()
	s.closed = true
	if !s.ended {
		s.ended, s.err = true, io.ErrClosedPipe
	}
	ws := s.ws
	s.cond.Broadcast()
	s.mu.Unlock()
	s.cancel()
	if ws != nil {
		ws.CloseNow()
	}
	return nil
}

func (s *Stream) end(err error) {
	s.mu.Lock()
	if !s.ended {
		s.ended, s.err = true, err
	}
	s.cond.Broadcast()
	s.mu.Unlock()
}

// run keeps a stream open: resuming a dropped one while the server keeps
// it, else opening another.
func (s *Stream) run(ctx context.Context) {
	failed := 0
	for ctx.Err() == nil {
		// No connection: the server's away. Wait for the next.
		s.mu.Lock()
		if s.conn == nil {
			for s.conn == nil && !s.closed {
				s.cond.Wait()
			}
			failed = 0
		}
		resume := s.token != nil && time.Since(s.lostAt) < s.grace
		c := s.conn
		s.mu.Unlock()
		if c == nil {
			return // closed
		}
		var ws *websocket.Conn
		var err error
		if resume {
			ws, err = s.resume(ctx)
		}
		if ws == nil {
			if ws, err = s.open(ctx); err == nil {
				s.resend(c)
			}
		}
		if err != nil {
			var rj *rejected
			if errors.As(err, &rj) && rj.reason == rejectBusy {
				sleep(ctx, 300*time.Millisecond)
				continue
			}
			if client.Code(err) == codeUnavailable {
				// The block is there, and may be back at any time.
				select {
				case <-ctx.Done():
				case <-s.retry:
				case <-time.After(unavailableWait):
				}
				continue
			}
			if failed++; failed >= freshTries || ctx.Err() != nil {
				s.end(fmt.Errorf("rex: the terminal's stream: %w", err))
				return
			}
			sleep(ctx, time.Duration(failed)*time.Second)
			continue
		}
		failed = 0
		s.mu.Lock()
		s.ws = ws
		s.mu.Unlock()
		for {
			_, b, err := ws.Read(ctx)
			if err != nil {
				if websocket.CloseStatus(err) == closeGone {
					s.end(io.EOF)
					return
				}
				break
			}
			s.mu.Lock()
			s.buf = append(s.buf, b...)
			s.offset += uint64(len(b))
			s.cond.Broadcast()
			s.mu.Unlock()
		}
		ws.CloseNow()
		s.mu.Lock()
		s.ws, s.lostAt = nil, time.Now()
		s.mu.Unlock()
	}
}

// rejected is the server turning a stream down (82 <reason>).
type rejected struct{ reason byte }

func (r *rejected) Error() string {
	return fmt.Sprintf("the server turned the stream down (%d)", r.reason)
}

// open starts a new stream with a ticket: a snapshot comes first.
func (s *Stream) open(ctx context.Context) (*websocket.Conn, error) {
	c := s.control()
	if c == nil {
		return nil, errors.New("no connection")
	}
	r, err := c.Call(ctx, "data.connect", Object{"session_id": s.Session, "block_id": s.Block,
		"data_ref_id": "terminal", "subprotocol": TerminalProtocol})
	if err != nil {
		return nil, err
	}
	tk, _ := r["ticket"].(string)
	ticket, err := base64.RawURLEncoding.DecodeString(tk)
	if err != nil || len(ticket) != 16 {
		return nil, fmt.Errorf("a ticket that isn't one: %q", tk)
	}
	ws, welcome, err := s.hello(ctx, c, append([]byte{1}, ticket...))
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.gen++
	s.buf, s.offset = nil, 0
	s.token = append([]byte(nil), welcome[1:17]...)
	s.grace = time.Duration(binary.LittleEndian.Uint32(welcome[20:24])) * time.Millisecond
	s.nonce = strconv.AppendUint(nil, binary.LittleEndian.Uint64(welcome[24:32]), 10)
	s.cond.Broadcast()
	s.mu.Unlock()
	return ws, nil
}

// resume picks up a dropped stream after the last byte received; nil if
// the server no longer has it (a new one is needed).
func (s *Stream) resume(ctx context.Context) (*websocket.Conn, error) {
	c := s.control()
	if c == nil {
		return nil, nil
	}
	s.mu.Lock()
	msg := append([]byte{2}, s.token...)
	msg = binary.LittleEndian.AppendUint64(msg, s.offset)
	s.mu.Unlock()
	ws, _, err := s.hello(ctx, c, msg)
	if err != nil {
		s.mu.Lock()
		s.token = nil
		s.mu.Unlock()
		return nil, nil
	}
	return ws, nil
}

// hello opens a data connection and says msg: the server's welcome.
func (s *Stream) hello(ctx context.Context, c *Conn, msg []byte) (*websocket.Conn, []byte, error) {
	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ws, err := c.DialStream(hctx, TerminalProtocol)
	if err != nil {
		return nil, nil, err
	}
	if err := ws.Write(hctx, websocket.MessageBinary, msg); err != nil {
		ws.CloseNow()
		return nil, nil, err
	}
	_, w, err := ws.Read(hctx)
	switch {
	case err != nil:
		ws.CloseNow()
		return nil, nil, err
	case len(w) == 2 && w[0] == 0x82:
		ws.CloseNow()
		return nil, nil, &rejected{w[1]}
	case len(w) < 32 || w[0] != 0x81:
		ws.CloseNow()
		return nil, nil, fmt.Errorf("a welcome that isn't one: %x", w[:min(len(w), 8)])
	}
	return ws, w, nil
}

// Drop closes the data connection as if the network had: it's resumed
// (for tests, and a stalled connection).
func (s *Stream) Drop() {
	s.mu.Lock()
	ws := s.ws
	s.mu.Unlock()
	if ws != nil {
		ws.CloseNow()
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
