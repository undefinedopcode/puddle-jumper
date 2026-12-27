package main

import (
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
	"github.com/undefinedopcode/zeropoint/ghostty"
	"github.com/undefinedopcode/zeropoint/web"
	"github.com/undefinedopcode/zeropoint/web/nowplaying"

	"github.com/undefinedopcode/puddle-jumper/rex"
	"github.com/undefinedopcode/puddle-jumper/tmux"
)

// jumper is the app: its window, workspaces and tabs. It runs on its own
// goroutine (run), reading the window's events and showing the view
// after each.
type jumper struct {
	app      *zp.App
	win      *zp.Window
	media    *nowplaying.Hub // what web panes play, on the desktop (nowPlaying)
	full     webFull         // a page's fullscreen (webfullscreen.go)
	theme    *zp.Theme
	untinted *zp.Theme       // theme before the System scheme's tint (tint.go)
	settings *Settings       // in use: file, with override applied
	file     *Settings       // as stored
	override func(*Settings) // the command line's, for this run
	prefs    prefsState
	posts    chan func() // work for run's goroutine, from others
	// closing: the app is shutting down; the session isn't saved again
	// (detaching ends the Rex sessions, which mustn't be saved as gone).
	// runDone is closed when run returns.
	closing atomic.Bool
	runDone chan struct{}
	cmd     []string // a program for every new pane, from the command line
	warned  map[string]bool

	paste        *pendingPaste         // a multi-line paste waiting to be confirmed
	profileMenu  bool                  // the New Tab button's menu is open
	wsMenu       bool                  // the workspace switcher's menu is open
	cardMenuFor  *tab                  // the tab whose card's context menu opened last
	zoomed       bool                  // the font size was zoomed: -size no longer holds
	pal          *palState             // the command palette, while open
	inboxOpen    bool                  // the toolbar's bell menu
	collapsed    map[string]bool       // the sidebar's folded groups, by key
	chromes      map[string]*zp.Theme  // profiles' schemes' chrome, built as views need it
	winFocused   bool                  // the window has the keyboard
	deskReduced  bool                  // the desktop asks for no animations
	serverFrame  bool                  // the compositor's frame asked for (Settings.Frame)
	nativeFrame  bool                  // the system's window buttons asked for (Settings.Frame)
	desk         desktop.Appearance    // the desktop's appearance (theme.go)
	deskOK       bool                  // desk was read
	tint         tintState             // the System scheme's wallpaper tint (tint.go)
	notesWatched bool                  // listening for clicks on notifications
	menuRuns     map[string]func()     // what the global menu's items run (menubar.go)
	tmux         []*tmuxSession        // attached (tmuxsession.go)
	tmuxClosing  *tab                  // asking before closing a session's last window
	rex          []*rexSession         // attached (rexsession.go)
	rexClosing   *tab                  // asking before closing a Rex session's last window
	rexConnect   *rexConnect           // the New Rex Tab dialog (rexconnect.go)
	ssh          sshLogins             // ssh:// servers' logins: ssh's questions (sshlogin.go)
	rexEnding    *rexSession           // asking before ending a Rex session
	rexDragging  *rexDrag              // a floating Rex pane being moved or sized
	rexTrust     *rex.Trust            // certificates trusted by hash, loaded when first wanted
	rexSignIns   rexSignIns            // sign-ins to Rex servers, for the run (rexsignin.go)
	copyTo       func(text string)     // the clipboard, in tests
	typeTo       func(k zp.KeyPressed) // a captured key's terminal, in tests

	// Rex keymaps (rexkeys.go): the session keys last went by, the strokes
	// of a sequence so far, and the mode it's in.
	rexKeys   *rexSession
	prompt    *rexPrompt    // a Rex action's question (rexactions.go)
	perms     *webPerms     // what sites may use (webcapture.go)
	protocols *webProtocols // the pages handling schemes' links (webprotocol.go)
	copies    []*fileCopy   // copies to and from Rex servers (rexfilecopy.go)
	copyGen   int
	notes     []*noteToast // notifications of our own, in the window (toasts.go)
	noteGen   int
	local     localServer // this computer's server (localserver.go)
	askStart  *startAsk
	shotSaves []shotSave // client.screenshot.save's, on their way
	// client.notify's: when each tab (or session) last notified, and the
	// notifications' tabs, for a click.
	scriptNotified map[string]time.Time
	scriptNotes    map[uint32]string
	notify         func(desktop.Notification) // notifications, in tests
	webNotes       map[string]*webNote        // pages' notifications, by their ids (webnotify.go)
	webNoteSeq     uint32                     // (a test's notifications' ids)
	rexTyped       [][]string
	rexMode        string
	statusMsg      string // showStatus's
	statusGen      int
	keychain       keychain               // keeps OIDC refresh tokens (nil: the desktop's)
	browser        func(url string) error // shows a sign-in page (nil: xdg-open)
	webFetch       web.Fetcher            // what web panes fetch with (nil: made when first needed)
	tmuxList       []string               // this computer's tmux sessions, for the menu
	dragging       *tmuxDrag              // a tmux divider being dragged
	cell           [2]float32             // a terminal cell, as last reported
	schemeEdit     *schemeDraft           // the scheme editor, open
	stripMenu      bool                   // the tab strip's list of every tab
	ct             *zp.Theme              // the sidebar's and panes': the app scheme's colours (chrome)
	quitting       []running              // asking before quitting with these running
	wsRunning      []running              // what's running in wsClosing
	wsEdit         *wsDraft               // the workspace dialog, while it's open
	wsClosing      *workspace             // asking before closing this one

	spaces  []*workspace
	cur     int // the workspace shown
	nextID  int
	title   string // the window's, as last set
	focusTo string // the pane to give the keyboard, after the next Show

	// Screenshots (shot.go).
	shooting   *pane      // being captured, without its scrollbar and find bar
	shotRegion bool       // for a region to be dragged out of
	freeze     *frozen    // a region being dragged out
	shot       *shotOffer // the last, offered to be saved
	shotGen    int

	termMenuFor *pane // the pane whose right-click menu opened last (termmenu.go)

	rules     rulesCache      // program resume's trust rules (resume.go)
	sb        zp.SidebarState // the sidebar's, for the Shell (sidebarState)
	tabFilter zp.FilterState  // the sidebar's filter of the cards
	keys      keysSheet       // the shortcut cheat sheet (helpkeys.go)
	about     aboutBox        // About PuddleJumper (about.go)
	qv        quickView       // Quick View (quickview.go)
	rec       *keyRecorder    // waiting for a new shortcut (keybind.go)
	// The link a terminal's menu was opened on, while the menu's new
	// (fresh until it opens).
	menuLink      *zp.TerminalLink
	menuLinkFresh bool
	dirSugg       suggester // the Start in field's folders (complete.go)
	hostSugg      suggester // the ssh host fields' hosts
	resumeOrder   uint64
	saved         string  // the session as last written
	winW          float32 // the window's content size, logical px (Resize)
	winH          float32
}

