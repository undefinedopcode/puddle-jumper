package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/audio"
	"github.com/undefinedopcode/zeropoint/web"
	"github.com/undefinedopcode/zeropoint/web/nowplaying"
	"github.com/undefinedopcode/zeropoint/web/pip"
)

// Web panes: a page in a pane, beside the terminals, shown by zeropoint's
// own engine, with light scripting (menus, tabs, collapsing comments: not
// apps built by script). Its toolbar has Back, Forward, Reload (Stop
// while loading), the address and the reader view. One opens from the
// palette (Web Page), or a web link in a terminal with Ctrl+Shift+click
// (or its menu's Open in Web Pane); a link the page opens in a new window
// opens in a new web tab. Cookies and the HTTP cache are kept between
// runs, as a browser keeps them, and pages' localStorage under
// $XDG_DATA_HOME/puddle-jumper/web/storage; what scripts log goes to
// $XDG_STATE_HOME/puddle-jumper/web-console.log.

const (
	cmdWebPane  = "web-pane"
	cmdDevTools = "web-devtools"
)

// webPane is a leaf pane's page.
type webPane struct {
	z       *web.Zero
	addr    string // the address bar's text
	editing bool   // being typed in: the page's moves leave it alone
	theme   *zp.Theme
	dev     *web.DevTools // the console beside the page (F12)
}

var (
	iconGlobe   = lucide("globe")
	iconBack    = lucide("arrow-left")
	iconForward = lucide("arrow-right")
	iconReload  = lucide("rotate-cw")
	iconStop    = lucide("x")
	iconReader  = lucide("book-open")
)

// webFetcher is what web panes fetch with: one for them all, so they
// share cookies and the cache.
func (pj *jumper) webFetcher() web.Fetcher {
	if pj.webFetch == nil {
		pj.webFetch = web.NewBrowserFetcher("puddle-jumper")
		pj.applyUserAgent()
	}
	return pj.webFetch
}

// applyUserAgent gives the web panes' fetcher the user agent the
// settings ask for: from the next request, and the pages loaded after.
func (pj *jumper) applyUserAgent() {
	nf, ok := pj.webFetch.(*web.NetFetcher)
	if !ok {
		return
	}
	ua := ""
	if pj.settings != nil && pj.settings.PlainUserAgent {
		ua = web.PlainUserAgent
	}
	nf.SetUserAgent(ua)
}

// webStorageDir is where pages' localStorage is kept.
func webStorageDir() string {
	dir := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "puddle-jumper", "web", "storage")
}

var (
	consoleMu  sync.Mutex
	consoleOut *os.File
)

// webConsole writes what pages' scripts log to the console log (started
// afresh when it's grown past a megabyte).
func webConsole(level, msg string) {
	consoleMu.Lock()
	defer consoleMu.Unlock()
	if consoleOut == nil {
		dir := os.Getenv("XDG_STATE_HOME")
		if !filepath.IsAbs(dir) {
			home, err := os.UserHomeDir()
			if err != nil {
				return
			}
			dir = filepath.Join(home, ".local", "state")
		}
		path := filepath.Join(dir, "puddle-jumper", "web-console.log")
		if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
			return
		}
		flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
		if fi, err := os.Stat(path); err == nil && fi.Size() > 1<<20 {
			flags |= os.O_TRUNC
		}
		f, err := os.OpenFile(path, flags, 0o600)
		if err != nil {
			return
		}
		consoleOut = f
	}
	if len(msg) > 2000 {
		msg = msg[:2000] + "…"
	}
	fmt.Fprintf(consoleOut, "%s %s: %s\n", time.Now().Format("15:04:05"), level, msg)
}

// webAudio is the sound output pages' <audio> and <video> play through:
// the system's, else none (their time passes as it would, unheard).
// Tests make it none.
var webAudio = func() *audio.Mixer {
	if m, err := audio.Device(); err == nil {
		return m
	}
	return nil
}

// webMedia is what shows the pages' sound and video in the desktop's
// player controls and hears its media keys. Tests make it none.
var webMedia = func(pj *jumper) *nowplaying.Hub {
	return nowplaying.New("puddlejumper", "PuddleJumper", "puddle-jumper", pj.raisePage)
}

// nowPlaying is ZeroOptions.NowPlaying for the web panes.
func (pj *jumper) nowPlaying() func(*web.Zero, *web.Playing) {
	if pj.media == nil {
		pj.media = webMedia(pj)
	}
	if pj.media == nil {
		return nil
	}
	return pj.media.Changed
}

