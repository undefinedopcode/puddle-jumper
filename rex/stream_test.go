package rex

import (
	"io"
	"strings"
	"sync"
	"testing"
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