// pendingPaste is a paste held back for the user to confirm.
type pendingPaste struct {
	pane string
	text string
}

// tab is a tree of panes, one of which has the keyboard.
type tab struct {
	id     string
	root   *pane
	focus  *pane  // a leaf
	glowed *pane  // the focus as last glowed for
	bellN  int    // bells while it wasn't shown: its card's glow (effects.go)
	blockN int    // times its program started waiting on you: its card's pulse
	zoomN  int    // its zoom changed: its pop
	zoomed string // its zoom as last seen
	// wasBlocked and zoomSeen: as last seen, for blockN and zoomN.
	wasBlocked, zoomSeen bool
	unseen               bool     // output since it was last shown
	name                 string   // given with Rename; "": the focused pane's title
	notes                tabNotes // notifications and moving to the front (programs.go)

	// A remote session's window (remote.go): tmux's (tmuxsession.go).
	remote remoteSession
	tmux   *tmuxSession
	window int
	layout *tmux.Layout
	// Rex's (rexsession.go).
	rexWindow string
}

const (
	cmdNewTab     = "new-tab"
	cmdCloseTab   = "close-tab"
	cmdNextTab    = "next-tab"
	cmdPrevTab    = "prev-tab"
	cmdSplitRight = "split-right"
	cmdSplitDown  = "split-down"
	cmdClosePane  = "close-pane"
	cmdNextPane   = "next-pane"
	cmdPrevPane   = "prev-pane"
	cmdPaneLeft   = "pane-left"
	cmdPaneRight  = "pane-right"
	cmdPaneUp     = "pane-up"
	cmdPaneDown   = "pane-down"
	cmdZoomIn     = "zoom-in"
	cmdZoomOut    = "zoom-out"
	cmdZoomReset  = "zoom-reset"
	cmdNextSpace  = "next-workspace"
	cmdPrevSpace  = "prev-workspace"
	cmdPalette    = "palette"
	cmdFind       = "find"
	cmdShotRegion = "screenshot-region"
	cmdShotTerm   = "screenshot"
	cmdQuit       = "quit"
)

