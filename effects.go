package main

import (
	"log"
	"strconv"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

// Effects (zeropoint's), at the level Settings › Appearance › Effects
// says; the desktop's "no animations" turns motion off and the effects
// down:
//   - a glow round a pane as focus moves to it;
//   - the panes without the keyboard a little darker (and greyer, opt-in),
//     changing as focus moves;
//   - a bell in a pane in the background: a glow in the warning colour
//     round it, and round its tab's card if that isn't shown;
//   - a program waiting on you: its card and pane pulse three times,
//     then keep a border in its colour (with Tint blocked tabs);
//   - switching tabs crossfades; zooming a pane pops the tab.

var effectLevels = []zp.Option{
	{Value: "full", Label: "Full"}, {Value: "subtle", Label: "Subtle"}, {Value: "off", Label: "Off"},
}

// noteFocusMove counts a move of t's focus to another pane, for its glow:
// not the tab's first pane, nor the window coming back to it.
func noteFocusMove(t *tab) {
	if t.focus == t.glowed {
		return
	}
	if t.glowed != nil && t.focus != nil {
		t.focus.glowN++
	}
	t.glowed = t.focus
}

func glowTrigger(p *pane) string { return countTrigger(p.glowN) }

// countTrigger is an effect's trigger from a count: "" (none yet) at 0.
func countTrigger(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// ringBell is a bell in p: a glow round it if it's in the background
// (not the pane you're typing in), and round its tab's card if that
// isn't the tab shown.
func (pj *jumper) ringBell(t *tab, p *pane) {
	if t != pj.current() {
		t.bellN++
	}
	if p != nil && (t != pj.current() || p != t.focus) {
		p.bellN++
	}
}

// bellColour is a bell's glow, and waitColour a program waiting's pulse:
// the warning colour (statusColour's for blocked).
var bellColour, waitColour = zp.Hex("#e8a317"), zp.Hex("#e8a317")

func bellGlow() zp.Glow {
	return zp.Glow{Color: bellColour.WithAlpha(0.9), Spread: 3, Blur: 12,
		Rise: 60 * time.Millisecond, Hold: 160 * time.Millisecond, Decay: 420 * time.Millisecond}
}

// noteBlocked counts t's program starting to wait on you, for the pulse
// round its card and its pane.
func noteBlocked(t *tab) {
	b := blocked(t)
	if b && !t.wasBlocked {
		t.blockN++
		if p := statusPane(t, tabStatus(t)); p != nil {
			p.blockN++
		}
	}
	t.wasBlocked = b
}

// waitPulse is three pulses of c, a program waiting on you.
func waitPulse(c zp.Color) zp.Pulse {
	return zp.Pulse{Color: c.WithAlpha(0.85), Period: 900 * time.Millisecond, Times: 3, Spread: 2, Blur: 10}
}

// zoomPop: a tab's pane zoomed in or out. Inward (a dip and back), so
// the panes never reach past their room to the window's edge.
var zoomPop = zp.Pop{Scale: 0.985, Duration: 220 * time.Millisecond}

// noteZoom counts t's zoom changing (a Rex window's zoomed pane), for its
// pop.
func noteZoom(t *tab) {
	z := ""
	if s := rexOf(t); s != nil {
		if rw := s.windows[t.rexWindow]; rw != nil {
			if rw.zoom != nil {
				z = "z:" + rw.zoom.id
			} else if rw.tiledZoom != nil {
				z = "t:" + rw.tiledZoom.id
			}
		}
	}
	if z != t.zoomed && t.zoomSeen {
		t.zoomN++
	}
	t.zoomed, t.zoomSeen = z, true
}

// inactive styles a pane without the keyboard (in a tab of more than
// one): a little darker, and greyer if asked; less at Subtle, not at all
// with effects off.
func (pj *jumper) inactive(pane *zp.El) {
	s := pj.settings
	k := map[string]float32{"full": 1, "subtle": 0.6}[s.Effects]
	if k == 0 {
		return
	}
	if s.DimInactive {
		pane.Dim(0.08 * k)
	}
	if s.DesatInactive {
		pane.Saturation(1 - 0.6*k)
	}
}

// crossfadeTabs is how long switching tabs fades for (0: it doesn't).
func (pj *jumper) crossfadeTabs() time.Duration {
	if !pj.settings.CrossfadeTabs || pj.settings.Effects == "off" {
		return 0
	}
	return 200 * time.Millisecond
}

// glowRoom is the space round a pane the focus glow reaches into.
const glowRoom = 12

// paneEdge is the space round the panes, the same on every side: the
// pane gap, or room for the glow (while effects are on).
func (pj *jumper) paneEdge() float32 {
	if pj.settings.Effects == "off" {
		return pj.settings.PaneGap
	}
	return max(pj.settings.PaneGap, glowRoom)
}

// glowPad is the part of paneEdge inside each tab's body, where a body
// that clips (a tmux tab's) still leaves the glow room.
func (pj *jumper) glowPad() float32 {
	if pj.settings.Effects == "off" {
		return 0
	}
	return glowRoom
}

// focusGlow is about 570 ms of the accent round the pane, within
// glowRoom: up quickly, a moment at its height, and a slow fade.
func focusGlow(t *zp.Theme) zp.Glow {
	return zp.Glow{Color: t.Accent.WithAlpha(0.85), Spread: 2, Blur: 12,
		Rise: 50 * time.Millisecond, Hold: 120 * time.Millisecond, Decay: 400 * time.Millisecond}
}

// applyEffects sets the window's effects and motion from the settings.
func (pj *jumper) applyEffects() {
	if pj.win == nil {
		return
	}
	pj.win.SetEffects(map[string]zp.EffectsLevel{"full": zp.EffectsFull, "subtle": zp.EffectsSubtle, "off": zp.EffectsOff}[pj.settings.Effects])
	pj.win.SetReducedMotion(pj.settings.FollowReducedMotion && pj.deskReduced)
}

// watchReducedMotion follows the desktop's "no animations" as it changes.
func (pj *jumper) watchReducedMotion() {
	_, err := desktop.WatchAppearance(func(a desktop.Appearance) {
		pj.post(func() {
			if a.ReducedMotion != pj.deskReduced {
				pj.deskReduced = a.ReducedMotion
				pj.applyEffects()
			}
		})
	})
	if err != nil {
		log.Printf("puddle-jumper: appearance: %v", err)
	}
}
