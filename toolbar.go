package main

import (
	"fmt"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
)

// The toolbar, as PuddleJumper's, in the window's title bar (zeropoint
// puts it in a bar of its own when the compositor draws the frame): New
// Tab with a profile menu, Close Tab, the splits, Copy and Paste, the
// zoom with the size between, and at the far end what needs you (the
// inbox) and Settings; Find and Screenshot beside Copy and Paste.

var (
	iconNew      = lucide("plus")
	iconCloseTab = lucide("x")
	iconSplitR   = lucide("columns-2")
	iconSplitD   = lucide("rows-2")
	iconCopy     = lucide("copy")
	iconPaste    = lucide("clipboard-paste")
	iconZoomIn   = lucide("zoom-in")
	iconZoomOut  = lucide("zoom-out")
	iconSettings = lucide("settings")
	iconBell     = lucide("bell")
	iconPalette  = lucide("palette")
	iconWindow   = lucide("app-window")
	iconProfiles = lucide("users")
	iconImport   = lucide("folder-open")
	iconEdit     = lucide("pencil")
	iconStar     = lucide("star")
	iconMinus    = lucide("minus")
)

// toolbar is the title bar's buttons, in t: the frame's theme.
func (pj *jumper) toolbar(t *zp.Theme) *zp.El {
	button := func(id string, icon *zp.IconImage, tip, cmd string) *zp.El {
		if k := keysOf(cmd); k != "" {
			tip += " (" + k + ")"
		}
		return zp.IconButton(t, "tb."+id, icon).Tooltip(tip)
	}
	sep := func() *zp.El {
		return zp.Col().W(zp.Px(1)).H(zp.Px(16)).Bg(t.Border).Margin(0, 5)
	}
	var profiles []*zp.El
	for _, p := range pj.settings.Profiles {
		label := p.Name
		if p.ID == pj.settings.DefaultProfile {
			label += "  ★"
		}
		profiles = append(profiles, zp.MenuItem(pj.theme, "profile."+p.ID, label, ""))
	}
	none := pj.current() == nil
	size := zp.Row(zp.Text(fmt.Sprintf("%g pt", pj.settings.FontSize)).Size(t.FontSize-1).NoWrap()).ID("tb.zoom-reset").Shrink(0).
		H(zp.Px(24)).Padding(0, 6).Align(zp.Center).Radius(t.ControlRadius).Fg(t.TextDim).Cursor(zp.CursorPointer).
		Transition(t.Transition).Hover(func(s *zp.Style) { s.Background, s.Foreground = t.Hover, t.Text }).
		Tooltip("Reset zoom (" + keysOf(cmdZoomReset) + ")")

	// The Shell has the toggle in the sidebar layout (full height).
	var sidebar *zp.El
	if pj.settings.WindowLayout != "sidebar" {
		sidebar = button("sidebar", iconSidebar, "Thumbnail sidebar", cmdToggleSidebar)
		if pj.sidebarShown() {
			sidebar.Bg(t.Pressed).Fg(t.Text) // checked
		}
	}
	return zp.Row(
		zp.SplitButton(t, "new", zp.Icon(iconNew, 16).Label("New tab"), pj.profileMenu, zp.Menu(pj.theme, profiles...)).
			Tooltip("New tab ("+keysOf(cmdNewTab)+"); ▾ for a profile"),
		disable(button("close-tab", iconCloseTab, "Close tab", cmdCloseTab), none),
		sep(),
		disable(button("split-right", iconSplitR, "Split right", cmdSplitRight), none),
		disable(button("split-down", iconSplitD, "Split down", cmdSplitDown), none),
		sep(),
		disable(zp.IconButton(t, "tb.copy", iconCopy).Tooltip("Copy (Ctrl+Shift+C)"), none),
		disable(zp.IconButton(t, "tb.paste", iconPaste).Tooltip("Paste (Ctrl+Shift+V)"), none),
		disable(button("find", iconFind, "Find", cmdFind), none),
		disable(button("screenshot", iconCamera, "Screenshot a region", cmdShotRegion), none),
		sep(),
		button("zoom-out", iconZoomOut, "Zoom out", cmdZoomOut),
		size,
		button("zoom-in", iconZoomIn, "Zoom in", cmdZoomIn),
		func() *zp.El {
			if sidebar == nil {
				return nil
			}
			return sep()
		}(),
		sidebar,
		zp.Spacer(),
		pj.inboxButton(t),
		button("settings", iconSettings, "Settings", cmdSettings),
	).Align(zp.Center).Gap(2).Margin(0, 8, 0, 4)
}

// toolbarEvent handles the toolbar's clicks; it reports whether ev was
// one.
func (pj *jumper) toolbarEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.Click:
		if strings.HasPrefix(e.ID, "inbox.") && e.ID != "inbox.menu" {
			pj.inboxOpen = false
			pj.goToTab(strings.TrimPrefix(e.ID, "inbox."))
			return true
		}
		cmd, ok := map[string]string{
			"tb.close-tab": cmdCloseTab, "tb.split-right": cmdSplitRight, "tb.split-down": cmdSplitDown,
			"tb.zoom-out": cmdZoomOut, "tb.zoom-in": cmdZoomIn, "tb.zoom-reset": cmdZoomReset,
			"tb.settings": cmdSettings, "tb.sidebar": cmdToggleSidebar, "tb.find": cmdFind, "tb.screenshot": cmdShotRegion,
		}[e.ID]
		switch {
		case ok:
			pj.command(cmd)
		case e.ID == "tb.copy" || e.ID == "tb.paste":
			if p := pj.focused(); p != nil {
				if e.ID == "tb.copy" {
					pj.win.Copy(p.id)
				} else {
					pj.win.Paste(p.id)
				}
			}
			pj.refocus()
		case e.ID == "inbox.menu":
			pj.inboxOpen = !pj.inboxOpen
		default:
			return false
		}
	case zp.Dismiss:
		if e.ID != "inbox.menu" {
			return false
		}
		pj.inboxOpen = false
	default:
		return false
	}
	return true
}