// post runs f on run's goroutine, which owns the app's state.
func (pj *jumper) post(f func()) {
	pj.posts <- f
}

// The keys are PuddleJumper's; moving between panes by direction is
// Ghostty's.
var shortcuts = []zp.Shortcut{
	{ID: cmdNewTab, Key: 't', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdSettings, Key: ',', Mods: zp.ModCtrl},
	{ID: cmdPalette, Key: 'a', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdCloseTab, Key: 'w', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdNextTab, Key: zp.KeyTab, Mods: zp.ModCtrl},
	{ID: cmdPrevTab, Key: zp.KeyTab, Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdNextTab, Key: zp.KeyPageDown, Mods: zp.ModCtrl},
	{ID: cmdPrevTab, Key: zp.KeyPageUp, Mods: zp.ModCtrl},
	{ID: cmdNextSpace, Key: zp.KeyPageDown, Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdPrevSpace, Key: zp.KeyPageUp, Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdSplitRight, Key: 'e', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdSplitDown, Key: 'o', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdClosePane, Key: 'x', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdNextPane, Key: 'n', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdPrevPane, Key: 'm', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdPaneLeft, Key: zp.KeyLeft, Mods: zp.ModCtrl | zp.ModAlt},
	{ID: cmdPaneRight, Key: zp.KeyRight, Mods: zp.ModCtrl | zp.ModAlt},
	{ID: cmdPaneUp, Key: zp.KeyUp, Mods: zp.ModCtrl | zp.ModAlt},
	{ID: cmdPaneDown, Key: zp.KeyDown, Mods: zp.ModCtrl | zp.ModAlt},
	{ID: cmdZoomIn, Key: '=', Mods: zp.ModCtrl},
	{ID: cmdZoomIn, Key: '+', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdZoomOut, Key: '-', Mods: zp.ModCtrl},
	{ID: cmdZoomReset, Key: '0', Mods: zp.ModCtrl},
	{ID: cmdToggleSidebar, Key: 'b', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdFind, Key: 'f', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdQuickView, Key: 'y', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdFilterTabs, Key: 'f', Mods: zp.ModCtrl | zp.ModAlt},
	{ID: cmdShotRegion, Key: 's', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdShotTerm, Key: 'p', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdFocusToasts, Key: 'j', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdDevTools, Key: web.KeyF12},
	{ID: cmdDevTools, Key: 'i', Mods: zp.ModCtrl | zp.ModShift},
	// Not plain Ctrl+Q: that's micro's quit, and the shell's XON.
	{ID: cmdQuit, Key: 'q', Mods: zp.ModCtrl | zp.ModShift},
	{ID: cmdShortcuts, Key: '?', Mods: zp.ModCtrl | zp.ModShift}, // Ctrl+? (Shift+/)
}

func (pj *jumper) id(prefix string) string {
	pj.nextID++
	return prefix + strconv.Itoa(pj.nextID)
}

// zoom changes the terminals' font size by step points, as PuddleJumper
// does (8 to 32), or with 0 resets it, saving it in the settings.
func (pj *jumper) zoom(step float32) {
	size := defaultSettings().FontSize
	if step != 0 {
		size = max(8, min(pj.settings.FontSize+step, 32))
	}
	pj.zoomed = true
	pj.change(func(s *Settings) { s.FontSize = size })
	pj.saveSettings()
}

