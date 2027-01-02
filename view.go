package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/schemes"
)

// style is what's easier said as a style sheet: the gaps between panes
// (a split's divider, lit only while it's hovered or dragged), pane
// buttons that show while the pointer is over the pane, and menus that
// are solid rather than blurred (a mac-styled theme's menus blur what's
// behind them, a pass over it every frame, which drags on a Mac's GPU).
func styleSheet(s *Settings) *zp.StyleSheet {
	return zp.MustStyleSheet(fmt.Sprintf(`
.split > .divider { width: %[1]gpx; opacity: 0 }
.split.vertical > .divider { width: auto; height: %[1]gpx }
.split > .divider:hover, .split > .divider:active { opacity: 1 }
.pane-buttons { opacity: 0 }
.pane:hover .pane-buttons, .pane.active .pane-buttons { opacity: 1 }
.card .card-close { opacity: 0 }
.card:hover .card-close { opacity: 1 }
.menu { backdrop-filter: none; background: var(--surface) }
`, s.PaneGap))
}

// view is the window's content: the workspace switcher and the sidebar
// of its tabs' cards, and the panes of every tab in every workspace (the
// ones not shown hidden, so they keep running and reporting).
func (pj *jumper) view() *zp.El {
	pj.ct = pj.chrome()
	pj.chromes = nil // profiles' schemes may have changed
	t, ct := pj.theme, pj.ct
	for _, s := range pj.rex {
		s.syncThemes() // the colours the server answers programs with
	}
	var bodies []*zp.El
	for wi, w := range pj.spaces {
		for i, tb := range w.tabs {
			noteFocusMove(tb)
			noteBlocked(tb)
			noteZoom(tb)
			shown := wi == pj.cur && i == w.active
			body := pj.paneView(tb, tb.root)
			if tb.remote != nil {
				body = tb.remote.view(tb)
			}
			b := zp.Col(body).ID(tb.id+".body").Grow(1).Invisible(!shown).Effect(countTrigger(tb.zoomN), zoomPop)
			if tb.tmux == nil {
				b.Padding(pj.glowPad()) // a tmux tab's is inside its clip (tmuxView)
			}
			bodies = append(bodies, b)
		}
	}
	if len(pj.space().tabs) == 0 {
		bodies = append(bodies, pj.emptySpace())
	}
	// The sidebar: the switcher, the cards (scrolling), and New Tab
	// pinned at the bottom, as PuddleJumper's.
	// The sidebar's foot: the filter at the start (an icon, opening into a
	// field), New Tab at the end.
	pj.tabFilter.ID = "tabfilter"
	newTab := zp.Row(
		pj.filterTip(zp.FilterField(ct, &pj.tabFilter, "Filter tabs ("+keysOf(cmdFilterTabs)+")")),
		zp.Spacer(),
		zp.IconButton(ct, "sidebar.new", iconNew).Shrink(0).Tooltip("New tab ("+keysOf(cmdNewTab)+")"),
	).Gap(6).Align(zp.Center)
	// The same space on every side of the panes: the pane gap, or room
	// for the focus glow to show whole, whichever is more.
	edge := pj.paneEdge() - pj.glowPad() // each tab's body adds the rest
	panes := zp.Stack(bodies...).ID("panes").Grow(1).Margin(edge)
	if d := pj.crossfadeTabs(); d > 0 && pj.current() != nil {
		panes.CrossfadeOn(pj.current().id, d)
	}
	ft := t // the frame's, and the bars': the toolbar sits in them
	if pj.settings.FrameColours {
		ft = ct
	}
	layout := zp.ShellInset
	if pj.settings.WindowLayout == "sidebar" {
		layout = zp.ShellFullHeight
	}
	cross := 180 * time.Millisecond
	if pj.settings.Effects == "off" {
		cross = -1
	}
	// Glass: the sidebar tinted by its colour, the desktop blurred
	// through it.
	sideBg, sideGlass := ct.Window, zp.GlassNone
	switch {
	case pj.settings.SidebarGlass:
		sideBg, sideGlass = ct.Window.WithAlpha(glassTint), zp.GlassSidebar
	}
	main := zp.Shell(ft, pj.nav(true), zp.ShellOpts{
		Layout: layout, State: pj.sidebarState(), TabsWhenClosed: true,
		Title: pj.barTitle(), Toolbar: pj.toolbar(ft),
		// Full height, the Shell's toggle (at the sidebar's top, or the
		// tabs' start); otherwise the toolbar has it.
		NoToggle: layout != zp.ShellFullHeight, ToggleTooltip: "Thumbnail sidebar (" + keysOf(cmdToggleSidebar) + ")",
		Sidebar:      zp.SidebarOpts{Header: pj.spaceHeader(), Footer: newTab, Gap: pj.cardGap(), Padding: sidebarPad},
		TabsLeading:  pj.spaceHeader().Shrink(0),
		TabsTrailing: pj.stripEnd(),
		SidebarTheme: ct, SidebarBg: sideBg, SidebarGlass: sideGlass, NoDivider: true,
		// The frame in the scheme's colours: not the system's, tinted
		// by the wallpaper (Tahoe, on a Mac). (The System scheme's are
		// tinted by it already: tint.go.)
		NoTint:    pj.settings.FrameColours,
		Crossfade: cross,
		// Toasts over the panes, below the bars; the palette over it all.
		Toaster: pj.toaster(), Palette: pj.paletteView(),
	}, zp.Col(panes, pj.statusBar(ct)).Grow(1)).Bg(ct.Window).Fg(ct.Text)
	layers := []*zp.El{main, pj.prefsView(), pj.schemeEditor(), pj.spaceDialog(), pj.closeSpaceBox(), pj.quitBox(), pj.tmuxCloseBox(), pj.rexCloseBox(), pj.rexConnectView(), pj.sshAskView(), pj.keysView(), pj.aboutView(), pj.quickViewView()}
	layers = append(layers, pj.rexSessionBoxes()...)
	if v := pj.webFullView(); v != nil {
		layers = append(layers, v) // (over it all but the page's prompts)
	}
	layers = append(layers, pj.pasteBox(), pj.promptView())
	layers = append(layers, pj.startAskView(), pj.stopAskView())
	root := zp.Stack(layers...).Grow(1).OwnTitlebar(true) // the Shell's
	if pj.settings.FrameColours {
		root.FrameTheme(ct)
	}
	return root
}

