package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

// A page registering a scheme's handler asks the person: Allow keeps it
// (in the state dir, for the next run too); Esc decides nothing; Don't
// Allow isn't asked again; unregistering forgets it.
func TestWebProtocolHandlers(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	pj.posts = make(chan func(), 16)
	drain := func() {
		for {
			select {
			case f := <-pj.posts:
				f()
			default:
				return
			}
		}
	}
	w := pj.webProtocolHandlers()
	w.Register("https://www.example.com", "web+zz", "https://www.example.com/h?u=%s")
	drain()
	if pj.prompt == nil || pj.prompt.title != "example.com wants to open web+zz links" {
		t.Fatalf("prompt %+v", pj.prompt)
	}
	answer(t, pj, "", "allow")
	if h := w.Handler("web+zz"); h != "https://www.example.com/h?u=%s" {
		t.Fatalf("kept %q", h)
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("XDG_STATE_HOME"), "puddle-jumper", "protocol-handlers.json"))
	if err != nil || !strings.Contains(string(b), `"web+zz"`) {
		t.Fatalf("not saved: %s %v", b, err)
	}
	pj.protocols = nil
	if h := pj.webProtocolHandlers().Handler("web+zz"); h == "" {
		t.Fatal("not loaded again")
	}
	w = pj.webProtocolHandlers()

	w.Register("https://other.example", "mailto", "https://other.example/m?to=%s")
	drain()
	pj.dispatch(zp.Click{ID: "rexprompt"}) // (Esc)
	if w.Handler("mailto") != "" {
		t.Fatal("Esc decided")
	}
	w.Register("https://other.example", "mailto", "https://other.example/m?to=%s")
	drain()
	answer(t, pj, "", "deny")
	w.Register("https://other.example", "mailto", "https://other.example/m?to=%s")
	drain()
	if pj.prompt != nil || w.Handler("mailto") != "" {
		t.Fatal("asked again after Don't Allow")
	}
	w.Unregister("https://other.example", "web+zz", "https://www.example.com/h?u=%s")
	if w.Handler("web+zz") == "" {
		t.Fatal("another origin unregistered it")
	}
	w.Unregister("https://www.example.com", "web+zz", "https://www.example.com/h?u=%s")
	if w.Handler("web+zz") != "" {
		t.Fatal("not unregistered")
	}
}