// newPane starts a terminal with a profile ("": the default), in dir
// if it's set, or else the profile's directory.
func (pj *jumper) newPane(profile, dir string) (*pane, error) {
	r := pj.settings.resolve(profile)
	o := ghostty.Options{Command: r.command, Dir: r.dir, Scrollback: pj.settings.Scrollback}
	if pj.cmd != nil {
		o.Command = pj.cmd
	}
	if dir != "" {
		o.Dir = dir
	}
	if o.Dir == "" {
		o.Dir, _ = os.Getwd() // where the terminal starts anyway
	}
	term, err := ghostty.Start(o)
	if err != nil {
		return nil, err
	}
	return &pane{id: pj.id("pane"), profile: r.profile, term: term, startDir: o.Dir, scrollback: o.Scrollback}, nil
}

// dirOf is where a pane's shell is now.
func dirOf(p *pane) string {
	if p == nil {
		return ""
	}
	if p.cwd != "" {
		return p.cwd
	}
	if p.term != nil {
		if d := p.term.Cwd(); d != "" {
			return d
		}
	}
	return p.startDir // the shell's not there yet, or /proc can't say
}

// newTab opens a tab in the current workspace with a profile ("": the
// default): in the profile's directory if it has one, else the
// workspace's folder, else where the focused pane is.
func (pj *jumper) newTab(profile string) error {
	w := pj.space()
	dir := ""
	if pj.settings.resolve(profile).dir == "" {
		dir = expandHome(w.root)
		if dir == "" {
			dir = dirOf(pj.focused())
		}
	}
	p, err := pj.newPane(profile, dir)
	if err != nil {
		return err
	}
	w.tabs = append(w.tabs, &tab{id: pj.id("tab"), root: p, focus: p})
	pj.show(len(w.tabs) - 1)
	return nil
}

// space is the workspace shown.
func (pj *jumper) space() *workspace { return pj.spaces[pj.cur] }

// current is the tab shown, if the workspace has one.
func (pj *jumper) current() *tab {
	w := pj.space()
	if w.active >= 0 && w.active < len(w.tabs) {
		return w.tabs[w.active]
	}
	return nil
}

// focused is the current tab's pane with the keyboard.
func (pj *jumper) focused() *pane {
	if t := pj.current(); t != nil {
		return t.focus
	}
	return nil
}

// show makes tab i of the current workspace the one shown, its focused
// pane taking the keyboard.
func (pj *jumper) show(i int) {
	w := pj.space()
	if i < 0 || i >= len(w.tabs) {
		return
	}
	w.active = i
	t := w.tabs[i]
	t.unseen = false
	pj.focus(t, t.focus)
	if t.remote != nil {
		t.remote.selectWindow(t) // another client sees the same
	}
}

func (pj *jumper) focus(t *tab, p *pane) {
	if p == nil {
		return
	}
	t.focus = p
	pj.focusTo = p.id
}

// split splits the focused pane, the new one right of it or below.
func (pj *jumper) split(vertical bool) error {
	t := pj.current()
	if t == nil {
		return nil
	}
	old := t.focus
	if t.remote != nil {
		t.remote.split(old, !vertical)
		return nil
	}
	p, err := pj.newPane(old.profile, dirOf(old)) // the new pane is like its neighbour
	if err != nil {
		return err
	}
	s := &pane{id: pj.id("split"), vertical: vertical, ratio: 0.5}
	replace(&t.root, old, s)
	s.a, s.b = old, p
	old.parent, p.parent = s, s
	pj.focus(t, p)
	return nil
}

// closePane closes a pane of tab t; its sibling takes the split's place.
// The tab closes with its last pane.
func (pj *jumper) closePane(t *tab, p *pane) {
	if t.remote != nil {
		t.remote.closePane(t, p)
		return
	}
	p.close()
	s := p.parent
	if s == nil {
		pj.closeTab(t)
		return
	}
	sib := s.a
	if sib == p {
		sib = s.b
	}
	replace(&t.root, s, sib)
	if t.focus == p {
		// The leaf of the sibling nearest where p was.
		ls := sib.leaves()
		next := ls[0]
		if s.b == p {
			next = ls[len(ls)-1]
		}
		if t == pj.current() {
			pj.focus(t, next)
		} else {
			t.focus = next
		}
	}
}