// glassTint is the glass sidebar's colour's alpha.
const glassTint = 0.55

// chrome is the theme the sidebar and panes are drawn in: the app-wide
// terminal scheme's background and foreground, mixed as PuddleJumper's
// cardstyle does, so they read as part of the terminal; the accent and
// fonts are the desktop's. Menus and dialogs keep the desktop's theme.
func (pj *jumper) chrome() *zp.Theme {
	return chromeOf(pj.theme, pj.scheme(pj.settings.Scheme))
}

// paneChrome is the theme a pane, and its tab's card, are drawn in: the
// chrome's, or its profile's scheme's when that has one of its own (a
// profile recolours its own tabs; the window stays in the app's).
func (pj *jumper) paneChrome(p *pane) *zp.Theme {
	if p == nil {
		return pj.ct
	}
	name := pj.schemeName(p)
	if name == pj.settings.Scheme {
		return pj.ct
	}
	if t, ok := pj.chromes[name]; ok {
		return t
	}
	if pj.chromes == nil {
		pj.chromes = map[string]*zp.Theme{}
	}
	t := chromeOf(pj.theme, pj.scheme(name))
	pj.chromes[name] = t
	return t
}

// schemeName is the name of the scheme a pane's in: its own, or its
// profile's.
func (pj *jumper) schemeName(p *pane) string {
	if p.schemeOver != "" {
		return p.schemeOver
	}
	return pj.settings.resolve(p.profile).scheme
}

// chromeOf is base with a scheme's colours (see chrome).
func chromeOf(base *zp.Theme, cs zp.ColorScheme) *zp.Theme {
	bg, fg := cs.Background.WithAlpha(1), cs.Foreground.WithAlpha(1)
	c := *base
	side := bg.Mix(fg, 0.04) // cardstyle::surface
	c.Window = side
	c.Surface = side.Mix(fg, 0.07) // a card
	c.Text = fg
	// Dim text: toward the background, but no further than 3:1 against
	// it, which a low-contrast scheme would otherwise pass.
	c.TextDim = fg
	for k := float32(0.45); k > 0; k -= 0.05 {
		if d := fg.Mix(side, k); d.Contrast(side) >= 3 {
			c.TextDim = d
			break
		}
	}
	c.Border = side.Mix(fg, 0.14)
	c.Hover = fg.WithAlpha(0.08)
	c.Pressed = fg.WithAlpha(0.14)
	c.Titlebar = bg // the frame's, with FrameColours
	return &c
}

