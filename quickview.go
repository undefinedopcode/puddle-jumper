package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/highlight"
	"github.com/undefinedopcode/zeropoint/web"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Quick View shows the files a terminal mentions, as Rex's Quick Look
// does: Ctrl+Shift+Y opens on the path selected, else on the file link
// under the pointer (or the last one shown), and Left and Right step
// through the others; Ctrl+Shift+click, or Quick View in the terminal's
// menu, shows one. Text is shown with its syntax coloured in the pane's
// colour scheme, at the line a "file:12" link names; images as images;
// PDFs and web pages as they look; a folder as its listing. A file on a Rex server is copied here first (to
// a temporary folder, gone when Quick View closes).

const cmdQuickView = "quick-view"

// qvLimit is the largest file Quick View shows (or copies from a server
// to show).
const qvLimit = 16 << 20

// qvPDFLimit is the largest PDF: they're read a page at a time, and
// scanned ones are large.
const qvPDFLimit = 200 << 20

func qvLimitOf(path string) int64 {
	if isPDF(path) {
		return qvPDFLimit
	}
	return qvLimit
}

// qvLogTail is how much of a log's end Quick View shows.
const qvLogTail = 2 << 20

// qvItem is a file to show: a path as the terminal shows it, and the line
// and column after it.
type qvItem struct {
	path      string
	line, col int
}

// quickView is Quick View's state.
type quickView struct {
	open    bool
	pane    string // the pane whose files they are
	items   []qvItem
	at      int
	waiting string // a pane whose links were asked for

	// The item shown, as loaded.
	gen      int // counts loads: a late one is dropped
	loading  bool
	done     float64 // a copy's progress, 0..1 (-1: not known)
	err      string
	name     string // its name, folder and server, for the header
	dir      string
	host     string
	local    string // where it is here (copied, for a server's)
	text     string // text, or a folder's listing
	syntax   zp.Syntax
	image    *zp.ImageData
	size     int64
	binary   bool
	folder   bool
	tmp      string // the folder copies go in
	cancel   context.CancelFunc
	copied   bool // the path was copied: the button says so
	language string

	// Markdown is shown rendered (unless Settings.QuickViewSource), its
	// images (relative ones, loaded with it) by their sources as written.
	markdown bool
	images   map[string]*zp.ImageData
	// A web page (HTML) is shown rendered too, by web: its engine.
	html bool
	web  *web.Zero
	// A PDF is shown by the engine as well (html is set too); it has no
	// source to show.
	pdf bool
	// webTheme is the theme the page was given (its colours for what
	// the page leaves unset).
	webTheme *zp.Theme
	// back are where Quick View was before following a link in a
	// document: Back returns there.
	back []qvPlace

	// A log (Settings › Servers' Show Log): this computer's file, not a
	// pane's; its end shown (from: the bytes before it left out), and
	// followed as it grows, unless paused.
	log    bool
	follow bool
	from   int64
	watch  int // the follow loop's, so an old one stops
}

// qvPlace is where Quick View was: its items, and the one shown.
type qvPlace struct {
	items []qvItem
	at    int
}

// quickViewCmd opens Quick View on the focused pane, or closes it.
func (pj *jumper) quickViewCmd() {
	if pj.qv.open {
		pj.closeQuickView()
		return
	}
	p := pj.focused()
	if p == nil || p.term == nil {
		return
	}
	if sel := strings.TrimSpace(p.term.Selection()); sel != "" && !strings.ContainsAny(sel, "\r\n") {
		pj.openQuickView(p, []qvItem{parseLoc(sel)}, 0)
		return
	}
	if pj.win == nil {
		return
	}
	pj.qv.waiting = p.id
	pj.win.ListLinks(p.id)
}

// parseLoc splits "path:line:col" (as compilers print), a selection's.
func parseLoc(s string) qvItem {
	s = strings.Trim(s, "\"'`")
	it := qvItem{path: s}
	for i := 0; i < 2; i++ {
		j := strings.LastIndexByte(it.path, ':')
		if j < 0 {
			break
		}
		n, err := strconv.Atoi(it.path[j+1:])
		if err != nil || n <= 0 {
			break
		}
		it.col, it.line, it.path = it.line, n, it.path[:j]
	}
	return it
}

