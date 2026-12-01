package main

import (
	"fmt"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// What Rex panes and windows can do that local ones can't, as
// PuddleJumper's: zoom a pane, float it over its window (and dock it
// back), swap it with the next, move it to another window, move a window
// to another session, and undo a close.

const (
	cmdUndoClose = "undo-close"
	cmdZoomPane  = "rex.zoom"
	cmdFloatPane = "rex.float"
	cmdSwapPane  = "rex.swap"
)

// undoFor is how long after a close Undo Close is offered (the server
// keeps what it closed about a minute).
const undoFor = time.Minute

func init() {
	shortcuts = append(shortcuts, zp.Shortcut{ID: cmdUndoClose, Key: 't', Mods: zp.ModCtrl | zp.ModAlt | zp.ModShift})
}

var (
	iconZoomPane   = lucide("maximize-2")
	iconUnzoomPane = lucide("minimize-2")
	iconFloatPane  = lucide("picture-in-picture-2")
)

// rexOf is a tab's Rex session, or nil.
func rexOf(t *tab) *rexSession {
	if t == nil {
		return nil
	}
	s, _ := t.remote.(*rexSession)
	return s
}

// rexCommand runs a Rex command on the current pane; it reports whether
// id was one.
func (pj *jumper) rexCommand(id string) bool {
	if id == cmdUndoClose {
		if s := pj.undoable(); s != nil {
			s.undoClose()
		}
		return true
	}
	if !strings.HasPrefix(id, "rex.") {
		return false
	}
	t := pj.current()
	s := rexOf(t)
	if s == nil || t.focus == nil {
		return true
	}
	p := t.focus
	switch {
	case id == cmdZoomPane:
		s.toggleZoom(p)
	case id == cmdFloatPane:
		if p.rexLayer != "" {
			s.dock(t, p)
		} else {
			s.float(t, p)
		}
	case id == cmdSwapPane:
		s.swapNext(t, p)
	case strings.HasPrefix(id, "rex.move."):
		if to := s.windows[strings.TrimPrefix(id, "rex.move.")]; to != nil {
			s.movePane(p, to)
		}
	}
	return true
}

// undoable is the session a close was last made in, while it can be
// undone.
func (pj *jumper) undoable() *rexSession {
	var last *rexSession
	for _, s := range pj.rex {
		if !s.closedAt.IsZero() && time.Since(s.closedAt) < undoFor && s.conn != nil && s.conn.Has(rex.RevUndoClose) &&
			(last == nil || s.closedAt.After(last.closedAt)) {
			last = s
		}
	}
	return last
}

func (s *rexSession) undoClose() {
	s.closedAt = time.Time{}
	if c := s.conn; c != nil {
		c.Go("client.undo_close", rex.Object{}, func(_ rex.Object, err error) {
			if err != nil {
				s.pj.post(func() { s.pj.reportErr(fmt.Errorf("Undo Close: %w", err)) })
			}
		})
	}
}

// isZoomed reports whether p is zoomed (over the window, or in its tiled
// layer).
func (s *rexSession) isZoomed(t *tab, p *pane) bool {
	rw := s.windows[t.rexWindow]
	return rw != nil && p != nil && (rw.zoom == p || rw.tiledZoom == p)
}

func (s *rexSession) canZoom() bool { return s.conn != nil && s.conn.Has(rex.RevZoom) }

// toggleZoom zooms p, or puts the others back.
func (s *rexSession) toggleZoom(p *pane) {
	if p.rexBlock != "" && s.canZoom() {
		s.call("session.zoom_block", rex.Object{"block_id": p.rexBlock})
	}
}

// float floats p over its window where it is, unless that's (nearly) the
// whole window or too small to use: then in the middle.
func (s *rexSession) float(t *tab, p *pane) {
	if p.rexBlock == "" {
		return
	}
	b := [4]float32{0.2, 0.15, 0.6, 0.6}
	if rw := s.windows[t.rexWindow]; rw != nil && rw.tiled != nil {
		if r, ok := rectIn(rw.tiled, p, [4]float32{0, 0, 1, 1}); ok && r[2] >= 0.15 && r[3] >= 0.15 && r[2]*r[3] < 0.8 {
			b = r
		}
	}
	s.call("session.float_block", rex.Object{"block_id": p.rexBlock, "bounds": []float64{float64(b[0]), float64(b[1]), float64(b[2]), float64(b[3])}})
}

// dock puts a floating pane back in the tiled layer: beside the tiled
// pane under its middle (or the nearest), on the side it leans to.
func (s *rexSession) dock(t *tab, p *pane) {
	rw := s.windows[t.rexWindow]
	if rw == nil || p.rexBlock == "" {
		return
	}
	if rw.tiled == nil {
		return // nothing tiled to dock beside
	}
	mx, my := float32(0.5), float32(0.5)
	for _, f := range rw.floats {
		if f.layer == p.rexLayer {
			mx, my = f.bounds[0]+f.bounds[2]/2, f.bounds[1]+f.bounds[3]/2
		}
	}
	var anchor *pane
	var at [4]float32
	best := float32(-1)
	for _, q := range rw.tiled.leaves() {
		r, ok := rectIn(rw.tiled, q, [4]float32{0, 0, 1, 1})
		if !ok || q.rexBlock == "" {
			continue
		}
		dx := max(0, r[0]-mx, mx-(r[0]+r[2]))
		dy := max(0, r[1]-my, my-(r[1]+r[3]))
		if d := dx*dx + dy*dy; best < 0 || d < best {
			best, anchor, at = d, q, r
		}
	}
	if anchor == nil {
		return
	}
	dx := (mx - (at[0] + at[2]/2)) / at[2]
	dy := (my - (at[1] + at[3]/2)) / at[3]
	dir, side, lean := "horizontal", "after", dx
	if abs32(dy) > abs32(dx) {
		dir, lean = "vertical", dy
	}
	if lean < 0 {
		side = "before"
	}
	s.call("session.move_block", rex.Object{"block_id": p.rexBlock, "anchor_block_id": anchor.rexBlock,
		"direction": dir, "side": side})
}

func abs32(f float32) float32 {
	if f < 0 {
		return -f
	}
	return f
}

// rectIn is where p is in the tree under n, given n's rect (fractions of
// the window): its splits' ratios divide it.
func rectIn(n, p *pane, r [4]float32) ([4]float32, bool) {
	if n == p {
		return r, true
	}
	if n.leaf() {
		return r, false
	}
	a, b := r, r
	if n.vertical {
		a[3] = r[3] * n.ratio
		b[1], b[3] = r[1]+a[3], r[3]-a[3]
	} else {
		a[2] = r[2] * n.ratio
		b[0], b[2] = r[0]+a[2], r[2]-a[2]
	}
	if got, ok := rectIn(n.a, p, a); ok {
		return got, true
	}
	return rectIn(n.b, p, b)
}

// swapNext swaps p with the next pane in its window.
func (s *rexSession) swapNext(t *tab, p *pane) {
	all := t.root.leaves()
	for i, q := range all {
		if q == p && len(all) > 1 {
			other := all[(i+1)%len(all)]
			s.call("session.swap_blocks", rex.Object{"block_id": p.rexBlock, "other_block_id": other.rexBlock})
			return
		}
	}
}

// movePane moves p into another window, beside its focused pane.
func (s *rexSession) movePane(p *pane, to *rexWindow) {
	if to.tiled == nil || p.rexBlock == "" || to.tab.root.find(p.id) != nil {
		return
	}
	anchor := to.tab.focus
	if anchor == nil || anchor.rexLayer != "" || to.tiled.find(anchor.id) == nil {
		anchor = to.tiled.leaves()[0]
	}
	s.call("session.move_block", rex.Object{"block_id": p.rexBlock, "anchor_block_id": anchor.rexBlock, "direction": "horizontal"})
}

func (s *rexSession) canTransfer() bool {
	return s.conn != nil && s.conn.Has(rex.RevTransferWindow) && !s.ended
}

// transferWindow moves a window, its programs running, into another
// session on the server, then shows it there (attaching to it first if
// it isn't here).
func (s *rexSession) transferWindow(t *tab, to string) {
	w := s.windowOf(t)
	if w == "" || to == "" || to == s.id || !s.canTransfer() {
		return
	}
	payload := rex.Object{"session_id": s.id, "window_id": w, "to_session_id": to}
	s.conn.Go("session.transfer_window", payload, func(_ rex.Object, err error) {
		s.pj.post(func() {
			if err != nil {
				s.pj.reportErr(fmt.Errorf("Move Window: %w", err))
				return
			}
			for _, o := range s.pj.rex {
				if o.addr == s.addr && o.id == to && !o.ended {
					o.showWindow(w)
					return
				}
			}
			if err := s.pj.attachRexIn(s.ws, s.addr, to); err != nil {
				s.pj.reportErr(err)
				return
			}
			s.pj.rex[len(s.pj.rex)-1].show = w
		})
	})
}

// showWindow shows a window's tab once the session has it.
func (s *rexSession) showWindow(w string) {
	if rw := s.windows[w]; rw != nil {
		s.pj.goToTab(rw.tab.id)
		return
	}
	s.show = w
}

// ---------------------------------------------------------------- the UI --

// rexPaneButtons are a Rex pane's header buttons: zoom, and float or dock.
func (pj *jumper) rexPaneButtons(t *zp.Theme, tb *tab, p *pane) []*zp.El {
	s := rexOf(tb)
	if s == nil || !p.leaf() {
		return nil
	}
	var out []*zp.El
	if s.canZoom() {
		icon, tip := iconZoomPane, "Zoom pane"
		if s.isZoomed(tb, p) {
			icon, tip = iconUnzoomPane, "Unzoom pane"
		}
		out = append(out, zp.IconButton(t, p.id+".rexzoom", icon).Size(12).Tooltip(tip))
	}
	tip := "Float pane over the window"
	if p.rexLayer != "" {
		tip = "Dock pane"
	}
	return append(out, zp.IconButton(t, p.id+".rexfloat", iconFloatPane).Size(12).Tooltip(tip))
}

// rexTermMenu are a Rex pane's items in its terminal menu.
func (pj *jumper) rexTermMenu(p *pane) []*zp.El {
	_, tb, _ := pj.paneOf(p.id)
	s := rexOf(tb)
	if s == nil {
		return nil
	}
	t := pj.theme
	var items []*zp.El
	items = append(items, zp.MenuSeparator(t))
	if s.canZoom() {
		label := "Zoom Pane"
		if s.isZoomed(tb, p) {
			label = "Unzoom Pane"
		}
		items = append(items, zp.MenuItem(t, "tm."+cmdZoomPane, label, ""))
	}
	float := "Float Pane"
	if p.rexLayer != "" {
		float = "Dock Pane"
	}
	items = append(items, zp.MenuItem(t, "tm."+cmdFloatPane, float, ""),
		disable(zp.MenuItem(t, "tm."+cmdSwapPane, "Swap with Next Pane", ""), len(tb.root.leaves()) < 2))
	var moves []*zp.El
	for _, o := range s.ws.tabs {
		if rw := s.windows[o.rexWindow]; o != tb && rexOf(o) == s && rw != nil && rw.tiled != nil {
			moves = append(moves, menuRow(t, zp.Text(tabTitle(o)), "tm.rex.move."+o.rexWindow).Padding(5, 10, 5, 16))
		}
	}
	if len(moves) > 0 {
		items = append(items, zp.Text("Move Pane to").Fg(t.TextDim).Size(t.FontSize-1).Padding(4, 10, 2, 10))
		items = append(items, moves...)
	}
	return items
}

// rexCardMenu are a Rex window's items in its card's menu: moving it to
// another session on its server.
func (pj *jumper) rexCardMenu(tb *tab) []*zp.El {
	s := rexOf(tb)
	if s == nil || !s.canTransfer() {
		return nil
	}
	t := pj.theme
	items := []*zp.El{zp.MenuSeparator(t), zp.Text("Move Window to").Fg(t.TextDim).Size(t.FontSize-1).Padding(4, 10, 2, 10)}
	for _, o := range pj.rex {
		if o != s && o.addr == s.addr && !o.ended {
			items = append(items, menuRow(t, zp.Text(o.label), "cm.rexmove."+o.id).Padding(5, 10, 5, 16))
		}
	}
	return append(items, menuRow(t, zp.Text("Other Session…"), "cm.rexmove.other").Padding(5, 10, 5, 16))
}

// rexCardEvent runs a card menu's Rex item.
func (pj *jumper) rexCardEvent(tb *tab, id string) {
	if to, ok := strings.CutPrefix(id, "cm.rexmove."); ok {
		s := rexOf(tb)
		if s == nil {
			return
		}
		if to == "other" {
			pj.rexConnect = &rexConnect{move: tb}
			pj.chooseRexSession(s.addr, "")
			return
		}
		s.transferWindow(tb, to)
		return
	}
	pj.rexNewOnEvent(tb, id)
}

// rexPaneEvent handles a Rex pane's header buttons and a floating
// layer's dragging (its title bar moves it, its corner sizes it).
func (pj *jumper) rexPaneEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.Click:
		for _, what := range []string{".rexzoom", ".rexfloat"} {
			if !strings.HasSuffix(e.ID, what) {
				continue
			}
			_, tb, p := pj.paneOf(e.ID)
			if s := rexOf(tb); s != nil && p != nil {
				pj.focus(tb, p)
				if what == ".rexzoom" {
					s.toggleZoom(p)
				} else if p.rexLayer != "" {
					s.dock(tb, p)
				} else {
					s.float(tb, p)
				}
			}
			return true
		}
	case zp.Drag:
		return pj.rexFloatDrag(e)
	}
	return false
}