// raisePage shows the pane of engine z. It may be called on any
// goroutine.
func (pj *jumper) raisePage(z *web.Zero) {
	pj.post(func() {
		for _, w := range pj.spaces {
			for _, t := range w.tabs {
				for _, p := range t.root.leaves() {
					if p.web != nil && p.web.z == z {
						pj.goToTab(t.id)
						pj.win.Activate("")
						return
					}
				}
			}
		}
	})
}

// pictureInPicture opens a window for a page's video
// (ZeroOptions.PictureInPicture).
func (pj *jumper) pictureInPicture(p *web.PiP) {
	go pj.post(func() {
		if pj.app != nil {
			pip.Open(pj.app, *pj.theme, p, pj.raisePage)
		}
	})
}

// newWebPane is a pane showing loc ("": an empty page, to type an address
// into).
func (pj *jumper) newWebPane(loc string) *pane {
	notes := &webNotifier{pj: pj}
	z := web.NewZero(web.ZeroOptions{Fetcher: pj.webFetcher(), Theme: pj.theme, Dark: pageDark(pj.theme),
		Scripts: true, StorageDir: webStorageDir(), Console: webConsole, Audio: webAudio(),
		Capture: webCapture(), Permissions: pj.webPermissions(), Clipboard: pj.pageClipboard(), Notifier: notes, Gamepads: webGamepads(), Speech: webSpeech(), Recognizer: webRecognizer(), Credentials: webCredentials(), CredentialPrompt: pj.webCredentialPrompt(), ProtocolHandlers: pj.webProtocolHandlers(), NowPlaying: pj.nowPlaying(), PictureInPicture: pj.pictureInPicture, ChooseFiles: pj.chooseFiles})
	p := pj.webPaneFor(z)
	notes.setPane(p.id)
	if loc == "" {
		z.LoadHTML("", "about:blank")
	} else {
		p.web.addr = loc
		z.Load(loc)
	}
	return p
}

// webPaneFor is a pane showing engine z (a page already under way: a
// window a page's script opened).
func (pj *jumper) webPaneFor(z *web.Zero) *pane {
	p := &pane{id: pj.id("pane"), web: &webPane{z: z, theme: pj.theme}}
	p.web.dev = web.NewDevTools(p.id + ".dev")
	p.web.dev.Copy = func(s string) {
		if pj.app != nil {
			pj.app.SetClipboard(s)
		}
	}
	p.web.dev.Save = pj.saveTrace
	return p
}

// openWebTab opens a tab with a web pane after the current one.
func (pj *jumper) openWebTab(loc string) {
	pj.openWebPaneTab(pj.newWebPane(loc), loc)
}

// openWebPaneTab opens a tab with web pane p after the current one (its
// address loc).
func (pj *jumper) openWebPaneTab(p *pane, loc string) {
	w := pj.space()
	at := min(w.active+1, len(w.tabs))
	w.tabs = append(w.tabs[:at], append([]*tab{{id: pj.id("tab"), root: p, focus: p}}, w.tabs[at:]...)...)
	pj.show(at)
	if loc == "" {
		pj.focusTo = p.id + ".addr"
	}
}

// close stops what a leaf pane runs: its terminal or its page.
func (p *pane) close() {
	switch {
	case p.term != nil:
		p.term.Close()
	case p.web != nil:
		p.web.z.Close()
	}
}

// webTitle is a web pane's title: the page's, or its address.
func webTitle(p *pane) string {
	s := p.web.z.Status()
	switch {
	case s.Title != "":
		return s.Title
	case s.URL != "" && s.URL != "about:blank":
		return s.URL
	}
	return "New Page"
}

// webHost is the site a web pane shows (its header's second line).
func webHost(p *pane) string {
	u, err := url.Parse(p.web.z.Status().URL)
	if err != nil {
		return ""
	}
	switch u.Scheme {
	case "file":
		return shortDir(filepath.Dir(filepath.FromSlash(u.Path)))
	case "http", "https":
		return strings.TrimPrefix(u.Host, "www.")
	}
	return ""
}