// closeTab closes a tab. The window closes with the last tab of the last
// workspace; another workspace left empty stays, to open tabs in.
func (pj *jumper) closeTab(t *tab) {
	w, i := pj.tabOf(t.id)
	if w == nil {
		return
	}
	if t.remote != nil {
		t.remote.closeTab(t)
		return
	}
	pj.withdraw(t)
	for _, o := range w.tabs { // a tab that came after it goes back to the front
		if o.notes.home == t {
			o.notes.home = nil
		}
	}
	for _, p := range t.root.leaves() {
		p.close()
	}
	w.tabs = slices.Delete(w.tabs, i, i+1)
	if len(w.tabs) == 0 && len(pj.spaces) == 1 {
		pj.win.Close()
		return
	}
	if w.active > i || w.active >= len(w.tabs) {
		w.active = max(0, w.active-1)
	}
	if w == pj.space() {
		pj.show(w.active)
	}
}

// shutdown ends the app once its window has closed: run's goroutine
// finishes first (what it was doing, and a last save of the session),
// then nothing's saved again, then the Rex sessions are detached and the
// terminals closed. Detaching while run still went on let a late event
// (a tmux client's, with its tab shown) save the session without them.
func (pj *jumper) shutdown() {
	if pj.runDone != nil {
		select {
		case <-pj.runDone:
		case <-time.After(2 * time.Second):
			log.Printf("puddle-jumper: still busy at shutdown")
		}
	}
	pj.closing.Store(true)
	pj.closeAll()
}

func (pj *jumper) closeAll() {
	pj.closing.Store(true)
	if pj.qv.tmp != "" { // Quick View's copies
		os.RemoveAll(pj.qv.tmp)
	}
	var detached []chan struct{}
	for _, s := range slices.Clone(pj.rex) {
		detached = append(detached, s.detach())
	}
	for _, d := range detached {
		<-d
	}
	for _, w := range pj.spaces {
		for _, t := range w.tabs {
			for _, p := range t.root.leaves() {
				p.close()
			}
		}
	}
}

// tabOf finds the tab with this ID (or a card's), and its workspace.
func (pj *jumper) tabOf(id string) (*workspace, int) {
	id, _, _ = strings.Cut(id, ".")
	for _, w := range pj.spaces {
		for i, t := range w.tabs {
			if t.id == id {
				return w, i
			}
		}
	}
	return nil, -1
}

// paneOf finds the pane with this ID (or one of its buttons'), its tab
// and its workspace.
func (pj *jumper) paneOf(id string) (*workspace, *tab, *pane) {
	id, _, _ = strings.Cut(id, ".")
	for _, w := range pj.spaces {
		for _, t := range w.tabs {
			if p := t.root.find(id); p != nil {
				return w, t, p
			}
		}
	}
	return nil, nil, nil
}