// linksListed opens Quick View on the file links a pane shows: at the one
// under the pointer, else the last (the nearest the prompt).
func (pj *jumper) linksListed(e zp.TerminalLinks) {
	if e.ID != pj.qv.waiting {
		return
	}
	pj.qv.waiting = ""
	_, _, p := pj.paneOf(e.ID)
	if p == nil {
		return
	}
	var items []qvItem
	at := -1
	for i, l := range e.Links {
		if !l.File {
			continue
		}
		if i == e.Pointer {
			at = len(items)
		}
		items = append(items, qvItem{path: l.URL, line: l.Line, col: l.Col})
	}
	if len(items) == 0 {
		pj.showStatus("No file paths shown in this terminal: select one, then Quick View", 5*time.Second)
		return
	}
	if at < 0 {
		at = len(items) - 1
	}
	pj.openQuickView(p, items, at)
}

func (pj *jumper) openQuickView(p *pane, items []qvItem, at int) {
	tmp := pj.qv.tmp
	pj.qv = quickView{open: true, pane: p.id, items: items, at: at, tmp: tmp}
	if pj.win != nil {
		pj.win.SetShortcuts(append([]zp.Shortcut{
			{ID: "qv.prev", Key: zp.KeyLeft}, {ID: "qv.next", Key: zp.KeyRight},
		}, shortcuts...))
	}
	pj.loadQuickView()
}

func (pj *jumper) closeQuickView() {
	if c := pj.qv.cancel; c != nil {
		c()
	}
	pj.qv.stopPage()
	if pj.qv.tmp != "" {
		os.RemoveAll(pj.qv.tmp)
	}
	log := pj.qv.log
	pj.qv = quickView{}
	if pj.win != nil {
		pj.win.SetShortcuts(shortcuts)
	}
	if log && pj.prefs.open {
		return // back to the settings
	}
	pj.refocus()
}

// openLogView shows a log in Quick View: its end, followed as it grows.
func (pj *jumper) openLogView(path string) {
	pj.qv = quickView{open: true, items: []qvItem{{path: path}}, log: true, follow: true, watch: pj.qv.watch + 1}
	pj.loadQuickView()
	pj.followLog(pj.qv.watch)
}

// followLog reads the log again each second it's grown (or shrunk: a new
// one), while it's shown and followed.
func (pj *jumper) followLog(watch int) {
	time.AfterFunc(time.Second, func() {
		pj.post(func() {
			q := &pj.qv
			if !q.open || !q.log || q.watch != watch {
				return
			}
			pj.followLog(watch)
			if !q.follow || q.loading || q.local == "" {
				return
			}
			if st, err := os.Stat(q.local); err == nil && st.Size() != q.size {
				gen, path := q.gen, q.local
				go func() {
					r := readLog(path)
					pj.post(func() { pj.qvLoaded(gen, r) })
				}()
			}
		})
	})
}

// step shows the item d away, round the ends.
func (pj *jumper) step(d int) {
	q := &pj.qv
	if n := len(q.items); n > 1 {
		q.at = (q.at + d + n) % n
		pj.loadQuickView()
	}
}