// pasteBox asks before a paste of several lines goes to a terminal.
func (pj *jumper) pasteBox() *zp.El {
	m := zp.Message{Title: "Paste several lines?",
		Buttons: []zp.MessageButton{
			{ID: "paste.cancel", Label: "Cancel"},
			{ID: "paste.ok", Label: "Paste", Kind: zp.ButtonPrimary, Default: true},
		}}
	if pp := pj.paste; pp != nil {
		lines := strings.Split(strings.TrimRight(pp.text, "\r\n"), "\n")
		m.Text = fmt.Sprintf("The text has %d lines; a shell may run each one as a command.", len(lines))
		if len(lines) > 8 {
			lines = append(lines[:8], "…")
		}
		m.Detail = strings.Join(lines, "\n")
	}
	return zp.MessageBox(pj.theme, "paste", pj.paste != nil, m)
}

// scheme is a pane's color scheme by name; a missing one is the
// desktop's, with a warning (once).
func (pj *jumper) scheme(name string) zp.ColorScheme {
	if bg, ok := pj.tintBg(); ok && systemScheme(name) { // the wallpaper's tint (tint.go)
		return schemes.SystemOn(pj.theme, bg)
	}
	if cs, ok := lookupScheme(name, pj.theme); ok {
		return cs
	}
	if !pj.warned[name] {
		pj.warned[name] = true
		log.Printf("puddle-jumper: no color scheme %q; using System", name)
	}
	cs, _ := lookupScheme("System", pj.theme)
	return cs
}

var cursorShapes = map[string]zp.TermCursorStyle{"block": zp.TermCursorBlock, "underline": zp.TermCursorUnderline, "bar": zp.TermCursorBar}
var scrollbars = map[string]zp.TermBar{"right": zp.TermBarRight, "left": zp.TermBarLeft, "none": zp.TermBarHidden}

// quiet is how long output must stop to mark a tab (0: not watched).
func (pj *jumper) quiet() time.Duration {
	if !pj.settings.WatchQuiet {
		return 0
	}
	return time.Duration(pj.settings.QuietAfter) * time.Second
}

var blinks = map[string]zp.TermBlink{"program": zp.TermBlinkProgram, "on": zp.TermBlinkOn, "off": zp.TermBlinkOff}

