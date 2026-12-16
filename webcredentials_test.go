package main

import (
	"context"
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/web"
)

// fakePrint is a fingerprint reader: the finger it's touched by is the
// person's, or not.
type fakePrint struct{ match bool }

func (f fakePrint) Verify(ctx context.Context, status func(string)) (bool, error) {
	status("verify-retry-scan")
	return f.match, nil
}

// A page's passkey is made once the person says so, and (verification
// wanted) their finger's theirs; signing in picks among the passkeys;
// a finger that isn't theirs, or Cancel, is no. Passwords: Save Password
// keeps one; picking gives it.
func TestCredentialPrompt(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	pj.posts = make(chan func(), 16)
	drain := func() {
		for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
			select {
			case f := <-pj.posts:
				f()
			case <-time.After(30 * time.Millisecond):
				return
			}
		}
	}
	c := &credPrompt{pj: pj, print: fakePrint{match: true}}
	var got []string
	note := func(s string) { got = append(got, s) }
	c.NewPasskey("https://www.example.com", web.Passkey{RPID: "example.com", UserName: "ann", DisplayName: "Ann"}, true, func(ok, v bool) {
		note(map[bool]string{true: "made", false: "not made"}[ok] + map[bool]string{true: " verified"}[v])
	})
	drain()
	if pj.prompt == nil || pj.prompt.title != "Create a passkey for Ann (ann) on example.com?" {
		t.Fatalf("prompt %+v", pj.prompt)
	}
	answer(t, pj, "", "create")
	drain()
	if pj.prompt != nil {
		t.Errorf("the fingerprint prompt stayed: %+v", pj.prompt)
	}

	choices := []web.Passkey{{UserName: "ann"}, {UserName: "bob"}}
	c.PickPasskey("https://example.com", "example.com", choices, true, func(i int, v bool) { note("picked " + string(rune('0'+i+1))) })
	drain()
	answer(t, pj, "", "1")
	drain()
	c.print = fakePrint{match: false}
	c.PickPasskey("https://example.com", "example.com", choices, true, func(i int, v bool) { note("picked " + string(rune('0'+i+1))) })
	drain()
	answer(t, pj, "", "0")
	drain()
	c.PickPasskey("https://example.com", "example.com", choices, false, func(i int, v bool) { note("unverified " + string(rune('0'+i+1))) })
	drain()
	answer(t, pj, "", "no")
	drain()

	c.KeepPassword("https://example.com", web.SavedPassword{ID: "ann"}, func(ok bool) { note(map[bool]string{true: "saved", false: "not saved"}[ok]) })
	drain()
	answer(t, pj, "", "save")
	c.PickPassword("https://example.com", []web.SavedPassword{{ID: "ann"}}, func(i int) { note("password " + string(rune('0'+i+1))) })
	drain()
	pj.dispatch(zp.Click{ID: "rexprompt"}) // (Esc)
	drain()
	want := "made verified,picked 2,picked 0,unverified 0,saved,password 0"
	if s := strings.Join(got, ","); s != want {
		t.Errorf("got %s, want %s", s, want)
	}
}