func (pj *jumper) command(id string) {
	if pj.rexCommand(id) {
		return
	}
	t := pj.current()
	w := pj.space()
	var err error
	switch id {
	case cmdResendScripts:
		pj.resendScripts()
	case cmdNewTab:
		if t := pj.current(); t != nil && t.remote != nil {
			t.remote.newWindow() // the session's window, as PuddleJumper does
			break
		}
		err = pj.newTab("")
	case cmdPalette:
		if pj.pal != nil {
			pj.pal = nil
			pj.refocus()
		} else {
			pj.pal = &palState{}
		}
	case cmdZoomIn:
		pj.zoom(+0.5)
	case cmdZoomOut:
		pj.zoom(-0.5)
	case cmdZoomReset:
		pj.zoom(0)
	case cmdToggleSidebar:
		pj.toggleSidebar()
	case cmdFilterTabs:
		pj.openTabFilter()
	case cmdShortcuts:
		pj.keys = keysSheet{open: true}
	case cmdAbout:
		pj.openAbout()
	case cmdQuickView:
		pj.quickViewCmd()
	case cmdWebPane:
		pj.openWebTab("")
	case cmdDevTools:
		pj.toggleDevTools()
	case cmdSettings:
		if pj.prefs.open {
			pj.closePrefs()
		} else {
			pj.openPrefs()
		}
	case cmdQuit:
		pj.quit()
		return
	case cmdNextSpace:
		pj.switchTo((pj.cur + 1) % len(pj.spaces))
	case cmdPrevSpace:
		pj.switchTo((pj.cur + len(pj.spaces) - 1) % len(pj.spaces))
	}
	if t == nil { // an empty workspace: the rest need a tab
		pj.reportErr(err)
		return
	}
	switch id {
	case cmdCloseTab:
		pj.closeTab(t)
	case cmdNextTab:
		pj.show((w.active + 1) % len(w.tabs))
	case cmdPrevTab:
		pj.show((w.active + len(w.tabs) - 1) % len(w.tabs))
	case cmdSplitRight:
		err = pj.split(false)
	case cmdSplitDown:
		err = pj.split(true)
	case cmdClosePane:
		pj.closePane(t, t.focus)
	case cmdFind:
		pj.openFind(t)
	case cmdFocusToasts:
		pj.focusToasts()
	case cmdShotRegion, cmdShotTerm:
		pj.startShot(t, id == cmdShotRegion)
	case cmdNextPane, cmdPrevPane:
		ls := t.root.leaves()
		i := slices.Index(ls, t.focus)
		d := 1
		if id == cmdPrevPane {
			d = len(ls) - 1
		}
		pj.focus(t, ls[(i+d)%len(ls)])
	case cmdPaneLeft:
		pj.focus(t, neighbor(t.root, t.focus, -1, 0))
	case cmdPaneRight:
		pj.focus(t, neighbor(t.root, t.focus, 1, 0))
	case cmdPaneUp:
		pj.focus(t, neighbor(t.root, t.focus, 0, -1))
	case cmdPaneDown:
		pj.focus(t, neighbor(t.root, t.focus, 0, 1))
	}
	pj.reportErr(err)
}

func (pj *jumper) reportErr(err error) {
	switch {
	case err == nil:
	case pj.win == nil: // no window (a test's)
		log.Printf("puddle-jumper: %v", err)
	default:
		pj.win.SetTitle(fmt.Sprint("PuddleJumper: ", err))
	}
}

func (pj *jumper) run() {
	if pj.runDone != nil {
		defer close(pj.runDone)
	}
	shortcuts = shortcutsWith(pj.settings.Keys)
	pj.win.SetShortcuts(shortcuts)
	pj.watchTmuxSessions()
	if pj.settings.StartAtLaunch {
		pj.startLocal(nil) // nothing, if one's running
	}
	for {
		pj.watchPrograms()
		pj.checkFreeze()
		pj.win.Show(pj.view())
		if pj.focusTo != "" {
			pj.win.Focus(pj.focusTo) // after Show: the pane may be new
			pj.focusTo = ""
		}
		pj.setTitle()
		pj.syncMenuBar()
		pj.saveSession()
		var ev zp.Event
		select {
		case f := <-pj.posts:
			f()
			continue
		case e, ok := <-pj.win.Events():
			if !ok {
				pj.saveSettings()
				return
			}
			ev = e
		}
		pj.dispatch(ev)
	}
}