// paneView is a pane: a split's two, or a terminal in a card.
func (pj *jumper) paneView(tb *tab, p *pane) *zp.El {
	t := pj.paneChrome(p)
	if !p.leaf() {
		return zp.Split(t, p.id, p.vertical, p.ratio, pj.paneView(tb, p.a), pj.paneView(tb, p.b)).Grow(1)
	}
	focused := p == tb.focus
	if p.edge != nil && pj.settings.MarginFollows {
		// A full-screen program's colour: the header and frame take it,
		// so the program reads edge to edge.
		t = edgeTheme(t, *p.edge)
	}
	title, where := p.title, shortDir(dirOf(p))
	if title == "" {
		title = "shell"
	}
	if p.web != nil {
		title, where = webTitle(p), webHost(p)
	}
	titleFg := t.TextDim
	if focused {
		titleFg = t.Text
	}
	button := func(what string, icon *zp.IconImage, tip string) *zp.El {
		return zp.IconButton(t, p.id+"."+what, icon).Size(12).Tooltip(tip)
	}
	// A Rex block another client sizes: it shows that size.
	rs := rexOf(tb)
	follow := rs != nil && rs.following(p.rexBlock)
	note := zp.Row()
	if follow {
		note = zp.Text(rs.followNote(p)).Size(12).Fg(t.Accent).Ellipsis().Shrink(1).MinW(zp.Px(0)).
			Tooltip("Another client sizes this terminal. Type in it to take it over.")
	}
	strip := zp.Row(
		zp.Icon(protocolIcon(p), 14).Fg(titleFg).Shrink(0),
		zp.Text(title).Size(12).Fg(titleFg).Ellipsis().Shrink(1).MinW(zp.Px(0)),
		zp.Text(where).Size(12).Fg(t.TextDim).Ellipsis().Shrink(2).MinW(zp.Px(0)),
		note,
		zp.Row().Grow(1),
		zp.Row(
			button("split-right", zp.IconColumns, "Split right (Ctrl+Shift+E)"),
			button("split-down", zp.IconRows, "Split down (Ctrl+Shift+O)"),
		).Kids(pj.rexPaneButtons(t, tb, p)...).Kids( // close always last
			button("close", zp.IconClose, "Close pane (Ctrl+Shift+X)"),
		).Class("pane-buttons").Gap(2).Transition(t.Transition),
	).Align(zp.Center).Gap(8).H(zp.Px(30)).Padding(0, 6, 0, 10)
	if p.rexLayer != "" && !(rs != nil && rs.isZoomed(tb, p)) { // a floating Rex pane: its title bar moves it (not zoomed over the window)
		strip.ID(p.id + ".float-move").Draggable().Cursor(zp.CursorMove)
	}

	border := t.Border
	if p.edge != nil && pj.settings.MarginFollows {
		border = t.Surface
	}
	if focused && len(tb.root.leaves()) > 1 {
		border, _ = pj.focusColour(t, p)
	}
	var wait zp.Color // its program waits on you: a border in its colour
	if r := tabStatus(tb); r != nil && r.state == zp.TermStatusBlocked && statusPane(tb, r) == p {
		wait = statusColour(r, t.Accent)
		if pj.settings.TintBlocked {
			border = wait.WithAlpha(0.8)
		}
	}
	if p.web != nil {
		return pj.paneFrame(tb, p, t, focused, border, strip, pj.webBody(t, p), zp.Color{})
	}
	term := pj.terminal(p)
	if s := rexOf(tb); s != nil && s.keymap.loaded && p.rexBlock != "" {
		term.CaptureKeys(true) // its keys go by the session's keymap
	}
	if follow {
		term.ReportTyping(true) // typing takes it over
		if p.rexScreen[0] > 0 && p.rexScreen[1] > 0 {
			term.Grid(p.rexScreen[0], p.rexScreen[1])
		}
	}
	if x := p.tmuxExtra; x != [2]float32{} {
		// Stretched to its neighbours: the room is margin, the cells
		// tmux's.
		pad := pj.settings.Padding
		term.Padding(pad*0.75, pad+2+x[0], pad*0.75+x[1], pad+2)
	}
	// Always in a stack, the find bar over it when open, or a region
	// screenshot's capture: the terminal keeps its place in the tree.
	term.ContextMenu(func() *zp.El { return pj.termMenuItems(p) })
	layers := []*zp.El{term}
	switch f := pj.freeze; {
	case p == pj.shooting:
		term.Scrollbar(zp.TermBarHidden) // left out of the capture
	case f != nil && f.pane == p:
		layers = append(layers, pj.freezeLayers(f)...)
	case p.finding != nil:
		layers = append(layers, pj.findBar(t, p))
	}
	if rs != nil {
		if d := rs.downNow(p.rexBlock); d != nil {
			layers = append(layers, pj.downNote(t, d))
		}
	}
	return pj.paneFrame(tb, p, t, focused, border, strip, zp.Stack(layers...).Grow(1), wait)
}

// focusColour is a focused pane's frame: the accent, see-through; with
// quiet focus a brighter version of the others'; in the System scheme's
// tint, solid and in its hue (tinted).
func (pj *jumper) focusColour(t *zp.Theme, p *pane) (c zp.Color, tinted bool) {
	bg, _ := pj.tintBg()
	tinted = pj.tintedPane(p)
	switch {
	case pj.settings.QuietFocus: // a brighter version of the others' frame
		c = t.Border.Mix(t.Text, 0.45)
		if tinted { // in the tint's hue, not toward the text's grey
			c = schemes.InTint(c, bg)
		}
	case tinted: // solid, the accent in the tint's frame
		c = t.Border.Mix(t.Accent, tintFocus)
	default:
		c = t.Accent.WithAlpha(0.7)
	}
	return c, tinted
}

// paneFrame is a leaf pane's frame: its header strip over its body.
func (pj *jumper) paneFrame(tb *tab, p *pane, t *zp.Theme, focused bool, border zp.Color, strip, over *zp.El, wait zp.Color) *zp.El {
	pane := zp.Col(
		strip,
		over,
	).Class("pane").Grow(1).Padding(0, 4, 4, 4).
		Bg(t.Surface).Radius(10).Border(1, border).Transition(t.Transition)
	if focused {
		pane.Class("active") // its buttons stay shown
	} else if len(tb.root.leaves()) > 1 {
		pj.inactive(pane)
	}
	pulse := ""
	if wait.A > 0 {
		pulse = countTrigger(p.blockN)
	}
	glow := t.Accent // the glow as focus comes: the accent; in the tint, the frame's colour
	if c, tinted := pj.focusColour(t, p); tinted {
		glow = c
	}
	return pane.Key(p.id+".frame").Effect(glowTrigger(p), focusGlow(glow)).Effect(countTrigger(p.bellN), bellGlow()).
		Effect(pulse, waitPulse(waitColour))
}

