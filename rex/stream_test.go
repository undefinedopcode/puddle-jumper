package rex

import (
	"context"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// fedStream is a stream past its snapshot, fed by hand.
func fedStream() *Stream {
	s := &Stream{nonce: []byte("42"), gen: 1, readGen: 1}
	s.cond = sync.NewCond(&s.mu)
	return s
}

func (s *Stream) feed(b string) {
	s.mu.Lock()
	s.buf = append(s.buf, b...)
	s.cond.Broadcast()
	s.mu.Unlock()
}

// Markers with the stream's nonce are taken out, wherever the chunks
// break; others (a program's, a wrong nonce) are output.
func TestMarkers(t *testing.T) {
	s := fedStream()
	var got []Object
	s.OnMarker = func(m Object) { got = append(got, m) }
	s.feed("ab\x1b_rex1;42;{\"type\":\"resize\",\"cols\":3}\x1b\\cd\x1b_rex1;7;{}\x1b\\e\x1b[1mf\x1b_re")
	var out strings.Builder
	buf := make([]byte, 5)
	read := func() {
		n, err := s.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(buf[:n])
	}
	for !strings.HasSuffix(out.String(), "f") {
		read()
	}
	// The rest of a marker split across chunks.
	s.feed("x1;42;{\"type\":\"child_exited\",\"exit_code\":3}\x1b\\g")
	for !strings.HasSuffix(out.String(), "g") {
		read()
	}
	if want := "abcd\x1b_rex1;7;{}\x1b\\e\x1b[1mfg"; out.String() != want {
		t.Fatalf("output %q, want %q", out.String(), want)
	}
	if len(got) != 2 || got[0]["type"] != "resize" || got[1]["type"] != "child_exited" || s.ExitCode() != 3 {
		t.Fatalf("markers %v exit %d", got, s.ExitCode())
	}
	s.end(io.EOF)
	if _, err := s.Read(buf); err != io.EOF {
		t.Fatalf("end: %v", err)
	}
}

// blockServer is a server that gives each call to answer, each in a
// goroutine of its own as Rex runs them, and its result back.
func blockServer(t *testing.T, answer func(Object) Object) *Conn {
	t.Helper()
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1"}})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ws.SetReadLimit(1 << 20)
		var hello Object
		if wsjson.Read(r.Context(), ws, &hello) != nil {
			return
		}
		wsjson.Write(r.Context(), ws, Object{"type": "welcome", "protocol": "rex.control.v1", "api_revision": 32,
			"api_server_revision": 69, "client": Object{"id": "client:1", "reconnect_token": "t"},
			"limits": Object{"max_message_bytes": 1 << 20}})
		for {
			var m Object
			if wsjson.Read(r.Context(), ws, &m) != nil {
				return
			}
			go func() {
				re := Object{"type": "response", "id": m["id"], "seq": 0}
				if a := answer(m); a["error"] != nil {
					re["error"] = a["error"]
				} else {
					re["payload"] = a
				}
				wsjson.Write(r.Context(), ws, re)
			}()
		}
	}))
	t.Cleanup(hs.Close)
	ep, err := ParseAddress(hs.URL)
	if err != nil {
		t.Fatal(err)
	}
	c, err := dialQuick(ep, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// A stream's calls go to the block by the methods' short names: the
// terminal's full ones are refused on blocks of other creators that draw
// as terminals (Rex's file browser, plugins' blocks).
func TestStreamCallsAnyBlock(t *testing.T) {
	calls := make(chan Object, 16)
	c := blockServer(t, func(m Object) Object { calls <- m; return Object{"pwd": "/src"} })

	s := fedStream()
	s.Session, s.Block, s.conn = "session:1", "block:1", c
	next := func(method, arg string, want any) {
		t.Helper()
		select {
		case m := <-calls:
			p, _ := m["payload"].(map[string]any)
			args, ok := p["args"].(map[string]any)
			if m["method"] != "block.method" || p["method"] != method || p["session_id"] != "session:1" || p["block_id"] != "block:1" || !ok {
				t.Fatalf("called %v", m)
			}
			if arg != "" && args[arg] != want {
				t.Fatalf("%s: %s is %v, want %v", method, arg, args[arg], want)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: no call", method)
		}
	}
	s.Resize(77, 21, 770, 420)
	next("resize", "columns", 77.0)
	s.SetTheme("#ffffff", "#000000", nil)
	next("set_theme", "background", "#000000")
	s.Write([]byte("?"))
	next("write", "data", "?")
	s.resend(c)
	next("resize", "rows", 21.0)
	next("set_theme", "foreground", "#ffffff")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if r, err := c.CallBlock(ctx, "session:1", "block:1", "pwd", nil); err != nil || r["pwd"] != "/src" {
		t.Fatalf("pwd: %v %v", r, err)
	}
	next("pwd", "", nil)
}

// Keys typed faster than the server answers arrive in order, though it
// runs calls at the same time; the last size sent is the last to arrive.
func TestStreamInputInOrder(t *testing.T) {
	var mu sync.Mutex
	var got strings.Builder
	var cols any
	c := blockServer(t, func(m Object) Object {
		time.Sleep(time.Duration(rand.IntN(3000)) * time.Microsecond)
		p, _ := m["payload"].(map[string]any)
		args, _ := p["args"].(map[string]any)
		mu.Lock()
		defer mu.Unlock()
		switch p["method"] {
		case "write":
			got.WriteString(args["data"].(string))
		case "resize":
			cols = args["columns"]
		}
		return Object{}
	})
	s := fedStream()
	s.conn = c
	var want strings.Builder
	for i := range 300 {
		k := strconv.Itoa(i) + "é,"
		want.WriteString(k)
		s.Write([]byte(k))
		if i%50 == 0 {
			s.Resize(80+i, 24, 800, 480)
		}
		if i%20 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	big := strings.Repeat("0123456789", maxWrite/4) // a paste of several writes
	want.WriteString(big)
	s.Write([]byte(big))
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		mu.Lock()
		out, w := got.String(), cols
		mu.Unlock()
		if out == want.String() && w == 330.0 {
			return
		}
		if len(out) > want.Len() || time.Now().After(end) {
			t.Fatalf("%d bytes of %d, in order %v; %v columns", len(out), want.Len(), strings.HasPrefix(want.String(), out), w)
		}
	}
}

// A block that is unavailable is asked for again when it may be back, for
// as long as that takes: not a failure, which ends the stream after a few.
func TestStreamWaitsForBlock(t *testing.T) {
	asked := make(chan bool, 64)
	c := blockServer(t, func(m Object) Object {
		if m["method"] != "data.connect" {
			return Object{}
		}
		asked <- true
		return Object{"error": Object{"code": "block_unavailable", "message": "the plugin failed to start", "status": 409}}
	})
	s := OpenStream(c, "session:1", "block:1")
	defer s.Close()
	for i := range freshTries + 3 {
		select {
		case <-asked:
		case <-time.After(3 * time.Second):
			t.Fatalf("asked %d times", i)
		}
		if len(asked) > 0 {
			t.Fatal("asked again by itself at once")
		}
		s.Retry()
	}
	if s.Err() != nil {
		t.Fatalf("ended: %v", s.Err())
	}
}
