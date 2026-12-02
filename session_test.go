package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// A session as PuddleJumper saves it in its config: a workspace with a
// three-way split and a remote desktop tab, one with only a tmux session,
// and one with a plain tab.
const pjSession = `{"current":2,"version":1,"workspaces":[` +
	`{"colour":"","currentTab":1,"id":"w1","name":"Default","root":"","tabs":[` +
	`{"rdp":"localhost:33890","title":""},` +
	`{"layout":{"active":2,"panes":[{"dir":"/","profile":"p1"},{"dir":"/tmp","profile":"p1"},{"dir":"/no/such/dir","profile":"p2"}],"sizes":[200,100,100],"split":"down"},"title":""}]},` +
	`{"colour":"#57a64a","currentTab":0,"id":"w2","name":"MicroM8","tabs":[],"tmux":[{"label":"microm8"}]},` +
	`{"colour":"#d65d9a","currentTab":0,"id":"w3","name":"Housekeeping","root":"/tmp","tabs":[{"layout":{"active":0,"dir":"/tmp","profile":"p2"},"title":""}]}]}`

func testJumper(t *testing.T) *jumper {
	s := defaultSettings()
	s.Profiles = []Profile{{ID: "p2", Name: "Default"}}
	s.fix()
	pj := &jumper{settings: s, file: s, cmd: []string{"sh", "-c", "sleep 30"}, warned: map[string]bool{},
		keychain: &memKeychain{}, browser: func(string) error { return errors.New("no browser in tests") }}
	t.Cleanup(pj.closeAll)
	return pj
}

// memKeychain is a keychain for tests (never the desktop's).
type memKeychain struct {
	mu sync.Mutex
	m  map[string][2]string
}

func (k *memKeychain) read(key string) (string, string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v := k.m[key]
	return v[0], v[1], nil
}

func (k *memKeychain) write(key, issuer, refresh string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.m == nil {
		k.m = map[string][2]string{}
	}
	k.m[key] = [2]string{issuer, refresh}
	return nil
}

func (k *memKeychain) remove(key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.m, key)
	return nil
}

func TestRestorePuddleJumperSession(t *testing.T) {
	d := home(t)
	t.Setenv("XDG_STATE_HOME", filepath.Join(d, "state"))
	conf := filepath.Join(d, "config", "puddlejumper", "puddlejumper.conf")
	os.MkdirAll(filepath.Dir(conf), 0o755)
	quoted, _ := json.Marshal(pjSession) // Qt writes it as a quoted string
	os.WriteFile(conf, []byte("[session]\nstate="+string(quoted)+"\n"), 0o644)

	pj := testJumper(t)
	if !pj.restoreSession() {
		t.Fatal("nothing restored")
	}
	// The tmux-only workspace waits for tmux; the current one was the
	// third, now the second.
	if len(pj.spaces) != 2 || pj.spaces[1].name != "Housekeeping" || pj.cur != 1 {
		t.Fatalf("workspaces %d, current %d", len(pj.spaces), pj.cur)
	}
	w := pj.spaces[0]
	if len(w.tabs) != 1 || w.active != 0 { // the remote desktop tab is left out
		t.Fatalf("tabs %d, active %d", len(w.tabs), w.active)
	}
	root := w.tabs[0].root
	ls := root.leaves()
	if len(ls) != 3 || !root.vertical || !root.b.vertical {
		t.Fatalf("layout: %d leaves", len(ls))
	}
	if r := root.ratio; r < 0.49 || r > 0.51 { // 200 of 400
		t.Fatalf("ratio %v", r)
	}
	if w.tabs[0].focus != ls[2] || ls[0].profile != "p2" || ls[0].startDir == "/" || ls[2].startDir == "/no/such/dir" {
		// p1 isn't a profile here: the default; / and a directory gone
		// since start where the app is
		t.Fatalf("focus or profile: %v %q", w.tabs[0].focus.id, ls[0].profile)
	}
	if c := pj.spaces[1].colour; c != "#d65d9a" {
		t.Fatalf("colour %q", c)
	}

	// Saved in its own format, and read back from there next time.
	pj.saveSession()
	path, _ := sessionPath()
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), `"split": "down"`) {
		t.Fatalf("saved: %v\n%s", err, b)
	}
	os.Remove(conf)
	pj2 := testJumper(t)
	if !pj2.restoreSession() || len(pj2.spaces) != 2 || len(pj2.spaces[0].tabs[0].root.leaves()) != 3 {
		t.Fatal("not read back")
	}
	if a, b := pj.session(), pj2.session(); mustJSON(a.Workspaces[0].Tabs) != mustJSON(b.Workspaces[0].Tabs) {
		t.Fatalf("round trip:\n%s\n%s", mustJSON(a.Workspaces[0].Tabs), mustJSON(b.Workspaces[0].Tabs))
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestWorkspaces(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	a := pj.space()
	b := pj.newSpace("B", "/tmp", "#57a64a")
	pj.switchTo(1)
	if pj.current() != nil {
		t.Fatal("B has a tab")
	}
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	// Output in A's tab, while B is shown, marks the tab and A.
	pane := a.tabs[0].focus
	pj.unseen(pane.id)
	if !a.tabs[0].unseen || !a.unseen || !pj.otherUnseen() {
		t.Fatal("not marked")
	}
	pj.command(cmdPrevSpace)
	if pj.space() != a || a.unseen || a.tabs[0].unseen {
		t.Fatal("marks not cleared on showing")
	}
	// Closing B's last tab leaves B, empty; closing A's last closes
	// nothing while B exists... then B goes with Close Workspace.
	pj.switchTo(1)
	pj.closeTab(b.tabs[0])
	if len(pj.spaces) != 2 || len(b.tabs) != 0 {
		t.Fatal("B went with its last tab")
	}
	pj.closeSpace(b)
	if len(pj.spaces) != 1 || pj.space() != a {
		t.Fatal("close workspace")
	}
	pj.closeSpace(a)
	if len(pj.spaces) != 1 {
		t.Fatal("closed the last workspace")
	}
}

// A pane saved at / (by a build that left shells where the Finder started
// it) reopens where a new shell starts; a saved folder reopens as it was.
func TestRestoreRootDir(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.cmd = []string{"sh"}
	wd, _ := os.Getwd()
	d := t.TempDir()
	for _, c := range []struct{ saved, want string }{{"/", wd}, {d, d}} {
		p := pj.restoreNode(sessionNode{Dir: c.saved})
		if p == nil {
			t.Fatal("no pane")
		}
		p.term.Close()
		if p.startDir != c.want {
			t.Errorf("saved %q: started in %q, want %q", c.saved, p.startDir, c.want)
		}
	}
}
