package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/highlight"
	"github.com/undefinedopcode/zeropoint/web"
)

func TestParseLoc(t *testing.T) {
	for _, c := range []struct {
		in        string
		path      string
		line, col int
	}{
		{"main.go", "main.go", 0, 0},
		{"src/main.go:12", "src/main.go", 12, 0},
		{"src/main.go:12:5", "src/main.go", 12, 5},
		{"'/tmp/a b.txt'", "/tmp/a b.txt", 0, 0},
		{"c:12:x", "c:12:x", 0, 0},
	} {
		if it := parseLoc(c.in); it.path != c.path || it.line != c.line || it.col != c.col {
			t.Errorf("%q: %+v", c.in, it)
		}
	}
}

func TestReadForView(t *testing.T) {
	d := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(d, name)
		os.WriteFile(p, data, 0o644)
		return p
	}
	r := readForView(write("main.go", []byte("package main\r\n\r\nfunc main() {}\r\n")))
	if r.err != "" || r.text != "package main\n\nfunc main() {}\n" || highlight.Name(r.syntax) != "Go" || r.language != "Go" {
		t.Fatalf("go: %+v", r)
	}
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 3, 2)))
	if r := readForView(write("dot.png", buf.Bytes())); r.image == nil {
		t.Fatalf("png: %+v", r)
	}
	if r := readForView(write("blob", []byte{1, 2, 0, 3})); !r.binary || r.size != 4 {
		t.Fatalf("binary: %+v", r)
	}
	os.Mkdir(filepath.Join(d, "sub"), 0o755)
	if r := readForView(d); !r.folder || !strings.Contains(r.text, "sub/") || !strings.Contains(r.text, "main.go") {
		t.Fatalf("folder: %+v", r)
	}
	if r := readForView(filepath.Join(d, "nope.txt")); !strings.Contains(r.err, "There's no nope.txt") {
		t.Fatalf("missing: %+v", r)
	}
	big := filepath.Join(d, "big.log")
	f, _ := os.Create(big)
	f.Truncate(qvLimit + 1) // sparse: nothing written
	f.Close()
	if r := readForView(big); !strings.Contains(r.err, "too big") {
		t.Fatalf("big: %+v", r)
	}
}

// qvJumper is a jumper with a tab whose pane is in dir, posts run by
// settle.
func qvJumper(t *testing.T, dir string) (*jumper, *pane, func()) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	p := pj.focused()
	p.cwd = dir
	settle := func() {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			select {
			case f := <-pj.posts:
				f()
			case <-time.After(20 * time.Millisecond):
				if !pj.qv.loading {
					return
				}
			}
		}
		t.Fatal("still loading")
	}
	return pj, p, settle
}

func TestQuickView(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "a.go"), []byte("package a\n"), 0o644)
	os.MkdirAll(filepath.Join(d, "src"), 0o755)
	os.WriteFile(filepath.Join(d, "src", "b.py"), []byte("print(1)\n"), 0o644)
	pj, p, settle := qvJumper(t, d)

	// The links a terminal lists: its files, at the one under the pointer.
	pj.qv.waiting = p.id
	pj.quickViewEvent(zp.TerminalLinks{ID: p.id, Pointer: 2, Links: []zp.TermLinkInfo{
		{URL: "a.go", File: true}, {URL: "https://x.y/"}, {URL: "src/b.py", File: true, Line: 1},
	}})
	settle()
	q := &pj.qv
	if !q.open || len(q.items) != 2 || q.at != 1 || q.name != "b.py" || q.dir != filepath.Join(d, "src") || q.language != "Python" {
		t.Fatalf("opened %+v", *q)
	}
	if pj.quickViewView() == nil {
		t.Fatal("no view")
	}
	// Right (a shortcut while it's open) goes on, round to the first.
	pj.quickViewEvent(zp.ShortcutPressed{ID: "qv.next"})
	settle()
	if q.at != 0 || q.name != "a.go" || q.text != "package a\n" {
		t.Fatalf("next %+v", *q)
	}
	pj.quickViewEvent(zp.Click{ID: "qv.prev"})
	settle()
	if q.at != 1 {
		t.Fatalf("prev: at %d", q.at)
	}
	// Open hands the file to its app.
	var opened string
	pj.browser = func(u string) error { opened = u; return nil }
	pj.quickViewEvent(zp.Click{ID: "qv.open"})
	if opened != "file://"+filepath.Join(d, "src", "b.py") {
		t.Fatalf("opened %q", opened)
	}
	// Esc (the modal's cancel) closes it.
	pj.quickViewEvent(zp.Click{ID: "qv"})
	if pj.qv.open {
		t.Fatal("not closed")
	}

	// No file links: a word in the status bar, nothing opened.
	pj.qv.waiting = p.id
	pj.quickViewEvent(zp.TerminalLinks{ID: p.id, Pointer: -1, Links: []zp.TermLinkInfo{{URL: "https://x.y/"}}})
	if pj.qv.open || !strings.Contains(pj.statusMsg, "No file paths") {
		t.Fatalf("no files: open %v, status %q", pj.qv.open, pj.statusMsg)
	}
	// Links listed for another pane, or not asked for, aren't Quick View's.
	if pj.quickViewEvent(zp.TerminalLinks{ID: p.id}) {
		t.Fatal("took links it didn't ask for")
	}
}

