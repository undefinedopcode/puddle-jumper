package main

import (
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

// A site asking for the camera asks the person: Allow is remembered for
// the site (and only it); Esc decides nothing; Don't Allow is
// remembered too.
func TestWebPermissions(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	pj.posts = make(chan func(), 16)
	w := pj.webPermissions()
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
	var got []bool
	w.Request("https://www.example.com", []string{"camera", "microphone"}, func(ok bool) { got = append(got, ok) })
	drain()
	if pj.prompt == nil || pj.prompt.title != "example.com wants to use your camera and microphone" {
		t.Fatalf("prompt %+v", pj.prompt)
	}
	answer(t, pj, "", "allow")
	if w.State("https://www.example.com", "camera") != "granted" || w.State("https://www.example.com", "microphone") != "granted" ||
		w.State("https://other.example", "camera") != "prompt" {
		t.Fatal("not remembered for the site alone")
	}
	w.Request("https://other.example", []string{"camera"}, func(ok bool) { got = append(got, ok) })
	drain()
	pj.dispatch(zp.Click{ID: "rexprompt"}) // (Esc)
	if w.State("https://other.example", "camera") != "prompt" {
		t.Fatal("Esc decided")
	}
	w.Request("https://other.example", []string{"camera"}, func(ok bool) { got = append(got, ok) })
	drain()
	answer(t, pj, "", "deny")
	if w.State("https://other.example", "camera") != "denied" {
		t.Fatal("refusal not remembered")
	}
	if len(got) != 3 || !got[0] || got[1] || got[2] {
		t.Fatalf("answers %v", got)
	}
}
