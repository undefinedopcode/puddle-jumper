package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

// Screenshots, as PuddleJumper's. Screenshot Terminal (Ctrl+Shift+P)
// takes the focused pane's terminal: its grid and margin, without the
// scrollbar or the find bar. Screenshot Region (Ctrl+Shift+S, the
// toolbar's camera) freezes it and lets you drag out a rectangle, snapped
// to whole cells, or to the pixel with Shift held; a label gives its size.
// Escape or a right click cancels, as do switching tab and resizing the
// window. Either way the image goes to the clipboard, and for ten seconds
// the status bar offers Save…. Captures are at the display's resolution.

var iconCamera = lucide("camera")

// shotOffered is how long the status bar offers to save a screenshot.
const shotOffered = 10 * time.Second

// frozen is a pane's terminal as captured for a region screenshot, shown
// in its place while the region is dragged out.
type frozen struct {
	tab   *tab
	pane  *pane
	img   *image.RGBA
	data  *zp.ImageData
	grid  image.Rectangle // the terminal's grid in img
	cell  image.Point     // its cells (physical pixels)
	scale float32

	dragging bool
	from, to [2]float32 // the drag's ends, logical pixels in the terminal
	free     bool       // Shift: to the pixel, not the cell
}

// shotOffer is the last screenshot, while the status bar offers to save it.
type shotOffer struct {
	png []byte
	gen int
}

// startShot captures t's focused pane's terminal: for a region to be
// dragged out of, or the whole of it.
func (pj *jumper) startShot(t *tab, region bool) {
	p := t.focus
	if p == nil || p.term == nil {
		return
	}
	pj.freeze = nil
	pj.shooting, pj.shotRegion = p, region
	// After the frame without the scrollbar and find bar (the loop shows
	// it before running posts).
	pj.post(func() { pj.win.Capture(p.id) })
}

// region is the selection in f.img, physical pixels: snapped out to whole
// cells within the grid, or with free to the pixel.
func (f *frozen) region() image.Rectangle {
	x0, x1 := min(f.from[0], f.to[0])*f.scale, max(f.from[0], f.to[0])*f.scale
	y0, y1 := min(f.from[1], f.to[1])*f.scale, max(f.from[1], f.to[1])*f.scale
	r := image.Rect(int(x0), int(y0), int(x1+0.999), int(y1+0.999))
	if f.free || f.cell.X <= 0 || f.cell.Y <= 0 || f.grid.Empty() {
		return r.Intersect(f.img.Rect)
	}
	g, c := f.grid, f.cell
	down := func(v, o, s int) int {
		d := v - o
		if d < 0 {
			return o - ((-d+s-1)/s)*s
		}
		return o + d/s*s
	}
	up := func(v, o, s int) int { return -down(-v, -o, s) }
	clamp := func(v, lo, hi int) int { return min(max(v, lo), hi) }
	// Into the grid (a drag in the margin takes its nearest cells), then
	// out to whole cells.
	r = image.Rect(clamp(r.Min.X, g.Min.X, g.Max.X-c.X), clamp(r.Min.Y, g.Min.Y, g.Max.Y-c.Y),
		clamp(r.Max.X, g.Min.X, g.Max.X), clamp(r.Max.Y, g.Min.Y, g.Max.Y))
	r = image.Rect(down(r.Min.X, g.Min.X, c.X), down(r.Min.Y, g.Min.Y, c.Y),
		up(r.Max.X, g.Min.X, c.X), up(r.Max.Y, g.Min.Y, c.Y))
	r.Max.X = max(r.Max.X, r.Min.X+c.X) // at least a cell
	r.Max.Y = max(r.Max.Y, r.Min.Y+c.Y)
	return r.Intersect(g)
}

// sizeLabel is the selection's size as the label shows it.
func (f *frozen) sizeLabel(r image.Rectangle) string {
	if f.free || f.cell.X <= 0 || f.cell.Y <= 0 {
		return fmt.Sprintf("%d × %d px", r.Dx(), r.Dy())
	}
	return fmt.Sprintf("%d × %d", r.Dx()/f.cell.X, r.Dy()/f.cell.Y)
}

// freezeLayers are what go over a frozen pane's terminal: the capture,
// and over it where the selection is.
func (pj *jumper) freezeLayers(f *frozen) []*zp.El {
	accent := pj.theme.Accent
	var sel image.Rectangle
	label := ""
	if f.dragging {
		sel = f.region()
		label = f.sizeLabel(sel)
	}
	sc := f.scale
	paint := func(p *zp.Painter) {
		w, h := p.Size()
		dim := zp.Hex("#000000").WithAlpha(0.4)
		if sel.Empty() {
			p.Rect(0, 0, w, h, dim)
			return
		}
		x0, y0 := float32(sel.Min.X)/sc, float32(sel.Min.Y)/sc
		x1, y1 := float32(sel.Max.X)/sc, float32(sel.Max.Y)/sc
		p.Rect(0, 0, w, y0, dim)
		p.Rect(0, y1, w, h-y1, dim)
		p.Rect(0, y0, x0, y1-y0, dim)
		p.Rect(x1, y0, w-x1, y1-y0, dim)
		p.Box(x0, y0, x1-x0, y1-y0, zp.BoxStyle{BorderWidth: 1.5, Border: accent})
		// The size, below the selection's bottom right (above it at the
		// foot).
		st := zp.TextStyle{Size: 12, Color: zp.Hex("#ffffff")}
		tw, th := p.MeasureText(label, st)
		lx := min(max(x1-tw-12, 0), w-tw-12)
		ly := y1 + 4
		if ly+th+6 > h {
			ly = max(y0-th-10, 0)
		}
		p.Box(lx, ly, tw+12, th+6, zp.BoxStyle{Fill: zp.Hex("#000000").WithAlpha(0.75), Radius: [4]float32{4, 4, 4, 4}})
		p.Text(lx+6, ly+3, label, st)
	}
	return []*zp.El{
		zp.Image(f.data).Fit(zp.FitFill).Radius(7),
		zp.Canvas(paint).ID(f.pane.id + ".shot").Draggable().Focusable().
			Tooltip("Drag out a region (Shift: to the pixel); Escape cancels"),
	}
}

