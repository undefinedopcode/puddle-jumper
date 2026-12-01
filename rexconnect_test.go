package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

// New Rex Tab: an address, the server's sessions to pick from (a new one
// first), the address remembered; picking a session attached to shows it.
// Then renaming and ending the session from the Servers menu's dialogs.
func TestRexConnect(t *testing.T) {
	home(t)
	ep := rexTestServer(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}

	pj.newRexTab()
	if d := pj.rexConnect; d == nil || d.stage != "address" || d.addr != "unix:" {
		t.Fatalf("dialog %+v", d)
	}
	pj.rexConnectEvent(zp.TextChanged{ID: "rexc.addr", Text: ep.Socket})
	pj.rexConnectEvent(zp.Click{ID: "rexc.connect"})
	pump(t, pj, "the sessions", func() bool { return pj.rexConnect.stage == "pick" })
	if len(pj.rexConnect.sessions) != 0 {
		t.Fatalf("sessions %+v", pj.rexConnect.sessions)
	}
	pj.rexConnectEvent(zp.Click{ID: "rexc.open"})
	if pj.rexConnect != nil || pj.settings.LastRexServer != ep.Socket || pj.file.LastRexServer != ep.Socket {
		t.Fatalf("dialog %+v, last %q", pj.rexConnect, pj.settings.LastRexServer)
	}
	pump(t, pj, "the session's tab", func() bool { return len(w.tabs) == 1 && w.tabs[0].root != nil })
	s := pj.rex[0]

	// Again: the session's listed; picking it shows its tab, no second
	// attachment.
	pj.newRexTab()
	if pj.rexConnect.addr != ep.Socket {
		t.Fatalf("last address %q", pj.rexConnect.addr)
	}
	pj.rexConnectEvent(zp.Submit{ID: "rexc.addr"})
	pump(t, pj, "the sessions again", func() bool { return pj.rexConnect.stage == "pick" })
	if l := pj.rexConnect.sessions; len(l) != 1 || l[0].id != s.id {
		t.Fatalf("sessions %+v", l)
	}
	pj.rexConnectEvent(zp.Selected{ID: "rexc.pick", Value: s.id})
	pj.rexConnectEvent(zp.Click{ID: "rexc.open"})
	if len(pj.rex) != 1 || len(w.tabs) != 1 {
		t.Fatalf("sessions %d, tabs %d", len(pj.rex), len(w.tabs))
	}

	// The Servers menu has the current session's items.
	pj.show(0)
	m := pj.serversMenu(func(id, label string, run func()) zp.MenuBarItem {
		return zp.MenuBarItem{ID: id, Label: label}
	})
	var ids []string
	for _, it := range m.Items {
		ids = append(ids, it.ID)
	}
	if got := strings.Join(ids, " "); !strings.Contains(got, "srv.detach srv.rename srv.end") {
		t.Fatalf("menu %s", got)
	}

	// Renamed: the server's view brings the new name.
	pj.rexRenaming = &rexRename{s: s, text: s.label}
	pj.rexSessionEvent(zp.TextChanged{ID: "rexrename.text", Text: "work"})
	pj.rexSessionEvent(zp.Click{ID: "rexrename.ok"})
	pump(t, pj, "the new name", func() bool { return s.label == "work" })
	if d := s.detail(); !strings.Contains(d, "work") {
		t.Fatalf("detail %q", d)
	}

	// Ended, on asking.
	pj.rexEnding = s
	pj.rexSessionEvent(zp.Click{ID: "rexend.ok"})
	pump(t, pj, "the end", func() bool { return len(pj.rex) == 0 && len(w.tabs) == 0 })
}

// A certificate the system doesn't trust is offered; trusted, the server
// is tried again (this one isn't a Rex server: it fails, saying why).
func TestRexConnectTrust(t *testing.T) {
	home(t)
	hs := httptest.NewTLSServer(http.NotFoundHandler())
	defer hs.Close()
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	pj.spaces = []*workspace{{id: "w", name: "W"}}
	pj.chooseRexSession(hs.URL, "Test box")
	pump(t, pj, "the certificate", func() bool { return pj.rexConnect.stage != "connecting" })
	d := pj.rexConnect
	if d.stage != "untrusted" || d.untrusted == nil || d.name != "Test box" {
		t.Fatalf("stage %q: %s", d.stage, d.err)
	}
	pj.rexConnectView() // draws
	u := d.untrusted
	pj.rexConnectEvent(zp.Click{ID: "rexc.trust"})
	if pj.trust().Trusted(u.Host) != u.SHA256 {
		t.Fatal("not trusted")
	}
	pump(t, pj, "the retry", func() bool { return d.stage != "connecting" })
	if d.stage != "failed" || d.err == "" {
		t.Fatalf("stage %q", d.stage)
	}
	pj.rexConnectView()
	pj.rexConnectEvent(zp.Click{ID: "rexc.back"})
	if d.stage != "address" {
		t.Fatalf("stage %q", d.stage)
	}
	pj.rexConnectEvent(zp.Click{ID: "rexc.cancel"})
	if pj.rexConnect != nil {
		t.Fatal("still open")
	}
}

// Settings › Servers: added, edited, deleted; the menu lists them, and a
// card's menu offers a new session on each Rex one.
func TestServersPage(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.spaces = []*workspace{{id: "w", name: "W"}}
	pj.openPrefs()
	pj.prefs.st.Page = "servers"
	pj.prefsView()
	pj.prefsEvent(zp.Click{ID: "set.srv.add"})
	pj.prefsEvent(zp.TextChanged{ID: "set.srv.name", Text: "Box"})
	pj.prefsEvent(zp.TextChanged{ID: "set.srv.addr", Text: " http://box:51433 "})
	pj.prefsView()
	pj.prefsEvent(zp.Click{ID: "set.srv.add"})
	pj.prefsEvent(zp.Selected{ID: "set.srv.kind", Value: "tmux"})
	pj.prefsEvent(zp.TextChanged{ID: "set.srv.addr", Text: "me@host"})
	pj.prefsEvent(zp.TextChanged{ID: "set.srv.session", Text: "work"})
	pj.prefsView()
	l := pj.settings.Servers
	if len(l) != 2 || l[0].Name != "Box" || l[0].Address != "http://box:51433" || l[0].Kind != "rex" ||
		l[1].Kind != "tmux" || l[1].displayName() != "me@host: work" {
		t.Fatalf("servers %+v", l)
	}
	m := pj.serversMenu(func(id, label string, run func()) zp.MenuBarItem { return zp.MenuBarItem{ID: id, Label: label} })
	if m.Items[0].Label != "Box" || m.Items[1].Label != "me@host: work  (tmux)" {
		t.Fatalf("menu %+v", m.Items)
	}
	if n := len(pj.rexNewOn(&tab{})); n != 1 {
		t.Fatalf("%d New Rex Session items", n)
	}
	pj.prefsEvent(zp.Selected{ID: "set.srv", Value: l[0].ID})
	pj.prefsEvent(zp.Click{ID: "set.srv.delete"})
	if l := pj.settings.Servers; len(l) != 1 || l[0].Kind != "tmux" {
		t.Fatalf("after delete %+v", l)
	}
	pj.closePrefs()
	again, _, err := loadSettings()
	if err != nil || len(again.Servers) != 1 {
		t.Fatalf("saved %+v: %v", again.Servers, err)
	}
}
