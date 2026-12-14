package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/web"
)

// webPages serves pages from a map (nothing goes online, nothing is kept).
func webPages(m map[string]string) web.Fetcher {
	return web.FetcherFunc(func(ctx context.Context, r *web.Request) (*web.Response, error) {
		s, ok := m[r.URL.String()]
		if !ok {
			return &web.Response{URL: r.URL, Status: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &web.Response{URL: r.URL, Status: 200, ContentType: "text/html", Body: io.NopCloser(strings.NewReader(s))}, nil
	})
}

func webJumper(t *testing.T) *jumper {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // pages' localStorage
	pj := testJumper(t)
	pj.webFetch = webPages(map[string]string{
		"https://e.com/a": `<title>Page A</title><p>A, with <a href="/b">a link</a>.`,
		"https://e.com/b": `<title>Page B</title><p>B.`,
	})
	pj.spaces = []*workspace{{id: "w", name: "W"}}
	pj.theme = &zp.DarkTheme
	return pj
}

func loaded(t *testing.T, p *pane) zp.WebState {
	t.Helper()
	if !p.web.z.WaitLoaded(2 * time.Second) {
		t.Fatal("not loaded")
	}
	return p.web.z.Status()
}

func TestWebPane(t *testing.T) {
	pj := webJumper(t)
	pj.openWebTab("https://e.com/a")
	tb := pj.current()
	p := tb.focus
	if p.web == nil || len(pj.space().tabs) != 1 {
		t.Fatal("no web tab")
	}
	if s := loaded(t, p); s.Title != "Page A" {
		t.Fatalf("loaded %+v", s)
	}
	pj.webEvent(zp.WebTitleChanged{ID: p.id, Title: "Page A"})
	if tabTitle(tb) != "Page A" || webTitle(p) != "Page A" || webHost(p) != "e.com" {
		t.Errorf("titles: %q %q %q", tabTitle(tb), webTitle(p), webHost(p))
	}
	// Typing an address and Enter goes there.
	pj.webEvent(zp.TextChanged{ID: p.id + ".addr", Text: "e.com/b"})
	if !p.web.editing || p.web.addr != "e.com/b" {
		t.Fatal("typing didn't stick")
	}
	pj.webEvent(zp.Submit{ID: p.id + ".addr", Text: "e.com/b"})
	if s := loaded(t, p); s.Title != "Page B" || !s.CanBack {
		t.Fatalf("submitted: %+v", s)
	}
	pj.webEvent(zp.Click{ID: p.id + ".back"})
	if s := loaded(t, p); s.Title != "Page A" {
		t.Fatalf("back: %+v", s)
	}
	// The toolbar builds (the reader view isn't there for so little).
	if e := pj.webBody(pj.theme, p); e == nil || p.web.z.CanRead() {
		t.Error("toolbar")
	}
	// A new window's link opens a web tab; mail goes to the desktop.
	pj.webEvent(zp.WebOpenRequested{ID: p.id, URL: "https://e.com/b", NewWindow: true})
	if n := len(pj.space().tabs); n != 2 || pj.current().focus.web == nil {
		t.Fatalf("%d tabs", n)
	}
	// A window the page's script opened is shown as it is (the engine the
	// page has), and closes when its script closes it.
	pop := web.NewZero(web.ZeroOptions{})
	pj.webEvent(zp.WebOpenRequested{ID: p.id, URL: "https://e.com/pop", NewWindow: true, Page: pop})
	if n := len(pj.space().tabs); n != 3 || pj.current().focus.web == nil || pj.current().focus.web.z != pop {
		t.Fatalf("popup: %d tabs", n)
	}
	pj.webEvent(zp.WebCloseRequested{ID: pj.current().focus.id})
	if n := len(pj.space().tabs); n != 2 {
		t.Fatalf("popup closed: %d tabs", n)
	}
	var opened string
	pj.browser = func(u string) error { opened = u; return nil }
	pj.webEvent(zp.WebOpenRequested{ID: p.id, URL: "mailto:x@e.com"})
	if opened != "mailto:x@e.com" {
		t.Errorf("mailto opened %q", opened)
	}
	// Saved in the session, and reopened from it.
	loaded(t, pj.current().focus)
	n := pj.saveNode(pj.current().root)
	if n.URL != "https://e.com/b" || n.Dir != "" {
		t.Fatalf("saved %+v", n)
	}
	r := pj.restoreNode(n)
	if r == nil || r.web == nil || loaded(t, r).Title != "Page B" {
		t.Fatal("not restored")
	}
	r.close()
	pj.closeTab(pj.current())
	if len(pj.space().tabs) != 1 {
		t.Error("tab didn't close")
	}
}

func TestWebPaneFromTerminalLink(t *testing.T) {
	pj := webJumper(t)
	pj.openWebTab("")
	term := pj.current().focus
	// Ctrl+Shift+click on a web link in a terminal opens a web tab.
	pj.terminalLink(zp.TerminalLink{ID: term.id, URL: "https://e.com/a", Button: zp.ButtonLeft, Mods: zp.ModCtrl | zp.ModShift})
	if len(pj.space().tabs) != 2 || loaded(t, pj.current().focus).Title != "Page A" {
		t.Fatal("not opened in a web pane")
	}
}

func TestAddress(t *testing.T) {
	for in, want := range map[string]string{
		"":                   "",
		"https://e.com/x":    "https://e.com/x",
		"example.org":        "https://example.org",
		"localhost:8080/a":   "http://localhost:8080/a",
		"/tmp/page.html":     "/tmp/page.html",
		"about:blank":        "about:blank",
		"how do otters swim": "https://html.duckduckgo.com/html/?q=how+do+otters+swim",
		"golang":             "https://html.duckduckgo.com/html/?q=golang",
	} {
		if got := address(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// F12 (the devtools command) opens the focused web pane's console
// beside its page; its prompt runs what's typed; its close button and
// the command again close it.
func TestWebPaneDevTools(t *testing.T) {
	pj := webJumper(t)
	pj.openWebTab("https://e.com/a")
	p := pj.current().focus
	loaded(t, p)
	dev := p.web.dev
	if dev == nil || dev.Open {
		t.Fatal("devtools open at first")
	}
	found := false
	for _, s := range shortcuts {
		if s.ID == cmdDevTools && s.Key == web.KeyF12 {
			found = true
		}
	}
	if !found {
		t.Error("F12 isn't the devtools' key")
	}
	pj.command(cmdDevTools)
	if !dev.Open {
		t.Fatal("the command didn't open devtools")
	}
	if e := pj.webBody(pj.theme, p); e == nil {
		t.Fatal("no body")
	}
	pj.webEvent(zp.TextChanged{ID: p.id + ".dev.prompt", Text: "1 + 1"})
	if !pj.webEvent(zp.Submit{ID: p.id + ".dev.prompt", Text: "1 + 1"}) {
		t.Fatal("the prompt's Enter wasn't taken")
	}
	ran := false
	for _, l := range p.web.z.ConsoleSince(0) {
		if l.Level == "input" && l.Text == "1 + 1" {
			ran = true
		}
	}
	if !ran {
		t.Errorf("the prompt didn't run: %+v", p.web.z.ConsoleSince(0))
	}
	pj.webEvent(zp.Click{ID: p.id + ".dev.close"})
	if dev.Open {
		t.Error("close didn't close it")
	}
	pj.command(cmdDevTools)
	pj.command(cmdDevTools)
	if dev.Open {
		t.Error("the command twice left it open")
	}
}
