package main

import (
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/ghostty"
)

// pane is a node of a tab's layout: a terminal or a web page (a leaf), or
// a split of two panes, side by side or (vertical) stacked.
type pane struct {
	glowN      int                   // focus moved to it this many times: its glow's trigger (effects.go)
	bellN      int                   // bells while in the background: its warning glow
	blockN     int                   // its program started waiting on you: its pulse
	edge       *zp.Color             // a full-screen program's background round its edges (TerminalEdge)
	cols, rows int                   // its grid, as last sized
	scrollback int                   // lines kept, as it was started with
	status     map[string]*statusRec // what its programs say they're doing, by record (OSC 7501)
	id         string
	parent     *pane

	// A leaf: a terminal, or a page (web).
	term       *ghostty.Terminal
	web        *webPane
	tmuxPane   int        // tmux's ID for it, in a tmux tab
	inTmux     bool       // a tmux pane
	rexBlock   string     // its Rex block, in a Rex tab
	inRex      bool       // a Rex pane
	rexScreen  [2]int     // its block's size, as the server last said
	rexSplit   string     // a Rex split's split_id
	rexLayer   string     // a floating Rex layer's ID, for its panes
	layers     bool       // a Rex window's layers, not a split: drawn by the window
	tmuxSize   [2]int     // its cells, as tmux last laid it out
	tmuxGen    int        // its resizes, for redrawing once they settle
	tmuxExtra  [2]float32 // room past its cells and frame, drawn as its terminal's margin
	profile    string     // its ID
	schemeOver string     // a colour scheme over its profile's (client.colorscheme.set)
	startDir   string     // where it started
	title      string
	cwd        string
	finding    *paneFind // its find bar, open

	// Program resume (resume.go): its processes' reports, by pid, and what
	// it saves to start again, as last checked.
	resumes     map[int]*resumeRecord
	resumeSaved *sessionResume
	resumeAt    time.Time
	resumeWhy   string // the last check's verdict, when it wasn't kept

	// A split: a takes ratio of the space.
	vertical bool
	ratio    float32
	a, b     *pane
}

func (p *pane) leaf() bool { return p.a == nil }

// leaves are the terminals under p, in order.
func (p *pane) leaves() []*pane {
	if p.leaf() {
		return []*pane{p}
	}
	return append(p.a.leaves(), p.b.leaves()...)
}

// find is the pane under p with this ID.
func (p *pane) find(id string) *pane {
	if p.id == id {
		return p
	}
	if p.leaf() {
		return nil
	}
	if f := p.a.find(id); f != nil {
		return f
	}
	return p.b.find(id)
}

// replace puts n in old's place under old's parent (root is the tab's
// root, set if old was it).
func replace(root **pane, old, n *pane) {
	n.parent = old.parent
	switch {
	case old.parent == nil:
		*root = n
	case old.parent.a == old:
		old.parent.a = n
	default:
		old.parent.b = n
	}
}

// rect is a pane's place in its tab, as fractions of the tab's area.
type rect struct{ x, y, w, h float32 }

// layout is where each leaf under p is, if p fills r.
func (p *pane) layout(r rect, out map[*pane]rect) {
	if p.leaf() {
		out[p] = r
		return
	}
	ra, rb := r, r
	if p.vertical {
		ra.h = r.h * p.ratio
		rb.y, rb.h = r.y+ra.h, r.h-ra.h
	} else {
		ra.w = r.w * p.ratio
		rb.x, rb.w = r.x+ra.w, r.w-ra.w
	}
	p.a.layout(ra, out)
	p.b.layout(rb, out)
}

// neighbor is the leaf next to from in direction (dx, dy): of the leaves
// beside it on that side, the one overlapping it most.
func neighbor(root, from *pane, dx, dy int) *pane {
	rs := map[*pane]rect{}
	root.layout(rect{0, 0, 1, 1}, rs)
	f := rs[from]
	const eps = 1e-4
	overlap := func(a0, a1, b0, b1 float32) float32 { return min(a1, b1) - max(a0, b0) }
	var best *pane
	var bestOv float32
	for _, p := range root.leaves() {
		r := rs[p]
		var beside bool
		var ov float32
		switch {
		case dx > 0:
			beside, ov = abs(r.x-(f.x+f.w)) < eps, overlap(f.y, f.y+f.h, r.y, r.y+r.h)
		case dx < 0:
			beside, ov = abs(r.x+r.w-f.x) < eps, overlap(f.y, f.y+f.h, r.y, r.y+r.h)
		case dy > 0:
			beside, ov = abs(r.y-(f.y+f.h)) < eps, overlap(f.x, f.x+f.w, r.x, r.x+r.w)
		default:
			beside, ov = abs(r.y+r.h-f.y) < eps, overlap(f.x, f.x+f.w, r.x, r.x+r.w)
		}
		if beside && ov > eps && ov > bestOv {
			best, bestOv = p, ov
		}
	}
	return best
}

func abs(v float32) float32 { return max(v, -v) }