// edgeTheme is t for a pane in a full-screen program's colour bg: the
// surface bg, and text that reads on it (the chrome's if it does, else
// white or black).
func edgeTheme(t *zp.Theme, bg zp.Color) *zp.Theme {
	c := *t
	bg = bg.WithAlpha(1)
	fg := t.Text
	if bg.Contrast(fg) < 4.5 {
		fg = zp.Hex("#ffffff")
		if bg.Contrast(zp.Hex("#000000")) > bg.Contrast(fg) {
			fg = zp.Hex("#000000")
		}
	}
	c.Surface, c.Text = bg, fg
	c.TextDim = fg.Mix(bg, 0.35)
	c.Border = bg.Mix(fg, 0.14)
	c.Hover, c.Pressed = fg.WithAlpha(0.1), fg.WithAlpha(0.16)
	return &c
}

// terminal is a pane's terminal, as its profile and the settings say.
func (pj *jumper) terminal(p *pane) *zp.El {
	s := pj.settings
	r := s.resolve(p.profile)
	if p.schemeOver != "" {
		r.scheme = p.schemeOver
	}
	return zp.Terminal(pj.theme, p.id, p.term).
		Scheme(pj.scheme(r.scheme)).Font(pj.termFont(r.font)).Size(pointsToPx(r.size)).
		LineSpacing(s.LineSpacing).MinContrast(s.MinContrast).BgOpacity(s.Opacity).
		BoldBright(s.BoldBright).CursorBlink(blinks[s.CursorBlink]).
		PasteConfirm(s.ConfirmPaste).PasteTrim(s.TrimPaste).ReportTyping(p.wantsTyping()).
		Italic(s.Italic).MarginFollows(s.MarginFollows).CursorShape(cursorShapes[s.CursorShape]).Scrollbar(scrollbars[s.ScrollbarAt]).ReportSilence(pj.quiet()).
		DropPaste(!pj.dropsUpload(p)). // a remote server's: copied there
		FileLinks(true, pj.fileExists(p)).
		Grow(1).Padding(s.Padding*0.75, s.Padding+2).Radius(7)
}

// card is a tab's place in the sidebar: a live thumbnail of its focused
// pane, and its title.
func (pj *jumper) card(tb *tab, shown bool) *zp.El {
	t := pj.paneChrome(tb.focus)
	// The title row: the protocol icon, the title in bold, and on the
	// right a dot for unseen output and the close button (on hover).
	row := []*zp.El{
		zp.Icon(protocolIcon(tb.focus), 14).Shrink(0),
		zp.Text(tabTitle(tb)).Size(12).Bold().Ellipsis().Grow(1).MinW(zp.Px(0)),
	}
	if tb.unseen {
		row = append(row, zp.Dot(t.Accent, 7).Tooltip("Output since you last looked"))
	}
	row = append(row, zp.IconButton(t, tb.id+".close-tab", zp.IconClose).Size(12).
		Class("card-close").Transition(t.Transition).Tooltip("Close tab (Ctrl+Shift+W)"))
	preview := pj.thumb(tb, tb.root).H(zp.Px(pj.thumbH())).Grow(0)
	if r := tabStatus(tb); r != nil {
		preview = zp.Stack(preview,
			zp.Col(zp.Row(statusPill(r, t.Accent)).MinW(zp.Px(0))).Align(zp.Start).Padding(5)).H(zp.Px(pj.thumbH()))
	}
	card := zp.Col(
		preview,
		zp.Col(
			zp.Row(row...).Align(zp.Center).Gap(6).H(zp.Px(18)),
			// What it is: the program running, and where.
			zp.Text(tabDetail(tb)).Size(11).Fg(t.TextDim).Ellipsis().MinW(zp.Px(0)).Margin(0, 0, 0, 20),
		).Gap(1),
	).ID(tb.id + ".card").Class("card").Gap(6).Padding(cardPad).Radius(8).Cursor(zp.CursorPointer).
		Transition(t.Transition / 2)
	pj.cardState(card, tb, shown)
	return card
}