// rexDrag is a floating layer being moved or sized.
type rexDrag struct {
	s      *rexSession
	rw     *rexWindow
	f      *rexFloat
	size   bool
	bounds [4]float32 // at the start
}

func (pj *jumper) rexFloatDrag(e zp.Drag) bool {
	if e.Phase == zp.DragStart {
		var s *rexSession
		var rw *rexWindow
		var layer string
		size := false
		if l, ok := strings.CutPrefix(e.ID, "rexfloat."); ok && strings.HasSuffix(l, ".size") {
			layer, size = strings.TrimSuffix(l, ".size"), true
			for _, o := range pj.rex {
				for _, w := range o.windows {
					for _, f := range w.floats {
						if f.layer == layer {
							s, rw = o, w
						}
					}
				}
			}
		} else if strings.HasSuffix(e.ID, ".float-move") {
			_, tb, p := pj.paneOf(e.ID)
			if s = rexOf(tb); s != nil && p != nil {
				rw, layer = s.windows[tb.rexWindow], p.rexLayer
			}
		}
		if s == nil || rw == nil || layer == "" {
			return false
		}
		for i, f := range rw.floats {
			if f.layer != layer {
				continue
			}
			pj.rexDragging = &rexDrag{s: s, rw: rw, f: f, size: size, bounds: f.bounds}
			if i != len(rw.floats)-1 {
				s.call("session.raise_layer", rex.Object{"layer_id": layer})
			}
		}
		return pj.rexDragging != nil
	}
	d := pj.rexDragging
	if d == nil || (!strings.HasPrefix(e.ID, "rexfloat.") && !strings.HasSuffix(e.ID, ".float-move")) {
		return false
	}
	area := d.rw.area
	if area[0] <= 0 || area[1] <= 0 {
		return true
	}
	b := d.bounds
	if d.size {
		b[2] = min(max(0.1, b[2]+e.DX/area[0]), 1-b[0])
		b[3] = min(max(0.1, b[3]+e.DY/area[1]), 1-b[1])
	} else {
		b[0] = min(max(0, b[0]+e.DX/area[0]), 1-b[2])
		b[1] = min(max(0, b[1]+e.DY/area[1]), 1-b[3])
	}
	d.f.bounds, d.f.moved = b, time.Now()
	if e.Phase == zp.DragEnd {
		pj.rexDragging = nil
		d.s.call("session.resize_layer", rex.Object{"layer_id": d.f.layer,
			"bounds": []float64{float64(b[0]), float64(b[1]), float64(b[2]), float64(b[3])}})
	}
	return true
}