// loadQuickView loads the item shown: from this computer's files, or a
// copy of a Rex server's.
func (pj *jumper) loadQuickView() {
	q := &pj.qv
	if q.cancel != nil {
		q.cancel()
	}
	q.stopPage()
	it := q.items[q.at]
	q.gen++
	gen := q.gen
	keep := quickView{open: true, pane: q.pane, items: q.items, at: q.at, gen: gen, tmp: q.tmp, loading: true, done: -1,
		log: q.log, follow: q.follow, watch: q.watch, back: q.back}
	keep.name, keep.dir = filepath.Base(it.path), filepath.Dir(it.path)
	*q = keep
	finish := func(r quickView) { pj.post(func() { pj.qvLoaded(gen, r) }) }
	if q.log {
		go func() { finish(readLog(it.path)) }()
		return
	}
	_, t, p := pj.paneOf(q.pane)
	if p == nil {
		q.loading, q.err = false, "The terminal has closed."
		return
	}
	if t != nil && t.tmux != nil && t.tmux.host != "" {
		q.loading, q.err = false, "Files on "+t.tmux.host+" can't be shown: its tmux is reached over ssh."
		return
	}
	read := func(dir string) {
		path := expandHome(it.path)
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		q.dir = filepath.Dir(path)
		go func() {
			r := readForView(path)
			r.name, r.dir = filepath.Base(path), filepath.Dir(path)
			finish(r)
		}()
	}
	switch s := pj.rexOfPane(p); {
	case s != nil && !s.isLocal():
		pj.loadRemote(s, p, it, gen)
	case s != nil: // this computer's server: where it says the pane is
		s.paneDir(p, func(dir string) {
			if pj.qv.gen == gen {
				read(dir)
			}
		})
	default:
		read(dirOf(p))
	}
}

// qvLoaded shows a load's result, unless another load followed it.
func (pj *jumper) qvLoaded(gen int, r quickView) {
	if pj.qv.gen != gen || !pj.qv.open {
		return
	}
	r.open, r.pane, r.items, r.at, r.gen, r.tmp = true, pj.qv.pane, pj.qv.items, pj.qv.at, gen, pj.qv.tmp
	r.log, r.follow, r.watch, r.back = pj.qv.log, pj.qv.follow, pj.qv.watch, pj.qv.back
	if r.name == "" { // as the header had it
		r.name = pj.qv.name
	}
	if r.dir == "" {
		r.dir = pj.qv.dir
	}
	if r.host == "" {
		r.host = pj.qv.host
	}
	pj.qv = r
	if r.html && r.err == "" {
		pj.qv.qvPage()
	}
}

// loadRemote copies a file from a Rex server, then shows the copy.
func (pj *jumper) loadRemote(s *rexSession, p *pane, it qvItem, gen int) {
	finish := func(r quickView) { pj.post(func() { pj.qvLoaded(gen, r) }) }
	q := &pj.qv
	host := rexDisplay(s.addr)
	q.host = host
	c := s.conn
	if c == nil {
		q.loading, q.err = false, host+" isn't connected."
		return
	}
	if q.tmp == "" {
		dir, err := os.MkdirTemp("", "puddle-jumper-quickview-")
		if err != nil {
			q.loading, q.err = false, "Can't make a folder to copy it into: "+err.Error()
			return
		}
		q.tmp = dir
	}
	ctx, cancel := context.WithCancel(context.Background())
	q.cancel = cancel
	tmp, session := q.tmp, s.id
	s.paneDir(p, func(dir string) {
		if pj.qv.gen != gen {
			cancel()
			return
		}
		if dir != "" && !strings.HasPrefix(it.path, "/") && !strings.HasPrefix(it.path, "~") {
			pj.qv.dir = filepath.Dir(filepath.Join(dir, it.path)) // where it is there
		}
		go func() {
			defer cancel()
			into, err := os.MkdirTemp(tmp, "item-")
			if err != nil {
				finish(quickView{err: "Can't copy it here: " + err.Error()})
				return
			}
			tooBig := false
			last := time.Now()
			limit := qvLimitOf(it.path)
			progress := func(done, total int64) {
				if total > limit {
					tooBig = true
					cancel()
					return
				}
				if total > 0 && time.Since(last) > 100*time.Millisecond {
					last = time.Now()
					pj.post(func() {
						if pj.qv.gen == gen {
							pj.qv.done = float64(done) / float64(total)
						}
					})
				}
			}
			placed, err := rex.Download(ctx, c, session, dir, []string{it.path}, into, progress)
			var r quickView
			switch {
			case tooBig:
				r = quickView{err: "It's too big to show here (over " + sizeText(limit) + "). Open copies it to Downloads."}
			case err != nil:
				r = quickView{err: "Couldn't copy it from " + host + ": " + err.Error()}
			case len(placed) != 1:
				r = quickView{err: "That names " + strconv.Itoa(len(placed)) + " files on " + host + "."}
			default:
				r = readForView(placed[0])
				if r.markdown { // its images, from beside it there
					r.images = remoteImages(ctx, c, session, dir, path.Dir(it.path), r.text, into)
				}
			}
			finish(r)
		}()
	})
}

