package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

// workspace is a named group of tabs, such as one per project. One is
// shown at a time; the others' programs keep running.
type workspace struct {
	id     string
	name   string
	colour string // "#rrggbb", or "" for none
	root   string // where its new tabs start ("" for none)
	tabs   []*tab
	active int  // the tab shown
	unseen bool // output in it since it was last shown
	// hold: the shown tab kept while its restored sessions reattach
	// (shown.go).
	hold *shownHold
}

// workspaceColours are offered for a workspace's dot (PuddleJumper's
// first three among them).
var workspaceColours = []string{"#57a64a", "#3aa6a0", "#4a8fe0", "#8a63d2", "#d65d9a", "#d0534f", "#e0a030", "#9a9a9a"}

// wsDraft is the workspace dialog's fields: a new workspace, or edits to
// one.
type wsDraft struct {
	ws                 *workspace // nil: a new one
	name, root, colour string
	move               *tab // a new one's first tab, moved there (else a new tab)
}

func (pj *jumper) newSpace(name, root, colour string) *workspace {
	w := &workspace{id: newUUID(), name: name, root: root, colour: colour}
	pj.spaces = append(pj.spaces, w)
	return w
}

// switchTo shows workspace i.
func (pj *jumper) switchTo(i int) {
	if i < 0 || i >= len(pj.spaces) {
		return
	}
	pj.cur = i
	w := pj.spaces[i]
	w.unseen = false
	pj.show(w.active)
}

// closeSpace closes a workspace and its tabs; the last can't be closed.
func (pj *jumper) closeSpace(w *workspace) {
	i := slices.Index(pj.spaces, w)
	if i < 0 || len(pj.spaces) == 1 {
		return
	}
	// Its sessions are left running, detached.
	for _, s := range slices.Clone(pj.tmux) {
		if s.ws == w && !s.ended {
			s.detach()
			s.end("")
		}
	}
	for _, s := range slices.Clone(pj.rex) {
		if s.ws == w {
			s.detach()
		}
	}
	for _, t := range w.tabs {
		for _, p := range t.root.leaves() {
			if p.term != nil {
				p.term.Close()
			}
		}
	}
	pj.spaces = slices.Delete(pj.spaces, i, i+1)
	if pj.cur > i || pj.cur >= len(pj.spaces) {
		pj.cur = max(0, pj.cur-1)
	}
	pj.switchTo(pj.cur)
}

// otherUnseen says whether a workspace not shown has unseen output.
func (pj *jumper) otherUnseen() bool {
	return slices.ContainsFunc(pj.spaces, func(w *workspace) bool { return w.unseen })
}

// ------------------------------------------------------------------ view --

func colourOf(s string) (zp.Color, bool) {
	if s == "" {
		return zp.Color{}, false
	}
	return zp.Hex(s), true
}

// spaceDot is a workspace's colour dot (a ring if it has none).
func (pj *jumper) spaceDot(w *workspace, size float32) *zp.El {
	if c, ok := colourOf(w.colour); ok {
		return zp.Dot(c, size)
	}
	return zp.Col().W(zp.Px(size)).H(zp.Px(size)).Radius(size/2).Border(1.5, pj.theme.TextDim).Shrink(0)
}

// spaceHeader is the switcher above the sidebar's cards: the workspace's
// dot and name, a dot if another has unseen output, and its menu.
func (pj *jumper) spaceHeader() *zp.El {
	t := pj.ct
	w := pj.space()
	row := zp.Row(pj.spaceDot(w, 10), zp.Text(w.name).Bold().Ellipsis().Shrink(1).MinW(zp.Px(0)))
	if pj.otherUnseen() {
		row.Kids(zp.Dot(t.Accent, 6).Tooltip("Output in another workspace"))
	}
	row.Kids(zp.Icon(zp.IconChevronDown, 14).Fg(t.TextDim))
	row.ID("ws").Align(zp.Center).Justify(zp.Center).Gap(8).Padding(6, 10).Radius(t.ControlRadius).Cursor(zp.CursorPointer).
		Hover(func(s *zp.Style) { s.Background = t.Hover }).
		Tooltip("Workspaces (Ctrl+Shift+PgUp / PgDown)").
		Popover(pj.wsMenu, pj.spaceMenu())
	if pj.wsMenu {
		row.Bg(t.Pressed)
	}
	return row
}

