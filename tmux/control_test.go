package tmux

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestParseLayout(t *testing.T) {
	classic := "d67e,80x24,0,0{40x24,0,0,0,39x24,41,0[39x12,41,0,1,39x11,41,13,2]}"
	json := `{"V":2,"L":{"t":"h","w":80,"h":24,"x":0,"y":0,"c":[{"t":"p","w":40,"h":24,"x":0,"y":0,"l":1,"i":0,"I":"%0"},{"t":"v","w":39,"h":24,"x":41,"y":0,"c":[{"t":"p","w":39,"h":12,"x":41,"y":0,"l":0,"i":1,"I":"%1"},{"t":"p","w":39,"h":11,"x":41,"y":13,"a":true,"i":2,"I":"%2"}]}]}}`
	for _, s := range []string{classic, json} {
		l, err := ParseLayout(s)
		if err != nil {
			t.Fatalf("%s: %v", s[:10], err)
		}
		if !l.Across || l.Cols != 80 || len(l.Kids) != 2 || l.Kids[1].Across || l.Kids[1].Kids[1].Y != 13 ||
			l.Kids[1].Kids[1].Rows != 11 || fmt.Sprint(l.Panes()) != "[0 1 2]" {
			t.Fatalf("%s: %+v", s[:10], l)
		}
	}
	one, err := ParseLayout("b25d,80x24,0,0,5")
	if err != nil || !one.Leaf() || one.Pane != 5 {
		t.Fatalf("one pane: %+v %v", one, err)
	}
	for _, bad := range []string{"", "x", "abcd,80x24,0,0", "abcd,80x24,0,0{", "abcd,80x24,0,0,1junk", `{"L":{"t":"q"}}`} {
		if _, err := ParseLayout(bad); err == nil {
			t.Errorf("took %q", bad)
		}
	}
}

func TestEscapes(t *testing.T) {
	if got := string(Unescape([]byte(`a\033[1m\\b\134\07`))); got != "a\x1b[1m\\\\b\\\\07" {
		t.Fatalf("unescape %q", got)
	}
	if got := Quote(`say "hi" $HOME \n`); got != `"say \"hi\" \$HOME \\n"` {
		t.Fatalf("quote %s", got)
	}
}

// liveTmux is a tmux server of the test's own (a private socket).
func liveTmux(t *testing.T) []string {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("no tmux")
	}
	sock := fmt.Sprintf("pjtest%d", os.Getpid())
	tm := []string{"tmux", "-L", sock, "-f", "/dev/null"}
	t.Cleanup(func() { exec.Command(tm[0], append(tm[1:], "kill-server")...).Run() })
	return tm
}

func TestClient(t *testing.T) {
	tm := liveTmux(t)
	events := make(chan Event, 1024)
	c, err := Start(append(tm, "-C", "new-session", "-A", "-s", "t", "-x", "80", "-y", "24"), func(e Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	wait := func(what string, f func(Event) bool) Event {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case e := <-events:
				if f(e) {
					return e
				}
			case <-deadline:
				t.Fatalf("no %s", what)
			}
		}
	}
	wait("Ready", func(e Event) bool { _, ok := e.(Ready); return ok })

	replies := make(chan []string, 4)
	c.Command("display-message -p "+Quote("#{session_name} $x"), func(ok bool, lines []string) {
		if !ok {
			lines = append([]string{"error"}, lines...)
		}
		replies <- lines
	})
	c.Command("no-such-command", func(ok bool, lines []string) {
		replies <- []string{fmt.Sprint(ok)}
	})
	if r := <-replies; len(r) != 1 || r[0] != "t $x" {
		t.Fatalf("reply %q", r)
	}
	if r := <-replies; r[0] != "false" {
		t.Fatalf("an error answered %q", r)
	}

	// Output from a pane, with control characters in it.
	c.Command("send-keys "+Quote(`printf '\033[1mbold\n'`)+" Enter", nil)
	wait("bold output", func(e Event) bool {
		o, ok := e.(Output)
		return ok && o.Pane == 0 && strings.Contains(string(o.Data), "\x1b[1mbold")
	})
	c.Command("split-window -h", nil)
	l := wait("layout change", func(e Event) bool { _, ok := e.(LayoutChange); return ok }).(LayoutChange)
	if lay, err := ParseLayout(l.Layout); err != nil || len(lay.Kids) != 2 {
		t.Fatalf("layout %q: %v", l.Layout, err)
	}
	c.Command("new-window -n second", nil)
	wait("window add", func(e Event) bool { _, ok := e.(WindowAdd); return ok })
	c.Command("rename-window renamed", nil)
	wait("rename", func(e Event) bool { r, ok := e.(WindowRenamed); return ok && r.Name == "renamed" })

	c.Detach()
	wait("exit", func(e Event) bool { _, ok := e.(Exited); return ok })
	called := make(chan bool, 1)
	c.Command("list-windows", func(ok bool, _ []string) { called <- ok })
	if <-called {
		t.Fatal("a command answered after exiting")
	}
	// Detaching left it running.
	if err := exec.Command(tm[0], append(tm[1:], "has-session", "-t", "t")...).Run(); err != nil {
		t.Fatalf("session gone after detaching: %v", err)
	}
}