// readLog reads a log's end for showing: its last qvLogTail bytes, from a
// line's start.
func readLog(path string) quickView {
	r := quickView{local: path, name: filepath.Base(path), dir: filepath.Dir(path)}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			r.err = "There's no log yet: " + path + "."
		} else {
			r.err = err.Error()
		}
		return r
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		r.err = err.Error()
		return r
	}
	r.size = st.Size()
	if r.size > qvLogTail {
		r.from = r.size - qvLogTail
	}
	data := make([]byte, r.size-r.from)
	n, _ := f.ReadAt(data, r.from)
	data = data[:n]
	if r.from > 0 { // from the next line's start
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
			r.from += int64(i + 1)
		}
	}
	if isBinary(data) {
		r.binary = true
		return r
	}
	r.text = strings.TrimSuffix(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if r.text == "" {
		r.text = "(empty)"
	}
	return r
}

// readForView reads a file (or folder) here for showing.
func readForView(path string) quickView {
	r := quickView{local: path}
	st, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			r.err = "There's no " + filepath.Base(path) + " in " + filepath.Dir(path) + "."
		} else {
			r.err = err.Error()
		}
		return r
	}
	if st.IsDir() {
		r.folder = true
		es, err := os.ReadDir(path)
		if err != nil {
			r.err = err.Error()
			return r
		}
		var b strings.Builder
		for _, e := range es {
			b.WriteString(e.Name())
			if e.IsDir() {
				b.WriteByte('/')
			}
			b.WriteByte('\n')
		}
		r.text = strings.TrimSuffix(b.String(), "\n")
		if r.text == "" {
			r.text = "(empty)"
		}
		r.size = int64(len(es))
		return r
	}
	r.size = st.Size()
	if r.size > qvLimitOf(path) {
		r.err = "It's too big to show here (" + sizeText(r.size) + "). Open shows it in its app."
		return r
	}
	if isPDF(path) {
		r.html, r.pdf = true, true
		return r
	}
	data, err := os.ReadFile(path)
	if err != nil {
		r.err = err.Error()
		return r
	}
	if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
		r.image = zp.NewImage(img)
		return r
	}
	if isBinary(data) {
		r.binary = true
		return r
	}
	r.text = strings.ReplaceAll(string(data), "\r\n", "\n")
	if isMarkdown(path) {
		r.markdown = true
		r.images = localImages(filepath.Dir(path), r.text)
	}
	r.html = isHTML(path)
	head := r.text[:min(len(r.text), 512)]
	r.syntax = highlight.ForFile(path, head)
	r.language = highlight.Name(r.syntax)
	return r
}

// isBinary says whether data isn't text: a NUL, or not UTF-8, in its
// first 8 kB.
func isBinary(data []byte) bool {
	head := data[:min(len(data), 8192)]
	if bytes.IndexByte(head, 0) >= 0 {
		return true
	}
	for len(head) > 0 && !utf8.FullRune(head) { // a rune cut at the end
		head = head[:len(head)-1]
	}
	return !utf8.Valid(head)
}

// sizeText is a size in bytes as people say it.
func sizeText(n int64) string {
	switch {
	case n < 1000:
		return strconv.FormatInt(n, 10) + " bytes"
	case n < 1000*1000:
		return fmt.Sprintf("%.1f kB", float64(n)/1000)
	case n < 1000*1000*1000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/1e9)
}

// openQuickViewed opens the item shown in its app.
func (pj *jumper) openQuickViewed() {
	q := &pj.qv
	if q.log {
		open := pj.browser
		if open == nil {
			open = openBrowser
		}
		if open((&url.URL{Scheme: "file", Path: q.items[0].path}).String()) != nil {
			pj.showStatus("This computer has no app to open "+filepath.Base(q.items[0].path), 6*time.Second)
		}
		return
	}
	if _, _, p := pj.paneOf(q.pane); p != nil {
		pj.openPath(p, q.items[q.at].path, q.local)
	}
}