// webBody is a web pane's toolbar and page.
func (pj *jumper) webBody(t *zp.Theme, p *pane) *zp.El {
	wp := p.web
	if wp.theme != pj.theme {
		wp.z.SetTheme(pj.theme)
		wp.z.SetDark(pageDark(pj.theme))
		wp.theme = pj.theme
	}
	s := wp.z.Status()
	if !wp.editing {
		wp.addr = s.URL
		if wp.addr == "about:blank" {
			wp.addr = ""
		}
	}
	button := func(what string, icon *zp.IconImage, tip string, on bool) *zp.El {
		return disable(zp.IconButton(t, p.id+"."+what, icon).Size(14).Tooltip(tip), !on)
	}
	reload := button("reload", iconReload, "Reload (F5)", s.URL != "" && s.URL != "about:blank")
	if s.Loading {
		reload = button("stop", iconStop, "Stop", true)
	}
	reader := button("reader", iconReader, "Reader view", wp.z.CanRead())
	if wp.z.Reader() {
		reader.Bg(t.Accent.WithAlpha(0.25)).Tooltip("Back to the page")
	}
	addr := zp.TextInput(t, p.id+".addr", wp.addr).Placeholder("Search or type an address").
		W(zp.Auto).Grow(1).MinW(zp.Px(0))
	bar := zp.Row(
		button("back", iconBack, "Back (Alt+Left)", s.CanBack),
		button("forward", iconForward, "Forward (Alt+Right)", s.CanForward),
		reload,
		addr,
		reader,
	).Align(zp.Center).Gap(4).Padding(2, 2, 4, 2)
	// Progress: a line under the bar while it loads.
	progress := zp.Row().H(zp.Px(2)).Shrink(0)
	if s.Loading {
		progress.Kids(zp.Row().W(zp.Pct(max(0.05, s.Progress) * 100)).H(zp.Px(2)).Bg(t.Accent))
	}
	view := zp.WebView(pj.theme, p.id, wp.z).Grow(1).H(zp.Px(0)).Radius(7).Clip()
	if pj.full.pane == p {
		view = zp.Col().Grow(1) // (it's over the window: webFullView)
	}
	if wp.dev != nil && wp.dev.Open {
		view = wp.dev.View(t, wp.z, view).H(zp.Px(0))
	}
	return zp.Col(bar, progress, view).Grow(1)
}

// webThumb is a web pane's preview in the sidebar.
func webThumb(t *zp.Theme, p *pane) *zp.El {
	return zp.Col(
		zp.Icon(iconGlobe, 20).Fg(t.TextDim),
		zp.Text(webTitle(p)).Size(10).Fg(t.TextDim).Ellipsis().MaxW(zp.Pct(90)),
	).Align(zp.Center).Justify(zp.Center).Gap(4).Grow(1).Bg(t.Window).Radius(4).Clip()
}

// address is what was typed in the address bar as a place to go: an
// address or a file, or else words to search for.
func address(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return ""
	case strings.Contains(s, "://"), strings.HasPrefix(s, "about:"),
		strings.HasPrefix(s, "/"), strings.HasPrefix(s, "~/"), strings.HasPrefix(s, "./"):
		return s
	case strings.HasPrefix(s, "localhost"):
		return "http://" + s
	}
	if !strings.ContainsAny(s, " \t") && strings.Contains(s, ".") {
		if _, err := os.Stat(s); err == nil {
			return s
		}
		return "https://" + s
	}
	return "https://html.duckduckgo.com/html/?q=" + url.QueryEscape(s)
}

// webPaneOf is the web pane an element ID is of (its view, or part of
// its toolbar).
func (pj *jumper) webPaneOf(id string) (*tab, *pane, string) {
	pid, part, _ := strings.Cut(id, ".")
	_, t, p := pj.paneOf(pid)
	if p == nil || p.web == nil || p.id != pid {
		return nil, nil, ""
	}
	return t, p, part
}

// toggleDevTools opens or closes the focused web pane's devtools.
func (pj *jumper) toggleDevTools() {
	if p := pj.focused(); p != nil && p.web != nil && p.web.dev != nil {
		p.web.dev.Toggle()
	}
}

