package main

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// A region snaps out to whole cells of the grid, at least one, within
// it; with Shift, to the pixel.
func TestShotRegion(t *testing.T) {
	f := &frozen{img: image.NewRGBA(image.Rect(0, 0, 200, 100)), grid: image.Rect(10, 6, 190, 96),
		cell: image.Pt(9, 18), scale: 1}
	f.from, f.to = [2]float32{25, 30}, [2]float32{12, 7} // dragged up and left
	if r := f.region(); r != image.Rect(10, 6, 28, 42) || f.sizeLabel(r) != "2 × 2" {
		t.Fatalf("snapped %v %q", r, f.sizeLabel(r))
	}
	f.from, f.to = [2]float32{0, 0}, [2]float32{1, 1} // in the margin: the first cell
	if r := f.region(); r != image.Rect(10, 6, 19, 24) {
		t.Fatalf("from the margin %v", r)
	}
	f.from, f.to = [2]float32{50, 50}, [2]float32{500, 500} // past the grid
	if r := f.region(); r.Max != image.Pt(190, 96) {
		t.Fatalf("past the grid %v", r)
	}
	f.free = true
	f.from, f.to = [2]float32{3, 4}, [2]float32{20.5, 9}
	if r := f.region(); r != image.Rect(3, 4, 21, 9) || f.sizeLabel(r) != "18 × 5 px" {
		t.Fatalf("free %v %q", r, f.sizeLabel(r))
	}
	// At 2x the capture's pixels are twice the drag's.
	f.free, f.scale = false, 2
	f.from, f.to = [2]float32{6, 4}, [2]float32{6, 4}
	if r := f.region(); r != image.Rect(10, 6, 19, 24) {
		t.Fatalf("at 2x %v", r)
	}
}

func TestShotFlow(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.posts = make(chan func(), 64)
	pj.theme = &zp.DarkTheme
	pj.ct = pj.chrome()
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	tb := pj.current()
	p := tb.focus

	// The region command captures the pane, its scrollbar left out.
	pj.command(cmdShotRegion)
	if pj.shooting != p || !pj.shotRegion || len(pj.posts) != 1 {
		t.Fatalf("shooting %v, region %v, posts %d", pj.shooting, pj.shotRegion, len(pj.posts))
	}
	<-pj.posts // the Capture, which needs a window
	img := image.NewRGBA(image.Rect(0, 0, 100, 60))
	pj.shotEvent(zp.Captured{ID: p.id, Image: img, Scale: 1, Grid: image.Rect(5, 3, 95, 57), Cell: image.Pt(10, 18)})
	if pj.freeze == nil || pj.shooting != nil || pj.focusTo != p.id+".shot" {
		t.Fatal("not frozen")
	}
	pj.view() // with the capture and the selection

	// A right click cancels.
	pj.shotEvent(zp.Click{ID: p.id + ".shot", Button: zp.ButtonRight})
	if pj.freeze != nil {
		t.Fatal("a right click didn't cancel")
	}

	// Dragged out, the region is copied and offered to be saved.
	pj.command(cmdShotRegion)
	<-pj.posts
	pj.shotEvent(zp.Captured{ID: p.id, Image: img, Scale: 1, Grid: image.Rect(5, 3, 95, 57), Cell: image.Pt(10, 18)})
	shot := p.id + ".shot"
	pj.shotEvent(zp.Drag{ID: shot, Phase: zp.DragStart, X: 12, Y: 8, DX: 2, DY: 2})
	pj.shotEvent(zp.Drag{ID: shot, Phase: zp.DragMove, X: 30, Y: 25, DX: 20, DY: 19})
	pj.view()
	pj.shotEvent(zp.Drag{ID: shot, Phase: zp.DragEnd, X: 30, Y: 25, DX: 20, DY: 19})
	if pj.freeze != nil {
		t.Fatal("still frozen after the drag")
	}
	pump(t, pj, "the offer", func() bool { return pj.shot != nil })
	got, err := png.Decode(bytes.NewReader(pj.shot.png))
	if err != nil || got.Bounds().Dx() != 30 || got.Bounds().Dy() != 36 { // 3 × 2 cells
		t.Fatalf("copied %v, %v", got.Bounds(), err)
	}
	if n := shotName(time.Date(2026, 12, 1, 9, 5, 7, 0, time.Local)); n != "puddlejumper-20261201-090507.png" {
		t.Fatalf("name %q", n)
	}

	// The whole terminal goes straight to the clipboard.
	pj.shot = nil
	pj.command(cmdShotTerm)
	<-pj.posts
	pj.shotEvent(zp.Captured{ID: p.id, Image: img, Scale: 1})
	if pj.freeze != nil {
		t.Fatal("froze for the whole terminal")
	}
	pump(t, pj, "the whole terminal", func() bool { return pj.shot != nil })
}