// openPath opens a path a pane shows in its app: this computer's file
// (at local, if that's known), or a server's copied to Downloads.
func (pj *jumper) openPath(p *pane, path, local string) {
	open := pj.browser
	if open == nil {
		open = openBrowser
	}
	if s := pj.rexOfPane(p); s != nil && !s.isLocal() {
		pj.copyFromRex(s, p, path, downloadsDir(), func(placed []string) {
			if len(placed) == 1 && open((&url.URL{Scheme: "file", Path: placed[0]}).String()) != nil {
				pj.showStatus("Copied to "+placed[0]+", but this computer has no app to open it", 8*time.Second)
			}
		})
		return
	}
	if local == "" {
		local = expandHome(path)
		if !filepath.IsAbs(local) {
			local = filepath.Join(dirOf(p), local)
		}
	}
	if _, err := os.Stat(local); err != nil {
		pj.showStatus("There's no "+filepath.Base(local)+" in "+filepath.Dir(local), 6*time.Second)
		return
	}
	if err := open((&url.URL{Scheme: "file", Path: local}).String()); err != nil {
		pj.showStatus("This computer has no app to open "+filepath.Base(local), 6*time.Second)
	}
}

// qvPath is the item's path as shown in the header: its folder and name,
// on its server.
func (q *quickView) qvPath() string {
	p := filepath.Join(q.dir, q.name)
	if q.host != "" {
		return q.host + ":" + p
	}
	return p
}

// quickViewEvent handles Quick View's events, and the links that open it.
func (pj *jumper) quickViewEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.TerminalLinks:
		if e.ID != pj.qv.waiting {
			return false
		}
		pj.linksListed(e)
		return true
	case zp.TerminalLink:
		return pj.terminalLink(e)
	case zp.WebOpenRequested:
		if e.ID != "qv.web" || !pj.qv.open {
			return false
		}
		pj.qvPageLink(e.URL)
		return true
	case zp.LinkClicked:
		if e.ID != "qv.md" || !pj.qv.open {
			return false
		}
		pj.qvLink(e.URL)
		return true
	case zp.Selected:
		if e.ID != "qv.mode" {
			return false
		}
		pj.change(func(s *Settings) { s.QuickViewSource = e.Value == "source" })
		pj.saveSettings()
		return true
	case zp.ShortcutPressed:
		if !pj.qv.open {
			return false
		}
		switch e.ID {
		case "qv.prev":
			pj.step(-1)
		case "qv.next":
			pj.step(1)
		default:
			return false
		}
		return true
	case zp.Click:
		if !strings.HasPrefix(e.ID, "qv") || !pj.qv.open {
			return false
		}
		switch e.ID {
		case "qv", "qv.close":
			pj.closeQuickView()
		case "qv.prev":
			pj.step(-1)
		case "qv.next":
			pj.step(1)
		case "qv.open":
			pj.openQuickViewed()
		case "qv.follow":
			pj.qv.follow = !pj.qv.follow
			if pj.qv.follow {
				pj.loadQuickView() // at its end again
			}
		case "qv.copy":
			pj.app.SetClipboard(pj.qv.qvPath())
			pj.qv.copied = true
		case "qv.back":
			pj.qvBack()
		default:
			return false
		}
		return true
	}
	return false
}

// terminalLink acts on a link clicked in a terminal: Ctrl+click opens it
// (a file in its app), Ctrl+Shift+click shows a file in Quick View, and a
// right click remembers it for the menu's Quick View.
func (pj *jumper) terminalLink(e zp.TerminalLink) bool {
	_, t, p := pj.paneOf(e.ID)
	if p == nil || e.ID != p.id {
		return false
	}
	if e.Button == zp.ButtonRight {
		pj.menuLink, pj.menuLinkFresh = &e, true
		return true
	}
	if e.Button != zp.ButtonLeft {
		return true
	}
	if t == pj.current() {
		pj.focus(t, p)
	}
	if !e.File && e.Mods&zp.ModShift != 0 && webLink(e.URL) { // Ctrl+Shift+click: in a web pane
		pj.openWebTab(e.URL)
		return true
	}
	if !e.File {
		open := pj.browser
		if open == nil {
			open = openBrowser
		}
		pj.reportErr(open(e.URL))
		return true
	}
	if e.Mods&zp.ModShift == 0 { // Ctrl+click: in its app
		pj.openPath(p, e.URL, "")
		return true
	}
	pj.openQuickView(p, []qvItem{{path: e.URL, line: e.Line, col: e.Col}}, 0)
	return true
}