func TestTerminalLinkClicks(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "notes.md"), []byte("# hi\n"), 0o644)
	pj, p, settle := qvJumper(t, d)
	var opened []string
	pj.browser = func(u string) error { opened = append(opened, u); return nil }

	// Ctrl+click: a URL in the browser, a file in its app.
	pj.dispatch(zp.TerminalLink{ID: p.id, URL: "https://example.com/", Button: zp.ButtonLeft, Mods: zp.ModCtrl})
	pj.dispatch(zp.TerminalLink{ID: p.id, URL: "notes.md", File: true, Button: zp.ButtonLeft, Mods: zp.ModCtrl})
	if len(opened) != 2 || opened[0] != "https://example.com/" || opened[1] != "file://"+filepath.Join(d, "notes.md") {
		t.Fatalf("opened %q", opened)
	}
	if pj.qv.open {
		t.Fatal("Ctrl+click opened Quick View")
	}
	// A file that isn't there: said, not opened.
	pj.dispatch(zp.TerminalLink{ID: p.id, URL: "gone.txt", File: true, Button: zp.ButtonLeft, Mods: zp.ModCtrl})
	if len(opened) != 2 || !strings.Contains(pj.statusMsg, "no gone.txt") {
		t.Fatalf("opened %q, status %q", opened, pj.statusMsg)
	}
	// Ctrl+Shift+click: Quick View, at the line.
	pj.dispatch(zp.TerminalLink{ID: p.id, URL: "notes.md", File: true, Line: 1, Button: zp.ButtonLeft, Mods: zp.ModCtrl | zp.ModShift})
	settle()
	if !pj.qv.open || pj.qv.name != "notes.md" || pj.qv.items[0].line != 1 {
		t.Fatalf("quick view %+v", pj.qv)
	}
	pj.closeQuickView()

	// A right click on a link, then the menu's Quick View: that link.
	pj.dispatch(zp.TerminalLink{ID: p.id, URL: "notes.md", File: true, Button: zp.ButtonRight})
	pj.dispatch(zp.ContextMenuOpened{ID: p.id})
	pj.dispatch(zp.Click{ID: "tm.quickview"})
	settle()
	if !pj.qv.open || pj.qv.name != "notes.md" {
		t.Fatalf("menu's quick view %+v", pj.qv)
	}
	pj.closeQuickView()
	// The menu opened elsewhere afterwards forgets the link.
	pj.dispatch(zp.ContextMenuOpened{ID: p.id})
	if pj.menuLink != nil {
		t.Fatal("a stale link")
	}
}