// dispatch hands an event to whichever part of the app it's for: the
// dialogs, menus and drags first, then handle.
func (pj *jumper) dispatch(ev zp.Event) {
	if k, ok := ev.(zp.KeyPressed); ok {
		pj.rexKey(k)
		return
	}
	if pj.keysEvent(ev) || pj.aboutEvent(ev) || pj.webEvent(ev) || pj.quickViewEvent(ev) || pj.keybindEvent(ev) || pj.tipEvent(ev) || pj.promptEvent(ev) || pj.toastEvent(ev) || pj.copyEvent(ev) || pj.localEvent(ev) || pj.menuEvent(ev) || pj.tabsEvent(ev) || pj.termMenuEvent(ev) || pj.shotEvent(ev) || pj.findEvent(ev) || pj.tmuxCloseEvent(ev) || pj.rexPaneEvent(ev) || pj.rexOfflineEvent(ev) || pj.rexCloseEvent(ev) || pj.sshAskEvent(ev) || pj.rexConnectEvent(ev) || pj.rexSessionEvent(ev) || pj.tmuxDragEvent(ev) || pj.quitEvent(ev) || pj.toolbarEvent(ev) || pj.schemeEditEvent(ev) || pj.paletteEvent(ev) || pj.prefsEvent(ev) || pj.cardEvent(ev) || pj.spaceEvent(ev) {
		return
	}
	pj.handle(ev)
}