// quickViewMenu is the terminal menu's Quick View: the link right-clicked,
// else as Ctrl+Shift+Y.
func (pj *jumper) quickViewMenu(p *pane) {
	if l := pj.menuLink; l != nil && l.ID == p.id && l.File {
		pj.menuLink = nil
		pj.openQuickView(p, []qvItem{{path: l.URL, line: l.Line, col: l.Col}}, 0)
		return
	}
	pj.menuLink = nil
	pj.quickViewCmd()
}

// paneScheme is the colour scheme a pane's terminal has.
func (pj *jumper) paneScheme(p *pane) (zp.ColorScheme, string, float32) {
	r := pj.settings.resolve(p.profile)
	if p.schemeOver != "" {
		r.scheme = p.schemeOver
	}
	return pj.scheme(r.scheme), pj.termFont(r.font), pointsToPx(r.size)
}

func (pj *jumper) quickViewView() *zp.El {
	t := pj.theme
	q := &pj.qv
	if !q.open {
		return modal(t, "qv", false, zp.Col())
	}
	_, _, p := pj.paneOf(q.pane)
	var cs zp.ColorScheme
	font, size := "monospace", float32(14)
	switch {
	case p != nil:
		cs, font, size = pj.paneScheme(p)
	case q.log: // the terminals' own look
		r := pj.settings.resolve(pj.settings.DefaultProfile)
		cs, font, size = pj.scheme(r.scheme), pj.termFont(r.font), pointsToPx(r.size)
	}
	button := func(id string, icon *zp.IconImage, tip string) *zp.El {
		return zp.IconButton(t, "qv."+id, icon).Size(14).Tooltip(tip)
	}
	icon := zp.IconFile
	if q.folder {
		icon = zp.IconFolder
	}
	count := zp.Row()
	if n := len(q.items); n > 1 {
		count = zp.Row(
			button("prev", zp.IconChevronLeft, "Previous (Left)"),
			zp.Text(fmt.Sprintf("%d of %d", q.at+1, n)).Size(12).Fg(t.TextDim),
			button("next", zp.IconChevronRight, "Next (Right)"),
		).Gap(4).Align(zp.Center)
	}
	copyTip := "Copy Path"
	if q.copied {
		copyTip = "Copied"
	}
	follow := zp.Row()
	if q.log {
		follow = zp.Button(t, "qv.follow", "Follow").Tooltip("Show what's added, as it's added")
		if q.follow {
			follow = zp.Button(t, "qv.follow", "Pause").Tooltip("Stop showing what's added")
		}
	}
	back := zp.Row()
	if len(q.back) > 0 {
		back = button("back", zp.IconChevronLeft, "Back")
	}
	mode := zp.Row()
	if (q.markdown || q.html) && !q.pdf && !q.loading && q.err == "" {
		mode = pj.qvModeSwitch()
	}
	header := zp.Row(
		back,
		zp.Icon(icon, 18).Fg(t.TextDim).Shrink(0),
		zp.Col(
			zp.Text(q.name).Bold().Ellipsis().MinW(zp.Px(0)),
			zp.Text(q.qvPath()).Size(12).Fg(t.TextDim).Ellipsis().MinW(zp.Px(0)),
		).Gap(2).Grow(1).Shrink(1).MinW(zp.Px(0)),
		count,
		mode,
		follow,
		zp.Button(t, "qv.open", "Open").Tooltip("Open in its app"),
		zp.Button(t, "qv.copy", copyTip).Tooltip("Copy the path"),
		button("close", zp.IconClose, "Close (Esc)"),
	).Gap(10).Align(zp.Center)

	var body *zp.El
	info := ""
	switch {
	case q.loading:
		label := "Opening…"
		if q.host != "" {
			label = "Copying from " + q.host + "…"
		}
		parts := []*zp.El{zp.Spinner(t, 20, label)}
		if q.done >= 0 {
			parts = append(parts, zp.ProgressBar(t, q.done).W(zp.Px(240)))
		}
		body = zp.Col(parts...).Gap(12).Align(zp.Center).Justify(zp.Center).Grow(1)
	case q.err != "":
		body = zp.Col(zp.Text(q.err).Fg(t.TextDim)).Align(zp.Center).Justify(zp.Center).Grow(1).Padding(20)
	case q.image != nil:
		w, h := q.image.Size()
		info = fmt.Sprintf("%d × %d · %s", w, h, sizeText(q.size))
		body = zp.Col(zp.Image(q.image).MaxW(zp.Pct(100)).MaxH(zp.Pct(100))).Align(zp.Center).Justify(zp.Center).Grow(1).MinH(zp.Px(0))
	case q.binary:
		body = zp.Col(zp.Text("A binary file, " + sizeText(q.size) + ". Open shows it in its app.").Fg(t.TextDim)).
			Align(zp.Center).Justify(zp.Center).Grow(1)
	case pj.qvRendered() && q.html:
		body = pj.qvHTML()
		info = "Web page · " + sizeText(q.size)
		if q.pdf {
			info = "PDF · " + sizeText(q.size)
		}
	case pj.qvRendered():
		body = pj.qvMarkdown()
		info = "Markdown · " + sizeText(q.size)
	default:
		it := q.items[q.at]
		view := zp.CodeView(t, "qv.view", q.text).Syntax(q.syntax).Font(font).Size(size).
			W(zp.Pct(100)).Grow(1).H(zp.Px(0)).AutoFocus()
		lines := strings.Count(q.text, "\n") + 1
		switch {
		case q.log:
			view.GoTo(lines) // its end
		case q.folder:
			view.LineNumbers(false)
		default:
			view.GoTo(it.line)
		}
		if p != nil || q.log {
			view.Scheme(cs)
		}
		body = view
		switch {
		case q.folder:
			info = strconv.FormatInt(q.size, 10) + " items"
		case q.log:
			info = sizeText(q.size)
			if q.from > 0 {
				info = "The last " + sizeText(q.size-q.from) + " of " + info
			}
			if q.follow {
				info += " · following"
			} else {
				info += " · paused"
			}
		default:
			info = strconv.Itoa(lines) + " lines · " + sizeText(q.size)
			if q.language != "" {
				info = q.language + " · " + info
			}
		}
	}
	parts := []*zp.El{header, body}
	if info != "" {
		parts = append(parts, zp.Text(info).Size(12).Fg(t.TextDim))
	}
	box := zp.Col(parts...).Gap(10).W(zp.Px(980)).MaxW(zp.Pct(100)).H(zp.Px(640)).MaxH(zp.Pct(100))
	return modal(t, "qv", true, box)
}

// fileExists says which bare names (as ls prints) in a pane's terminal
// are files there, for FileLinks: this computer's, in the pane's folder.
// It's called on the window's goroutine, so it reads only what's set now
// and the terminal's own directory.
func (pj *jumper) fileExists(p *pane) func(string) bool {
	if !p.local() && !(p.inTmux && pj.tmuxLocal(p)) {
		if s := pj.rexOfPane(p); s == nil || !s.isLocal() {
			return nil // another computer's: unknown
		}
	}
	dir, term := p.cwd, p.term
	return func(name string) bool {
		d := dir
		if d == "" && term != nil {
			d = term.Cwd()
		}
		if d == "" {
			return false
		}
		_, err := os.Stat(filepath.Join(d, name))
		return err == nil
	}
}

// tmuxLocal says whether a tmux pane's tmux runs on this computer.
func (pj *jumper) tmuxLocal(p *pane) bool {
	_, t, _ := pj.paneOf(p.id)
	return t != nil && t.tmux != nil && t.tmux.host == ""
}