// cardState styles a card, full or compact, as zeropoint's tabs are (the
// shown tab's raised, the others plain until hovered; TabLook), tinted
// while its program waits on you, and gives it its menu.
func (pj *jumper) cardState(card *zp.El, tb *tab, shown bool) {
	ct := pj.ct
	if ct == nil {
		ct = pj.chrome()
	}
	pulse := "" // "" when it isn't waiting: the pulse stops
	if blocked(tb) {
		pulse = countTrigger(tb.blockN)
	}
	card.Effect(countTrigger(tb.bellN), bellGlow()).Effect(pulse, waitPulse(waitColour))
	zp.TabLook(ct, card, shown)
	if pj.settings.TintBlocked && blocked(tb) { // a program waiting on you tints its card
		tint := statusColour(tabStatus(tb), ct.Accent)
		base := ct.Window
		if shown {
			base = ct.Surface
		}
		card.Bg(base.Mix(tint, 0.28)).Border(1, tint.WithAlpha(0.8))
		if !shown {
			hover := ct.Hover.Mix(tint, 0.28)
			card.Hover(func(s *zp.Style) { s.Background = hover })
		}
	}
	card.ContextMenu(func() *zp.El { return pj.cardMenu(tb) })
}

// tabDetail is a card's second line, as PuddleJumper's: the program in
// the focused pane's foreground (if it isn't the shell at its prompt),
// and its directory.
func tabDetail(tb *tab) string {
	p := tb.focus
	if p == nil {
		return ""
	}
	if tb.remote != nil {
		return tb.remote.detail()
	}
	dir := shortDir(dirOf(p))
	if prog, ok := busyOf(p); ok && prog != "" {
		if dir == "" {
			return prog
		}
		return prog + " · " + dir
	}
	return dir
}

// cardGap is the space between cards: less between compact ones.
func (pj *jumper) cardGap() float32 {
	if pj.settings.Compact {
		return 6
	}
	return 8
}

// The sidebar's spacing: its padding, and a card's.
const (
	sidebarPad = 10
	cardPad    = 8
)

// thumbH is a card's preview height: its width, shaped like the panes'
// area (the window right of the sidebar, inside its margins).
func (pj *jumper) thumbH() float32 {
	w := pj.settings.SidebarWidth - 2*sidebarPad - 2*cardPad - 2 // a card's border
	areaW := pj.winW - pj.settings.SidebarWidth - sidebarPad
	areaH := pj.winH - sidebarPad
	if areaW <= 0 || areaH <= 0 {
		return w * 10 / 16 // before the first Resize
	}
	return max(40, min(w*areaH/areaW, 2*w))
}

// thumb is a tab's preview: its panes' terminals, arranged as its splits
// are, the focused one outlined when there are several.
func (pj *jumper) thumb(tb *tab, p *pane) *zp.El {
	if p.layers {
		return pj.thumb(tb, p.a) // a Rex window's tiled panes
	}
	t := pj.paneChrome(tb.focus)
	if p.leaf() {
		var e *zp.El
		if p.web != nil {
			e = webThumb(t, p)
		} else {
			e = zp.TerminalPreview(t, p.term).Grow(1).Radius(4).Clip()
		}
		if p == tb.focus && !tb.root.leaf() {
			e.Border(1, t.Accent.WithAlpha(0.8))
		}
		return e
	}
	a := pj.thumb(tb, p.a).Grow(p.ratio).Basis(zp.Px(0)).MinW(zp.Px(0)).MinH(zp.Px(0))
	b := pj.thumb(tb, p.b).Grow(1 - p.ratio).Basis(zp.Px(0)).MinW(zp.Px(0)).MinH(zp.Px(0))
	if p.vertical {
		return zp.Col(a, b).Gap(2).Grow(1)
	}
	return zp.Row(a, b).Gap(2).Grow(1)
}

// shortDir is a directory for a title strip: ~ for home.
func shortDir(dir string) string {
	if dir == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil {
		if dir == home {
			return "~"
		}
		if rel, ok := strings.CutPrefix(dir, home+string(filepath.Separator)); ok {
			return "~/" + rel
		}
	}
	return dir
}

// barTitle is the toolbar's title: the tab's, unless the desktop is
// drawing the window's frame, whose title bar has it already.
func (pj *jumper) barTitle() string {
	if pj.win != nil && pj.win.ServerDecorated() {
		return ""
	}
	return pj.titleText()
}

// modal is zp.Modal with the command palette's backdrop, a light dim and
// no blur: a backdrop blur samples the whole window behind it every frame,
// which drags on a Mac's GPU.
func modal(t *zp.Theme, id string, open bool, dialog *zp.El) *zp.El {
	return zp.Modal(t, id, open, dialog).BackdropBlur(0).Bg(zp.Hex("#000000").WithAlpha(0.25))
}