// shotEvent handles captures, the region drag and the offer to save; it
// reports whether ev was one of theirs.
func (pj *jumper) shotEvent(ev zp.Event) bool {
	f := pj.freeze
	switch e := ev.(type) {
	case zp.Captured:
		if pj.savedShot(e) {
			return true
		}
		p := pj.shooting
		if p == nil || e.ID != p.id {
			return false
		}
		pj.shooting = nil
		if e.Image == nil {
			return true
		}
		if !pj.shotRegion {
			pj.copyShot(e.Image)
			return true
		}
		_, t, _ := pj.paneOf(p.id)
		if t != pj.current() {
			return true // moved on meanwhile
		}
		pj.freeze = &frozen{tab: t, pane: p, img: e.Image, data: zp.NewImage(e.Image),
			grid: e.Grid, cell: e.Cell, scale: e.Scale}
		pj.focusTo = p.id + ".shot" // for Escape
	case zp.Drag:
		if f == nil || e.ID != f.pane.id+".shot" {
			return false
		}
		if e.Phase == zp.DragStart {
			f.from = [2]float32{e.X - e.DX, e.Y - e.DY}
		}
		f.to, f.free, f.dragging = [2]float32{e.X, e.Y}, e.Mods&zp.ModShift != 0, true
		if e.Phase == zp.DragEnd {
			if r := f.region(); !r.Empty() {
				pj.copyShot(f.img.SubImage(r).(*image.RGBA))
			}
			pj.endFreeze()
		}
	case zp.Click:
		switch {
		case e.ID == "shot.save":
			pj.saveShot()
		case f != nil && e.ID == f.pane.id+".shot":
			if e.Button == zp.ButtonRight {
				pj.endFreeze()
			}
		default:
			return false
		}
	case zp.KeyPress:
		if f == nil || e.Key != zp.KeyEscape {
			return false
		}
		pj.endFreeze()
	case zp.Resize:
		pj.endFreeze()
		return false // others' too
	default:
		return false
	}
	return true
}

// endFreeze ends a region screenshot, the keyboard back to the pane.
func (pj *jumper) endFreeze() {
	f := pj.freeze
	if f == nil {
		return
	}
	pj.freeze = nil
	if f.tab == pj.current() {
		pj.focus(f.tab, f.pane)
	}
}

// checkFreeze ends a region screenshot whose pane isn't shown now, and
// closes a terminal menu's.
func (pj *jumper) checkFreeze() {
	shown := func(p *pane) bool { t := pj.current(); return t != nil && t.root.find(p.id) != nil }
	if f := pj.freeze; f != nil && (f.tab != pj.current() || !shown(f.pane)) {
		pj.freeze = nil
	}
	if m := pj.termMenuOpen; m != nil && !shown(m.pane) {
		pj.termMenuOpen = nil
	}
}

// copyShot puts img on the clipboard as a PNG, and offers to save it.
func (pj *jumper) copyShot(img *image.RGBA) {
	go func() {
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			pj.post(func() { pj.reportErr(err) })
			return
		}
		if pj.app != nil { // nil in tests
			pj.app.SetClipboardData("image/png", b.Bytes())
		}
		pj.post(func() {
			pj.shotGen++
			gen := pj.shotGen
			pj.shot = &shotOffer{png: b.Bytes(), gen: gen}
			time.AfterFunc(shotOffered, func() {
				pj.post(func() {
					if pj.shot != nil && pj.shot.gen == gen {
						pj.shot = nil
					}
				})
			})
		})
	}()
}

// shotName is the name a screenshot is offered to be saved under.
func shotName(t time.Time) string {
	return "puddlejumper-" + t.Format("20060102-150405") + ".png"
}

// saveShot asks where to save the last screenshot, and writes it there.
func (pj *jumper) saveShot() {
	s := pj.shot
	if s == nil {
		return
	}
	pj.shot = nil
	folder := ""
	if home, err := os.UserHomeDir(); err == nil {
		if d := filepath.Join(home, "Pictures"); isDir(d) {
			folder = d
		}
	}
	go func() {
		path, err := desktop.SaveFile(context.Background(), desktop.FileDialog{
			Title: "Save Screenshot", AcceptLabel: "Save", Folder: folder, Name: shotName(time.Now()),
			Filters: []desktop.FileFilter{{Name: "PNG images", Patterns: []string{"*.png"}}},
		})
		if err == nil {
			err = os.WriteFile(path, s.png, 0o644)
		}
		if err != nil && !errors.Is(err, desktop.ErrCancelled) {
			pj.post(func() { pj.reportErr(err) })
		}
	}()
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}