// A tmux reached over ssh: its files aren't here, and Quick View says so.
func TestQuickViewTmuxOverSSH(t *testing.T) {
	pj, p, _ := qvJumper(t, t.TempDir())
	_, tb, _ := pj.paneOf(p.id)
	tb.tmux = &tmuxSession{host: "box"}
	pj.openQuickView(p, []qvItem{{path: "x.txt"}}, 0)
	if pj.qv.loading || !strings.Contains(pj.qv.err, "box") {
		t.Fatalf("tmux over ssh: %+v", pj.qv)
	}
	tb.tmux = nil
}

// Files from a Rex server: copied to a temporary folder to show (as a
// server on another computer's are), gone when Quick View closes; one
// too big isn't copied; on this computer's server, read where they are.
func TestQuickViewFromRex(t *testing.T) {
	srv := newRexServer(t)
	cache, _ := os.UserCacheDir()
	remote, err := os.MkdirTemp(cache, "pj-qv-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(remote) })
	os.WriteFile(filepath.Join(remote, "r.go"), []byte("package r\n"), 0o644)
	big, _ := os.Create(filepath.Join(remote, "big.bin"))
	big.Truncate(qvLimit + 1)
	big.Close()

	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachRex(srv.sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the session", func() bool { return len(w.tabs) == 1 && w.tabs[0].root.rexBlock != "" })
	s, p := pj.rex[0], w.tabs[0].root

	// As from another computer: copied.
	copyFrom := func(path string) {
		pj.qv = quickView{open: true, pane: p.id, items: []qvItem{{path: path}}, loading: true, done: -1, tmp: pj.qv.tmp}
		pj.qv.gen++
		pj.loadRemote(s, p, pj.qv.items[0], pj.qv.gen)
		pump(t, pj, "the copy", func() bool { return !pj.qv.loading })
	}
	copyFrom(filepath.Join(remote, "r.go"))
	q := &pj.qv
	if q.err != "" || q.text != "package r\n" || q.language != "Go" || !strings.HasPrefix(q.local, q.tmp) || q.host == "" {
		t.Fatalf("copied %+v", *q)
	}
	tmp := q.tmp
	copyFrom(filepath.Join(remote, "big.bin"))
	if !strings.Contains(q.err, "too big") {
		t.Fatalf("big: %+v", *q)
	}
	copyFrom(filepath.Join(remote, "nope"))
	if !strings.Contains(q.err, "Couldn't copy it") {
		t.Fatalf("missing: %+v", *q)
	}
	pj.closeQuickView()
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("the copies are left in %s", tmp)
	}

	// This computer's server: read in place.
	pj.openQuickView(p, []qvItem{{path: filepath.Join(remote, "r.go")}}, 0)
	pump(t, pj, "the read", func() bool { return !pj.qv.loading })
	if pj.qv.text != "package r\n" || pj.qv.local != filepath.Join(remote, "r.go") || pj.qv.tmp != "" {
		t.Fatalf("local server %+v", pj.qv)
	}
}

// Settings › Servers' Show Log: the log's end in Quick View, followed as
// it's written, paused on asking; closing goes back to the settings.
func TestQuickViewLog(t *testing.T) {
	d := t.TempDir()
	home(t)
	t.Setenv("XDG_STATE_HOME", d)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	pj.newSpace("A", "", "")
	log := filepath.Join(d, "atlantis", "server.log")
	os.MkdirAll(filepath.Dir(log), 0o755)
	// Over qvLogTail: only its end is read, from a line's start.
	var b strings.Builder
	for i := 0; b.Len() <= qvLogTail+1000; i++ {
		fmt.Fprintf(&b, "line %d of the server's log\n", i)
	}
	os.WriteFile(log, []byte(b.String()), 0o644)
	pj.settings.LocalServer = "atlantis"
	pj.openPrefs()
	pj.prefs.st.Page = "rex"
	pj.dispatch(zp.Click{ID: "set.local.log"})
	q := &pj.qv
	if !q.open || !q.log || !q.follow {
		t.Fatalf("not shown: %+v (err %q)", q, pj.local.err)
	}
	pump(t, pj, "the log", func() bool { return !pj.qv.loading })
	if q.from == 0 || !strings.HasPrefix(q.text, "line ") || int64(len(q.text)) > qvLogTail || !strings.HasSuffix(q.text, "server's log") {
		t.Fatalf("from %d, text %d bytes: %.40q…%q", q.from, len(q.text), q.text, q.text[max(0, len(q.text)-30):])
	}
	if v := pj.quickViewView(); v == nil {
		t.Fatal("no view")
	}
	// Written to: followed.
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("a new line\n")
	f.Close()
	pump(t, pj, "the new line", func() bool { return strings.HasSuffix(pj.qv.text, "a new line") })
	// Paused: not.
	pj.dispatch(zp.Click{ID: "qv.follow"})
	f, _ = os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("another\n")
	f.Close()
	time.Sleep(1500 * time.Millisecond)
	for len(pj.posts) > 0 {
		(<-pj.posts)()
	}
	if strings.HasSuffix(pj.qv.text, "another") {
		t.Fatal("followed while paused")
	}
	// Open hands it to its app; Esc closes, the settings still open.
	var opened string
	pj.browser = func(u string) error { opened = u; return nil }
	pj.dispatch(zp.Click{ID: "qv.open"})
	if opened != "file://"+log {
		t.Fatalf("opened %q", opened)
	}
	pj.dispatch(zp.Click{ID: "qv"})
	if pj.qv.open || !pj.prefs.open {
		t.Fatal("not back to the settings")
	}
}

func TestQuickViewMarkdown(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // the mode is saved
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "docs", "img"), 0o755)
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(d, "docs", "img", "shot one.png"), buf.Bytes(), 0o644)
	os.WriteFile(filepath.Join(d, "README.md"), []byte("# Hi\n\nSee [install](docs/INSTALL.md#steps) and [the web](https://e.com).\n"), 0o644)
	os.WriteFile(filepath.Join(d, "docs", "INSTALL.md"), []byte("![shot](img/shot%20one.png)\n\n![web](https://e.com/x.png)\n"), 0o644)
	pj, p, settle := qvJumper(t, d)

	pj.openQuickView(p, []qvItem{{path: "README.md"}}, 0)
	settle()
	q := &pj.qv
	if !q.markdown || !pj.qvRendered() {
		t.Fatalf("README.md: markdown %v, rendered %v", q.markdown, pj.qvRendered())
	}
	if pj.quickViewView() == nil {
		t.Fatal("no view")
	}
	// A web link: the browser.
	var opened string
	pj.browser = func(u string) error { opened = u; return nil }
	pj.quickViewEvent(zp.LinkClicked{ID: "qv.md", URL: "https://e.com"})
	if opened != "https://e.com" {
		t.Fatalf("web link opened %q", opened)
	}
	// A file beside it: shown in Quick View, its images loaded.
	pj.quickViewEvent(zp.LinkClicked{ID: "qv.md", URL: "docs/INSTALL.md#steps"})
	settle()
	if q.name != "INSTALL.md" || q.dir != filepath.Join(d, "docs") || len(q.back) != 1 {
		t.Fatalf("followed the link: %q in %q, back %d", q.name, q.dir, len(q.back))
	}
	if q.images["img/shot%20one.png"] == nil || len(q.images) != 1 {
		t.Fatalf("images %v: want the relative one alone", q.images)
	}
	// Back.
	pj.quickViewEvent(zp.Click{ID: "qv.back"})
	settle()
	if q.name != "README.md" || len(q.back) != 0 {
		t.Fatalf("back: %q, back %d", q.name, len(q.back))
	}
	// Source, remembered.
	pj.quickViewEvent(zp.Selected{ID: "qv.mode", Value: "source"})
	if pj.qvRendered() || !pj.settings.QuickViewSource {
		t.Fatal("chose Source: still rendered")
	}
	if pj.quickViewView() == nil {
		t.Fatal("no source view")
	}
}