func (pj *jumper) spaceMenu() *zp.El {
	t := pj.theme
	var items []*zp.El
	for i, w := range pj.spaces {
		tick := zp.Icon(zp.IconCheck, 14).Fg(t.Accent)
		if i != pj.cur {
			tick.Opacity(0)
		}
		row := zp.Row(tick, pj.spaceDot(w, 8), zp.Text(w.name), zp.Spacer())
		if w.unseen {
			row.Kids(zp.Dot(t.Accent, 6))
		}
		row.Kids(zp.Text(fmt.Sprint(len(w.tabs))).Fg(t.TextDim).Size(t.FontSize-1).Margin(0, 0, 0, 16))
		items = append(items, menuRow(t, row, "ws.go."+w.id))
	}
	items = append(items, zp.MenuSeparator(t),
		zp.MenuItem(t, "ws.new", "New Workspace…", ""),
		zp.MenuItem(t, "ws.edit", "Edit Workspace…", ""))
	if len(pj.spaces) > 1 {
		items = append(items, zp.MenuItem(t, "ws.close", "Close Workspace", ""))
	}
	return zp.Menu(t, items...).MinW(zp.Px(220))
}

// menuRow styles row as a menu item that sends Click{ID: id}.
func menuRow(t *zp.Theme, row *zp.El, id string) *zp.El {
	return row.ID(id).Focusable().Align(zp.Center).Gap(6).Padding(5, 10, 5, 6).Radius(5).
		Cursor(zp.CursorPointer).Transition(t.Transition / 2).
		Hover(func(s *zp.Style) { s.Background = t.Hover }).
		Focused(func(s *zp.Style) { s.Background = t.Accent.WithAlpha(0.25) })
}

// emptySpace fills a workspace without tabs.
func (pj *jumper) emptySpace() *zp.El {
	t := pj.ct
	return zp.Col(
		zp.Text(pj.space().name).Bold().Size(t.FontSize+4),
		zp.Text("No tabs here yet.").Fg(t.TextDim),
		zp.Row(zp.PrimaryButton(t, "new", "New Tab"), zp.Button(t, "ws.close", "Close Workspace")).Gap(8).Margin(8, 0, 0, 0),
	).Align(zp.Center).Justify(zp.Center).Gap(6).Grow(1)
}

// spaceDialog is the New and Edit Workspace dialog.
func (pj *jumper) spaceDialog() *zp.El {
	t := pj.theme
	d := pj.wsEdit
	if d == nil {
		d = &wsDraft{}
	}
	title, ok := "New Workspace", "Create"
	if d.ws != nil {
		title, ok = "Edit Workspace", "Save"
	}
	swatch := func(c string) *zp.El {
		var dot *zp.El
		if col, has := colourOf(c); has {
			dot = zp.Dot(col, 18)
		} else {
			dot = zp.Col().W(zp.Px(18)).H(zp.Px(18)).Radius(9).Border(1.5, t.TextDim)
		}
		ring := zp.Row(dot).ID("ws.colour."+strings.TrimPrefix(c, "#")).Padding(3).Radius(14).Cursor(zp.CursorPointer).
			Border(2, zp.Transparent).Hover(func(s *zp.Style) { s.BorderColor = t.Border })
		if c == d.colour {
			ring.Border(2, t.Accent)
		}
		return ring
	}
	var swatches []*zp.El
	for _, c := range append([]string{""}, workspaceColours...) {
		swatches = append(swatches, swatch(c))
	}
	label := func(s string) *zp.El { return zp.Text(s).Fg(t.TextDim).Size(t.FontSize - 1) }
	body := zp.Col(
		zp.Text(title).Bold().Size(t.FontSize+2),
		zp.Col(label("Name"), zp.TextInput(t, "ws.name", d.name).Placeholder("Workspace").AutoFocus()).Gap(4),
		zp.Col(label("Folder: where its new tabs start"),
			zp.Row(zp.TextInput(t, "ws.root", d.root).Placeholder("None").Grow(1),
				zp.Button(t, "ws.choose", "Choose…")).Gap(8)).Gap(4),
		zp.Col(label("Colour"), zp.Row(swatches...).Gap(2)).Gap(4),
		zp.Row(zp.Spacer(), zp.Button(t, "ws.cancel", "Cancel"), zp.PrimaryButton(t, "ws.ok", ok)).Gap(8).Margin(6, 0, 0, 0),
	).Gap(12).W(zp.Px(420))
	return zp.Modal(t, "ws.dialog", pj.wsEdit != nil, body)
}

// closeSpaceBox asks before closing a workspace with programs running.
func (pj *jumper) closeSpaceBox() *zp.El {
	m := zp.Message{Title: "Close workspace?", Buttons: []zp.MessageButton{
		{ID: "ws.close.cancel", Label: "Cancel", Default: true},
		{ID: "ws.close.ok", Label: "Close Workspace", Kind: zp.ButtonDanger},
	}}
	if w := pj.wsClosing; w != nil {
		m.Text = fmt.Sprintf("Programs are still running in workspace “%s”. Closing it will terminate them.", w.name)
		m.Detail = listOf(pj.wsRunning)
	}
	return zp.MessageBox(pj.theme, "ws.close.box", pj.wsClosing != nil, m)
}

