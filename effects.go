package main

import (
	"log"
	"strconv"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

// Effects (zeropoint's): a glow round a pane as focus moves to it, at the
// level Settings › Appearance › Effects says; the desktop's "no
// animations" turns motion off and the effects down.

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

func glowTrigger(p *pane) string {
	if p.glowN == 0 {
		return ""
	}
	return strconv.Itoa(p.glowN)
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

// focusGlow is about 300 ms of the accent round the pane, within
// glowRoom.
func focusGlow(t *zp.Theme) zp.Glow {
	return zp.Glow{Color: t.Accent.WithAlpha(0.85), Spread: 2, Blur: 12,
		Rise: 50 * time.Millisecond, Hold: 30 * time.Millisecond, Decay: 220 * time.Millisecond}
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