func TestImageRefs(t *testing.T) {
	doc := "![a](a.png) ![b](<b c.png> \"t\") ![w](https://x/y.png) <img src=\"logo.gif\" width=1>\n\n[r]: ref.jpg\n[l]: other.md\n![a](a.png)"
	got := strings.Join(imageRefs(doc), ",")
	if got != "a.png,b c.png,logo.gif,ref.jpg" {
		t.Fatalf("refs %q", got)
	}
}

func TestQuickViewHTML(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "docs"), 0o755)
	os.WriteFile(filepath.Join(d, "index.html"), []byte(`<!doctype html><title>Index</title><link rel=stylesheet href="s.css">
<p>See <a href="docs/more.html#x">more</a> and <a href="https://e.com/">the web</a>.</p>`), 0o644)
	os.WriteFile(filepath.Join(d, "s.css"), []byte(`p { color: red }`), 0o644)
	os.WriteFile(filepath.Join(d, "docs", "more.html"), []byte(`<p id="x">More.</p>`), 0o644)
	pj, p, settle := qvJumper(t, d)

	pj.openQuickView(p, []qvItem{{path: "index.html"}}, 0)
	settle()
	q := &pj.qv
	if !q.html || !pj.qvRendered() || q.web == nil {
		t.Fatalf("index.html: html %v, rendered %v, engine %v", q.html, pj.qvRendered(), q.web != nil)
	}
	if !q.web.WaitLoaded(2 * time.Second) {
		t.Fatal("the page didn't load")
	}
	var s zp.WebState
	q.web.Update(&s)
	if s.Title != "Index" {
		t.Fatalf("title %q", s.Title)
	}
	if pj.quickViewView() == nil {
		t.Fatal("no view")
	}
	// A web link: the browser.
	var opened string
	pj.browser = func(u string) error { opened = u; return nil }
	pj.quickViewEvent(zp.WebOpenRequested{ID: "qv.web", URL: "https://e.com/"})
	if opened != "https://e.com/" {
		t.Fatalf("web link opened %q", opened)
	}
	// A file beside it (as the engine resolves it): shown in Quick View.
	old := q.web
	pj.quickViewEvent(zp.WebOpenRequested{ID: "qv.web", URL: fileURL(filepath.Join(d, "docs", "more.html")) + "#x"})
	settle()
	if q.name != "more.html" || q.dir != filepath.Join(d, "docs") || len(q.back) != 1 || q.web == nil || q.web == old {
		t.Fatalf("followed: %q in %q, back %d", q.name, q.dir, len(q.back))
	}
	// Source.
	pj.quickViewEvent(zp.Selected{ID: "qv.mode", Value: "source"})
	if pj.qvRendered() || pj.quickViewView() == nil {
		t.Fatal("Source")
	}
	pj.closeQuickView()
	if q.web != nil {
		t.Fatal("the page is still loaded after closing")
	}
}