// ---------------------------------------------------------------- events --

// spaceEvent handles the workspace switcher's and dialogs' events; it
// reports whether ev was one.
func (pj *jumper) spaceEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.Dismiss:
		if e.ID != "ws" {
			return false
		}
		pj.wsMenu = false
	case zp.Submit:
		if pj.wsEdit == nil || (e.ID != "ws.name" && e.ID != "ws.root") {
			return false
		}
		pj.finishSpaceDialog()
	case zp.TextChanged:
		d := pj.wsEdit
		if d == nil {
			return false
		}
		switch e.ID {
		case "ws.name":
			d.name = e.Text
		case "ws.root":
			d.root = e.Text
		default:
			return false
		}
	case zp.Click:
		id := e.ID
		if !strings.HasPrefix(id, "ws") {
			return false
		}
		switch {
		case id == "ws":
			pj.wsMenu = !pj.wsMenu
		case strings.HasPrefix(id, "ws.go."):
			pj.wsMenu = false
			for i, w := range pj.spaces {
				if w.id == strings.TrimPrefix(id, "ws.go.") {
					pj.switchTo(i)
				}
			}
		case id == "ws.new":
			pj.wsMenu = false
			pj.wsEdit = &wsDraft{colour: workspaceColours[len(pj.spaces)%len(workspaceColours)]}
		case id == "ws.edit":
			pj.wsMenu = false
			w := pj.space()
			pj.wsEdit = &wsDraft{ws: w, name: w.name, root: w.root, colour: w.colour}
		case id == "ws.close":
			pj.wsMenu = false
			if w := pj.space(); len(pj.spaces) > 1 {
				if rs := runningIn(w); len(rs) > 0 && pj.settings.ConfirmClose {
					pj.wsClosing, pj.wsRunning = w, rs
				} else {
					pj.closeSpace(w)
				}
			}
		case id == "ws.close.ok":
			if w := pj.wsClosing; w != nil {
				pj.wsClosing = nil
				pj.closeSpace(w)
			}
		case id == "ws.close.cancel", id == "ws.close.box":
			pj.wsClosing = nil
			pj.refocus()
		case strings.HasPrefix(id, "ws.colour."):
			if d := pj.wsEdit; d != nil {
				d.colour = ""
				if c := strings.TrimPrefix(id, "ws.colour."); c != "" {
					d.colour = "#" + c
				}
			}
		case id == "ws.choose":
			if d := pj.wsEdit; d != nil {
				pj.chooseFolder(d)
			}
		case id == "ws.ok":
			pj.finishSpaceDialog()
		case id == "ws.cancel", id == "ws.dialog":
			pj.wsEdit = nil
			pj.refocus()
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// chooseFolder asks the desktop for the workspace's folder (a portal
// dialog, off this goroutine); choosing one names an unnamed workspace.
func (pj *jumper) chooseFolder(d *wsDraft) {
	start := expandHome(d.root)
	go func() {
		paths, err := desktop.OpenFiles(context.Background(), desktop.FileDialog{
			Title: "Workspace Folder", AcceptLabel: "Choose", Directory: true, Folder: start})
		if err != nil {
			if !errors.Is(err, desktop.ErrCancelled) {
				pj.post(func() { pj.reportErr(err) })
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		pj.post(func() {
			if pj.wsEdit != d {
				return
			}
			d.root = tildeHome(paths[0])
			if strings.TrimSpace(d.name) == "" {
				d.name = filepath.Base(paths[0])
			}
		})
	}()
}

func (pj *jumper) finishSpaceDialog() {
	d := pj.wsEdit
	if d == nil {
		return
	}
	name := strings.TrimSpace(d.name)
	if name == "" {
		name = filepath.Base(expandHome(strings.TrimSpace(d.root)))
		if name == "." || name == "/" || name == "" {
			name = fmt.Sprint("Workspace ", len(pj.spaces)+1)
		}
	}
	root := strings.TrimSpace(d.root)
	pj.wsEdit = nil
	if d.ws != nil {
		d.ws.name, d.ws.root, d.ws.colour = name, root, d.colour
		pj.refocus()
		return
	}
	w := pj.newSpace(name, root, d.colour)
	if d.move != nil {
		if from, _ := pj.tabOf(d.move.id); from != nil {
			pj.moveTab(d.move, w)
			pj.switchTo(len(pj.spaces) - 1)
			return
		}
	}
	pj.switchTo(len(pj.spaces) - 1)
	pj.reportErr(pj.newTab(""))
}

// tildeHome writes a path under the home directory with ~.
func tildeHome(p string) string {
	if s := shortDir(p); strings.HasPrefix(s, "~") {
		return s
	}
	return p
}