func (pj *jumper) handle(ev zp.Event) {
	switch e := ev.(type) {
	case zp.ShortcutPressed:
		pj.command(e.ID)
	case zp.Click:
		switch {
		case e.ID == "new", e.ID == "sidebar.new":
			pj.command(cmdNewTab)
		case e.ID == "strip.all":
			pj.stripMenu = !pj.stripMenu
		case strings.HasPrefix(e.ID, "strip.go."):
			pj.stripMenu = false
			pj.goToTab(strings.TrimPrefix(e.ID, "strip.go."))
		case strings.HasPrefix(e.ID, "group."):
			if pj.collapsed == nil {
				pj.collapsed = map[string]bool{}
			}
			k := strings.TrimPrefix(e.ID, "group.")
			pj.collapsed[k] = !pj.collapsed[k]
		case e.ID == "settings":
			pj.command(cmdSettings)
		case e.ID == "new.menu":
			pj.profileMenu = !pj.profileMenu
		case strings.HasPrefix(e.ID, "profile."):
			pj.profileMenu = false
			pj.reportErr(pj.newTab(strings.TrimPrefix(e.ID, "profile.")))
		case e.ID == "paste.ok", e.ID == "paste", e.ID == "paste.cancel":
			if pp := pj.paste; pp != nil && e.ID == "paste.ok" {
				if _, _, p := pj.paneOf(pp.pane); p != nil && p.term != nil {
					p.term.Paste(pp.text)
				}
			}
			pj.paste = nil
			pj.refocus()
		case strings.HasSuffix(e.ID, ".close-tab"):
			if w, i := pj.tabOf(e.ID); w != nil {
				pj.closeTab(w.tabs[i])
			}
		case strings.HasSuffix(e.ID, ".card"):
			if w, i := pj.tabOf(e.ID); w == pj.space() {
				pj.show(i)
			}
		case strings.HasSuffix(e.ID, ".split-right"), strings.HasSuffix(e.ID, ".split-down"), strings.HasSuffix(e.ID, ".close"):
			if _, t, p := pj.paneOf(e.ID); p != nil && t == pj.current() {
				pj.focus(t, p)
				_, what, _ := strings.Cut(e.ID, ".")
				pj.command(map[string]string{"split-right": cmdSplitRight, "split-down": cmdSplitDown, "close": cmdClosePane}[what])
			}
		}
	case zp.FocusMoved:
		if _, t, p := pj.paneOf(e.ID); p != nil && p.leaf() && t == pj.current() {
			if t.remote != nil && t.focus != p {
				t.remote.selectPane(p)
			}
			if s := rexOf(t); s != nil {
				s.takeBlock(p.rexBlock) // moving to it takes it over
			}
			t.focus = p
		}
	case zp.Sized:
		if w, i := pj.tabOf(e.ID); w != nil && strings.HasSuffix(e.ID, ".area") {
			if t := w.tabs[i]; t.remote != nil {
				pad := float32(0)
				if t.tmux != nil {
					pad = 2 * pj.glowPad() // inside its area (tmuxView)
				}
				t.remote.setArea(t, e.W-pad, e.H-pad)
			}
		}
	case zp.Dismiss:
		switch e.ID {
		case "new.menu":
			pj.profileMenu = false
		case "strip.all":
			pj.stripMenu = false
		}
	case zp.TerminalPaste:
		pj.paste = &pendingPaste{pane: e.ID, text: e.Text}
	case zp.SplitChanged:
		if _, t, p := pj.paneOf(e.ID); p != nil {
			p.ratio = e.Ratio
			if t.remote != nil {
				t.remote.splitMoved(t, p)
			}
		}
	case zp.TerminalTitle:
		if _, _, p := pj.paneOf(e.ID); p != nil {
			p.title = e.Title
		}
	case zp.TerminalCwd:
		if _, _, p := pj.paneOf(e.ID); p != nil {
			p.cwd = e.Dir
		}
	case zp.Focus:
		pj.winFocused = e.Focused
	case zp.TerminalActivity:
		pj.unseen(e.ID)
	case zp.TerminalResume:
		pj.resumeReported(e)
	case zp.TerminalSilence: // output stopped: a build finished
		pj.unseen(e.ID)
	case zp.TerminalStatus:
		if _, t, p := pj.paneOf(e.ID); p != nil {
			p.setStatus(e)
			if t.remote != nil {
				t.remote.statusReported(p)
			}
		}
	case zp.TerminalReset: // a reset program's records go
		if _, _, p := pj.paneOf(e.ID); p != nil {
			p.status = nil
		}
	case zp.TerminalEdge:
		if _, _, p := pj.paneOf(e.ID); p != nil {
			p.edge = nil
			if e.OK {
				c := e.Color
				p.edge = &c
			}
		}
	case zp.TerminalResized:
		if tabID, ok := strings.CutSuffix(e.ID, ".probe"); ok {
			if w, i := pj.tabOf(tabID); w != nil && w.tabs[i].remote != nil {
				pj.cell = [2]float32{e.CellW, e.CellH}
				w.tabs[i].remote.setCell(e.CellW, e.CellH)
			}
		}
		if _, t, p := pj.paneOf(e.ID); p != nil {
			p.cols, p.rows = e.Cols, e.Rows
			pj.cell = [2]float32{e.CellW, e.CellH}
			if t.remote != nil {
				t.remote.setCell(e.CellW, e.CellH)
			}
		}
	case zp.TerminalTyped:
		if _, t, p := pj.paneOf(e.ID); p != nil {
			p.markSeen()
			if s := rexOf(t); s != nil {
				s.takeBlock(p.rexBlock) // another client's: this one takes it
			}
		}
	case zp.TerminalBell:
		if _, t, p := pj.paneOf(e.ID); t != nil {
			pj.ringBell(t, p)
			if t != pj.current() {
				pj.unseen(e.ID)
				pj.win.RequestAttention()
			}
		}
	case zp.TerminalExited:
		if _, t, p := pj.paneOf(e.ID); p != nil && t.remote == nil { // a session says when its panes go
			pj.closePane(t, p)
		}
	case zp.Resize:
		pj.winW, pj.winH = e.W, e.H
	case zp.CloseRequest:
		pj.quit()
	}
}

// unseen marks output in a terminal that isn't shown: on its tab's card,
// and on its workspace if that isn't shown either.
func (pj *jumper) unseen(id string) {
	w, t, _ := pj.paneOf(id)
	if t == nil || t == pj.current() {
		return
	}
	t.unseen = true
	if w != pj.space() {
		w.unseen = true
	}
}

// refocus gives the keyboard back to the focused pane, after a dialog.
func (pj *jumper) refocus() {
	if t := pj.current(); t != nil {
		pj.focus(t, t.focus)
	}
}

// setTitle names the window after the focused pane.
// titleText is the window's title, as PuddleJumper's: the terminal's
// title, the workspace, the app.
func (pj *jumper) titleText() string {
	var parts []string
	if p := pj.focused(); p != nil && p.title != "" {
		parts = append(parts, p.title)
	}
	if len(pj.spaces) > 1 {
		parts = append(parts, pj.space().name)
	}
	return strings.Join(append(parts, "PuddleJumper"), " — ")
}

func (pj *jumper) setTitle() {
	if title := pj.titleText(); title != pj.title {
		pj.title = title
		pj.win.SetTitle(title)
	}
}
