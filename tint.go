package main

import (
	"image"
	"log"
	"runtime"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
	"github.com/undefinedopcode/zeropoint/schemes"
)

// The System scheme in the wallpaper's colour: on a Mac its terminals'
// background is a wash of the wallpaper's (schemes.WallpaperTint), as
// macOS tints windows by the wallpaper behind them, and the panes'
// frames and the sidebar follow it as they follow any scheme. macOS
// doesn't give apps its own tint, so the wallpaper's read and its colour
// worked out (desktop.Wallpaper). The window's theme is tinted with it
// (schemes.TintTheme: settings, the palette, menus, dialogs). Settings › Colours can turn it off or
// give a colour instead (Settings.WallpaperTint).

// tintFade is how long a new tint takes to fade in.
const tintFade = 300 * time.Millisecond

// tintState is the tint and its fade.
type tintState struct {
	wall     *image.RGBA // the wallpaper, small (nil: none read)
	watching bool
	on       bool         // cur is a tint
	cur      schemes.Tint // as drawn
	from, to schemes.Tint // fading from one to the other
	start    time.Time    // the fade's (zero: none)
	ticking  bool         // a goroutine steps the fade
}

// tintBg is the System scheme's background, tinted: ok false where
// there's no tint (off, not a Mac, the wallpaper not read).
func (pj *jumper) tintBg() (zp.Color, bool) {
	v := pj.settings.WallpaperTint
	if strings.HasPrefix(v, "#") {
		return zp.ParseHex(v)
	}
	if v == "off" || !pj.tint.on {
		return zp.Color{}, false
	}
	return pj.tint.cur.Background, true
}

// tintFocus is how much of the accent a focused pane's frame has in the
// tint: solid, so the tint's under it rather than showing through.
const tintFocus = 0.6

// tintedPane says whether a pane's in the System scheme's tint.
func (pj *jumper) tintedPane(p *pane) bool {
	_, ok := pj.tintBg()
	return ok && systemScheme(pj.schemeName(p))
}

// watchWallpaper reads the wallpaper as it changes, on a Mac.
func (pj *jumper) watchWallpaper() {
	if runtime.GOOS != "darwin" || pj.tint.watching {
		return
	}
	pj.tint.watching = true
	_, err := desktop.WatchWallpaper(func(img *image.RGBA) {
		pj.post(func() {
			pj.tint.wall = img
			pj.retint()
		})
	})
	if err != nil {
		log.Printf("puddle-jumper: wallpaper: %v", err)
	}
}

// retint works the tint out again (the wallpaper, or light or dark,
// changed), fading to it.
func (pj *jumper) retint() {
	t := &pj.tint
	base := pj.untinted
	if base == nil {
		base = pj.theme
	}
	if t.wall == nil || base == nil {
		return
	}
	to := schemes.WallpaperTint(t.wall, !base.IsLight(), schemes.TintDominant)
	if t.on && to == t.to {
		return
	}
	if !t.on || pj.settings.Effects == "off" || (pj.settings.FollowReducedMotion && pj.deskReduced) {
		t.on, t.cur, t.from, t.to, t.start = true, to, to, to, time.Time{}
		pj.setTheme()
		return
	}
	t.from, t.to, t.start = t.cur, to, time.Now()
	if !t.ticking {
		t.ticking = true
		go func() { // steps the fade, a frame at a time, on the event loop
			tick := time.NewTicker(time.Second / 60)
			defer tick.Stop()
			for range tick.C {
				done := make(chan bool, 1)
				pj.post(func() { done <- pj.stepTint() })
				if <-done {
					return
				}
			}
		}()
	}
}

// stepTint moves the fade on; it reports whether it's over.
func (pj *jumper) stepTint() bool {
	t := &pj.tint
	f := float32(time.Since(t.start)) / float32(tintFade)
	if t.start.IsZero() || f >= 1 {
		t.cur, t.start, t.ticking = t.to, time.Time{}, false
		pj.setTheme()
		return true
	}
	f = f * f * (3 - 2*f) // eased
	t.cur = t.from.Mix(t.to, f)
	pj.setTheme()
	return false
}

// tintChoices are Settings › Colours' tints; "colour" stands for one of
// your own (Settings.WallpaperTint's "#rrggbb").
var tintChoices = []zp.Option{
	{Value: "auto", Label: "From the wallpaper", Detail: "on a Mac"},
	{Value: "off", Label: "None", Detail: "the theme's own"},
	{Value: "colour", Label: "A colour of your own"},
}

// tintChoice is a WallpaperTint's choice in tintChoices.
func tintChoice(v string) string {
	if strings.HasPrefix(v, "#") {
		return "colour"
	}
	return v
}

// chooseTint takes a choice from tintChoices: for a colour of your own,
// the tint as it is now to start from.
func (pj *jumper) chooseTint(v string) {
	if v == "colour" {
		if strings.HasPrefix(pj.settings.WallpaperTint, "#") {
			return
		}
		c := zp.Hex("#1e2430")
		if bg, ok := pj.tintBg(); ok {
			c = bg
		} else if pj.theme != nil {
			c = pj.theme.TermBg()
		}
		v = c.Hex()
	}
	pj.change(func(s *Settings) { s.WallpaperTint = v })
}

// tintColourSetting is the colour of your own, when that's the choice.
func (pj *jumper) tintColourSetting() zp.Setting {
	v := pj.settings.WallpaperTint
	set := zp.Setting{ID: "set.bgtintcolour", Page: "colours", Section: "System scheme", Label: "Tint colour",
		Description: "The System scheme's background: its text and colours are made to read on it."}
	c, _ := zp.ParseHex(v)
	set.Control = func() *zp.El {
		return zp.ColorWell(pj.theme, "set.bgtintcolour", c, pj.prefs.tintOpen)
	}
	return set
}

// tintEvent handles the tint colour's picker.
func (pj *jumper) tintEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.ColorChanged:
		if e.ID == "set.bgtintcolour" {
			pj.change(func(s *Settings) { s.WallpaperTint = e.Color.WithAlpha(1).Hex() })
			return true
		}
	case zp.Dismiss:
		if e.ID == "set.bgtintcolour" {
			pj.prefs.tintOpen = false
			return true
		}
	}
	return false
}