// devToolsEvent gives the web panes' devtools their events: those of
// their own elements, where the focus is, and the focused pane's keys
// (Up and Down in the prompt).
func (pj *jumper) devToolsEvent(ev zp.Event) bool {
	id := ""
	switch e := ev.(type) {
	case zp.Click:
		id = e.ID
	case zp.TextChanged:
		id = e.ID
	case zp.Submit:
		id = e.ID
	case zp.Toggled:
		id = e.ID
	case zp.SplitChanged:
		id = e.ID
	case zp.Selected:
		id = e.ID
	case zp.Dismiss:
		id = e.ID
	case zp.TableEvent:
		id = e.ID
	case zp.Activated: // (the Elements tree's)
		id = e.ID
	case zp.ContextMenuOpened:
		id = e.ID
	case zp.Drag:
		id = e.ID
	case zp.FocusMoved:
		for _, s := range pj.spaces {
			for _, t := range s.tabs {
				for _, p := range t.root.leaves() {
					if p.web != nil && p.web.dev != nil {
						p.web.dev.Event(p.web.z, e)
					}
				}
			}
		}
		return false // others need it too
	case zp.KeyPress:
		if p := pj.focused(); p != nil && p.web != nil && p.web.dev != nil && p.web.dev.Open {
			return p.web.dev.Event(p.web.z, e)
		}
		return false
	default:
		return false
	}
	_, p, part := pj.webPaneOf(id)
	if p == nil || p.web.dev == nil || !strings.HasPrefix(part, "dev.") {
		return false
	}
	return p.web.dev.Event(p.web.z, ev)
}

// webEvent handles web panes' events; it reports whether ev was one.
func (pj *jumper) webEvent(ev zp.Event) bool {
	if pj.devToolsEvent(ev) || pj.webFullscreenEvent(ev) {
		return true
	}
	switch e := ev.(type) {
	case zp.Click:
		t, p, part := pj.webPaneOf(e.ID)
		if p == nil {
			return false
		}
		z := p.web.z
		switch part {
		case "back":
			z.Back()
		case "forward":
			z.Forward()
		case "reload":
			z.Reload()
		case "stop":
			z.Stop()
		case "reader":
			z.SetReader(!z.Reader())
		default:
			return false
		}
		p.web.editing = false
		pj.focus(t, p)
		return true
	case zp.TextChanged:
		_, p, part := pj.webPaneOf(e.ID)
		if p == nil || part != "addr" {
			return false
		}
		p.web.addr, p.web.editing = e.Text, true
		return true
	case zp.Submit:
		t, p, part := pj.webPaneOf(e.ID)
		if p == nil || part != "addr" {
			return false
		}
		if loc := address(e.Text); loc != "" {
			p.web.z.Load(loc)
			p.web.addr, p.web.editing = loc, false
			pj.focus(t, p)
		}
		return true
	case zp.SideButton: // the mouse's Back or Forward, which the page left
		_, p, _ := pj.webPaneOf(e.ID)
		if p == nil {
			return false
		}
		if e.Forward {
			p.web.z.Forward()
		} else {
			p.web.z.Back()
		}
		return true
	case zp.WebNavigated:
		_, p, _ := pj.webPaneOf(e.ID)
		if p == nil {
			return false
		}
		p.web.editing = false
		return true
	case zp.WebTitleChanged:
		_, p, _ := pj.webPaneOf(e.ID)
		if p == nil {
			return false
		}
		p.title = e.Title
		return true
	case zp.WebLoaded:
		_, p, _ := pj.webPaneOf(e.ID)
		return p != nil
	case zp.WebCloseRequested:
		// The page's script closed its window (one a script opened).
		t, p, _ := pj.webPaneOf(e.ID)
		if p == nil {
			return false
		}
		pj.closePane(t, p)
		return true
	case zp.WebOpenRequested:
		_, p, _ := pj.webPaneOf(e.ID)
		if p == nil {
			return false
		}
		if z, ok := e.Page.(*web.Zero); ok && e.NewWindow && z != nil {
			// A window the page's script opened: shown as it is, so the
			// page and it can still reach each other.
			np := pj.webPaneFor(z)
			if e.URL != "about:blank" {
				np.web.addr = e.URL
			}
			pj.openWebPaneTab(np, e.URL) // (not "": the address bar isn't focused)
			return true
		}
		u, err := url.Parse(e.URL)
		if err == nil && e.NewWindow && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "file") {
			pj.openWebTab(e.URL)
			return true
		}
		open := pj.browser
		if open == nil {
			open = openBrowser
		}
		pj.reportErr(open(e.URL))
		return true
	}
	return false
}

// webLink says whether a link is one a web pane shows.
func webLink(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https")
}

// savedURL is the page a web pane saves in the session.
func savedURL(p *pane) string {
	if u := p.web.z.Status().URL; u != "" {
		return u
	}
	return "about:blank"
}
