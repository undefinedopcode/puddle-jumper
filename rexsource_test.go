package main

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/ghostty"

	"github.com/undefinedopcode/atlantis/pkg/client"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// rexTestServer runs atlantis on a socket of its own (skipping without
// atlantis), with nothing of the user's.
func rexTestServer(t *testing.T) client.Endpoint {
	t.Helper()
	ep, _ := rexTestServerWith(t, nil)
	return ep
}

// rexTestServerWith runs one with these files beside its init.lua, in dir.
func rexTestServerWith(t *testing.T, files map[string]string) (client.Endpoint, string) {
	t.Helper()
	bin, err := exec.LookPath("atlantis")
	if err != nil {
		t.Skip("no atlantis to test against")
	}
	dir, err := os.MkdirTemp("", "pjrex")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	sock := filepath.Join(dir, "s")
	cmd := exec.Command(bin, "serve", "-socket", sock, "-listen", "", "-restore=false", "-shell", "/bin/sh",
		"-state-dir", filepath.Join(dir, "state"), "-config", filepath.Join(dir, "init.lua"))
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+dir, "XDG_STATE_HOME="+dir, "PS1=$ ")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("unix", sock); err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return client.Endpoint{Socket: sock}, dir
}

// run types a command line and presses Enter (a pasted newline doesn't
// run it, with bracketed paste on).
func run(term *ghostty.Terminal, line string) {
	term.Paste(line)
	term.Key(zp.TermKey{Key: zp.KeyEnter, Unshifted: zp.KeyEnter, Code: 28, Text: "\r", Action: zp.TermPress})
	term.Key(zp.TermKey{Key: zp.KeyEnter, Unshifted: zp.KeyEnter, Code: 28, Action: zp.TermRelease})
}

// screenHas waits for text on the terminal's screen.
func screenHas(t *testing.T, term *ghostty.Terminal, s *zp.TermScreen, text string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		term.Update(s)
		for y := 0; y < s.Rows; y++ {
			var b strings.Builder
			for _, c := range s.Row(y) {
				b.WriteString(c.Text)
			}
			if strings.Contains(b.String(), text) {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no %q on the screen", text)
}

// A Rex block in a terminal: its snapshot, typing into it, its output,
// the stream dropping and resuming without a new snapshot, and the size
// going to the server.
func TestRexTerminal(t *testing.T) {
	ep := rexTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := rex.Dial(ctx, ep, rex.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, err := c.Call(ctx, "session.create", nil)
	if err != nil {
		t.Fatal(err)
	}
	sid := r["session_id"].(string)
	block := r["initial_windows"].([]any)[0].(map[string]any)["block_ids"].([]any)[0].(string)
	if _, err := c.Call(ctx, "session.attach", rex.Object{"session_id": sid}); err != nil {
		t.Fatal(err)
	}
	// Something on the screen before the stream opens: the snapshot's.
	c.Call(ctx, "com.superlogical.terminal.write", rex.Object{"session_id": sid, "block_id": block,
		"args": rex.Object{"data": "echo b''efore\n"}})
	time.Sleep(300 * time.Millisecond)

	st := rex.OpenStream(c, sid, block)
	markers := make(chan rex.Object, 16)
	st.OnMarker = func(m rex.Object) { markers <- m }
	term, err := ghostty.Start(ghostty.Options{Source: rexSource{st}, NoReplies: true})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	term.Resize(60, 10, 8, 16)
	var s zp.TermScreen
	screenHas(t, term, &s, "before")

	run(term, "echo t''yped")
	screenHas(t, term, &s, "typed")

	st.Drop()
	time.Sleep(200 * time.Millisecond)
	run(term, "echo r''esumed")
	screenHas(t, term, &s, "resumed")
	if n := st.Opened(); n != 1 {
		t.Errorf("%d streams opened: the drop wasn't resumed", n)
	}

	sz, err := c.Call(ctx, "com.superlogical.terminal.size", rex.Object{"session_id": sid, "block_id": block})
	if err != nil {
		t.Fatal(err)
	}
	if sz["columns"] != float64(60) || sz["rows"] != float64(10) {
		t.Fatalf("server's size %v", sz)
	}
	seen := false
	for len(markers) > 0 {
		if m := <-markers; m["type"] == "resize" {
			seen = true
		}
	}
	if !seen {
		t.Errorf("no resize marker")
	}

	// The block going ends the terminal.
	run(term, "exit 7")
	for deadline := time.Now().Add(10 * time.Second); ; {
		if code, done := term.ExitCode(); done {
			if code != 7 {
				t.Errorf("exit code %d", code)
			}
			break
		}
		if time.Now().After(deadline) {
			v, verr := c.Call(ctx, "session.view", rex.Object{"session_id": sid})
			t.Fatalf("the terminal didn't end with its block: stream err %v, exit %d; view %v %v", st.Err(), st.ExitCode(), v, verr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