func TestLocalOnly(t *testing.T) {
	u, _ := url.Parse("https://e.com/x.css")
	r, err := localOnly.Fetch(context.Background(), &web.Request{URL: u})
	if err != nil || r.Status != 403 {
		t.Fatalf("web fetch: %v %v", r, err)
	}
}

// A PDF shows as its pages, whatever the choice of source or rendered.
func TestQuickViewPDF(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	d := t.TempDir()
	pdf := "%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
		"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 300]>>endobj\n4 0 obj<</Title(Made)>>endobj\ntrailer<</Root 1 0 R/Info 4 0 R>>\n%%EOF"
	os.WriteFile(filepath.Join(d, "a.PDF"), []byte(pdf), 0o644)
	pj, p, settle := qvJumper(t, d)
	pj.settings.QuickViewSource = true
	pj.openQuickView(p, []qvItem{{path: "a.PDF"}}, 0)
	settle()
	q := &pj.qv
	if !q.pdf || !pj.qvRendered() || q.web == nil {
		t.Fatalf("pdf %v, rendered %v, engine %v, %s", q.pdf, pj.qvRendered(), q.web != nil, q.err)
	}
	if !q.web.WaitLoaded(20 * time.Second) { // (its engine's compiled, the first time)
		t.Fatal("it didn't load")
	}
	var s zp.WebState
	q.web.Update(&s)
	if s.Title != "Made" {
		t.Errorf("title %q", s.Title)
	}
	if pj.quickViewView() == nil {
		t.Fatal("no view")
	}
	pj.closeQuickView()
}
