package main

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/undefinedopcode/zeropoint/web"
)

// webCredentials keep pages' passwords and passkeys: the desktop
// keyring's (nil without one, and pages see no navigator.credentials).
// Tests make it none.
var webCredentials = sync.OnceValue(web.SystemCredentials)

// webFingerprint verifies the person for passkeys: the fingerprint
// reader's (fprintd's, with a finger enrolled), or nil. Tests make it
// none.
var webFingerprint = sync.OnceValue(web.SystemFingerprint)

// credPrompt asks the person, in the prompt panel, before a page's
// password or passkey is kept or used; a passkey a page wants the person
// verified for asks for their fingerprint after (when there's a reader).
type credPrompt struct {
	pj    *jumper
	print web.Fingerprint
}

func (pj *jumper) webCredentialPrompt() web.CredentialPrompt {
	return &credPrompt{pj: pj, print: webFingerprint()}
}

func (c *credPrompt) Verifies() bool { return c.print != nil }

// ask asks q, on the app's goroutine, once no other question's open (a
// minute at most: then it's cancelled).
func (c *credPrompt) ask(q question) {
	deadline := time.Now().Add(time.Minute)
	var try func()
	try = func() {
		if c.pj.prompt == nil && c.pj.ask(q) {
			return
		}
		if time.Now().After(deadline) {
			q.cancelled()
			return
		}
		time.AfterFunc(500*time.Millisecond, func() { c.pj.post(try) })
	}
	c.pj.post(try)
}

// siteName: "example.com".
func siteName(origin string) string {
	if u, err := url.Parse(origin); err == nil && u.Host != "" {
		return strings.TrimPrefix(u.Hostname(), "www.")
	}
	return origin
}

func (c *credPrompt) KeepPassword(origin string, p web.SavedPassword, answer func(bool)) {
	c.ask(question{title: "Save the password for " + p.ID + " on " + siteName(origin) + "?", note: "In the desktop keyring", pick: true,
		items: []promptItem{{id: "save", title: "Save Password"}, {id: "no", title: "Not Now"}}, selected: "save",
		done: func(_, id string) { answer(id == "save") }, cancelled: func() { answer(false) }})
}

func (c *credPrompt) PickPassword(origin string, choices []web.SavedPassword, answer func(int)) {
	items := make([]promptItem, 0, len(choices)+1)
	for i, p := range choices {
		items = append(items, promptItem{id: strconv.Itoa(i), title: p.ID, subtitle: p.Name})
	}
	items = append(items, promptItem{id: "no", title: "Don't Sign In"})
	c.ask(question{title: "Sign in to " + siteName(origin) + " with a saved password?", pick: true, items: items, selected: "0",
		done: func(_, id string) {
			i, err := strconv.Atoi(id)
			if err != nil {
				i = -1
			}
			answer(i)
		}, cancelled: func() { answer(-1) }})
}

func (c *credPrompt) NewPasskey(origin string, p web.Passkey, verify bool, answer func(ok, verified bool)) {
	who := p.UserName
	if p.DisplayName != "" && p.DisplayName != p.UserName {
		who = p.DisplayName + " (" + p.UserName + ")"
	}
	c.ask(question{title: "Create a passkey for " + who + " on " + p.RPID + "?", note: siteName(origin) + " asks; kept in the desktop keyring", pick: true,
		items: []promptItem{{id: "create", title: "Create Passkey"}, {id: "no", title: "Cancel"}}, selected: "create",
		done: func(_, id string) {
			if id != "create" {
				answer(false, false)
				return
			}
			c.verify(verify, func(ok, verified bool) { answer(ok, verified) })
		}, cancelled: func() { answer(false, false) }})
}

func (c *credPrompt) PickPasskey(origin, rpID string, choices []web.Passkey, verify bool, answer func(int, bool)) {
	if len(choices) == 0 {
		c.ask(question{title: "There's no passkey for " + rpID + " here", note: siteName(origin) + " asked for one", pick: true,
			items: []promptItem{{id: "ok", title: "OK"}}, done: func(string, string) { answer(-1, false) }, cancelled: func() { answer(-1, false) }})
		return
	}
	items := make([]promptItem, 0, len(choices)+1)
	for i, p := range choices {
		items = append(items, promptItem{id: strconv.Itoa(i), title: p.UserName, subtitle: p.DisplayName})
	}
	items = append(items, promptItem{id: "no", title: "Cancel"})
	c.ask(question{title: "Sign in to " + rpID + " with a passkey?", note: siteName(origin) + " asks", pick: true, items: items, selected: "0",
		done: func(_, id string) {
			i, err := strconv.Atoi(id)
			if err != nil {
				answer(-1, false)
				return
			}
			c.verify(verify, func(ok, verified bool) {
				if !ok {
					i = -1
				}
				answer(i, verified)
			})
		}, cancelled: func() { answer(-1, false) }})
}

// verify asks for the person's fingerprint, when the page wants them
// verified and there's a reader: one that isn't theirs (or Cancel) is
// no. Without a reader (or need), picking was enough, unverified.
func (c *credPrompt) verify(want bool, answer func(ok, verified bool)) {
	if !want || c.print == nil {
		answer(true, false)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	var once sync.Once
	finish := func(ok bool) {
		once.Do(func() {
			cancel()
			answer(ok, ok)
		})
	}
	q := question{title: "Touch the fingerprint reader", note: "To confirm it's you", pick: true,
		items: []promptItem{{id: "no", title: "Cancel"}},
		done:  func(string, string) { finish(false) }, cancelled: func() { finish(false) }}
	c.ask(q)
	go func() {
		matched, _ := c.print.Verify(ctx, func(s string) {
			if s == "verify-retry-scan" || s == "verify-swipe-too-short" || s == "verify-finger-not-centered" || s == "verify-remove-and-retry" {
				c.pj.post(func() {
					if p := c.pj.prompt; p != nil && p.title == q.title {
						p.note = "Try again"
					}
				})
			}
		})
		c.pj.post(func() {
			if p := c.pj.prompt; p != nil && p.local != nil && p.title == q.title {
				c.pj.prompt = nil
				c.pj.refocus()
			}
			finish(matched)
		})
	}()
}