// needsYou is a tab whose program is waiting on the user, or finished
// or failed since they last looked: the inbox's entries.
type needsYou struct {
	ws  *workspace
	tab *tab
	rec *statusRec
}

func (pj *jumper) inbox() []needsYou {
	var out []needsYou
	for _, w := range pj.spaces {
		for _, t := range w.tabs {
			if r := tabStatus(t); r != nil && rank(r) >= 2 {
				out = append(out, needsYou{w, t, r})
			}
		}
	}
	return out
}

// inboxButton is the bell, with how many tabs need you, and their menu.
func (pj *jumper) inboxButton(t *zp.Theme) *zp.El {
	items := pj.inbox()
	content := []*zp.El{zp.Icon(iconBell, 16)}
	if n := len(items); n > 0 {
		content = append(content, zp.Text(fmt.Sprint(n)).Size(t.FontSize-1).Bold())
	}
	var rows []*zp.El
	mt := pj.theme
	for _, it := range items {
		label := tabTitle(it.tab)
		if len(pj.spaces) > 1 {
			label += " — " + it.ws.name
		}
		rows = append(rows, menuRow(mt, zp.Row(
			zp.Dot(statusColour(it.rec, mt.Accent), 7),
			zp.Text(label).Ellipsis().Shrink(1).MinW(zp.Px(0)),
			zp.Spacer(),
			zp.Text(statusLabel(it.rec)).Fg(mt.TextDim).Size(mt.FontSize-1).Margin(0, 0, 0, 16),
		), "inbox."+it.tab.id))
	}
	if len(rows) == 0 {
		rows = append(rows, zp.Text("Nothing needs you").Fg(mt.TextDim).Padding(6, 10))
	}
	b := zp.Row(content...).ID("inbox.menu").H(zp.Px(24)).Padding(0, 6).Gap(4).Align(zp.Center).
		Radius(t.ControlRadius).Fg(t.TextDim).Cursor(zp.CursorPointer).Transition(t.Transition).
		Hover(func(s *zp.Style) { s.Background, s.Foreground = t.Hover, t.Text }).
		Tooltip("What needs you").
		Popover(pj.inboxOpen, zp.Menu(mt, rows...).MinW(zp.Px(260)))
	// The bell takes the colour of the most pressing.
	var top *statusRec
	for _, it := range items {
		if top == nil || rank(it.rec) > rank(top) {
			top = it.rec
		}
	}
	if top != nil {
		b.Fg(statusColour(top, t.Accent))
	}
	if pj.inboxOpen {
		b.Bg(t.Pressed)
	}
	return b
}

// goToTab shows the tab with this ID, in whichever workspace it is.
func (pj *jumper) goToTab(id string) {
	for wi, w := range pj.spaces {
		for i, t := range w.tabs {
			if t.id == id {
				if wi != pj.cur {
					pj.switchTo(wi)
				}
				pj.show(i)
				return
			}
		}
	}
}

// statusBar is the line along the window's foot, as PuddleJumper's: the
// focused pane's title and what its program says it's doing; its grid,
// scrollback and scheme.
func (pj *jumper) statusBar(t *zp.Theme) *zp.El {
	var left, right string
	if p := pj.focused(); p != nil {
		left = p.title
		if r := mostPressing(p); r != nil {
			said := statusLabel(r)
			if r.msg != "" {
				said += ": " + r.msg
			}
			if left != "" {
				left += "  ·  "
			}
			left += said
		}
		var info []string
		switch {
		case p.web != nil: // a page: where it is, and that it's the reader view
			if s := p.web.z.Status(); s.Loading {
				info = append(info, "Loading…")
			}
			if p.web.z.Reader() {
				info = append(info, "Reader view")
			}
			info = append(info, webHost(p))
		case p.cols > 0:
			info = append(info, fmt.Sprintf("%d × %d", p.cols, p.rows))
		}
		if p.web == nil {
			info = append(info, fmt.Sprintf("scrollback %d", p.scrollback))
			info = append(info, pj.settings.resolve(p.profile).scheme)
		}
		right = strings.Join(info, "   ·   ")
	}
	if pj.statusMsg != "" {
		left = pj.statusMsg
	}
	leftEl := zp.Text(left).Ellipsis().Shrink(1).MinW(zp.Px(0))
	if pj.shot != nil { // for ten seconds after a screenshot
		leftEl = zp.Row(
			zp.Text("Screenshot copied to the clipboard").Shrink(0),
			zp.Text("Save…").ID("shot.save").Fg(t.Accent).Cursor(zp.CursorPointer).Shrink(0).
				Hover(func(s *zp.Style) { s.Foreground = t.Text }).Tooltip("Save it as a PNG file"),
		).Gap(10).Align(zp.Center).Shrink(1).MinW(zp.Px(0))
	}
	return zp.Row(
		leftEl,
		zp.Spacer(),
		zp.Text(right).Shrink(0).Margin(0, 0, 0, 16),
	).ID("statusbar").Align(zp.Center).H(zp.Px(24)).Padding(0, 12).Shrink(0).
		Size(t.FontSize - 1).Fg(t.TextDim)
}
