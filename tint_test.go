package main

import (
	"image"
	"image/color"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/schemes"
)

func blueWallpaper() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < 64; i++ {
		img.SetRGBA(i%8, i/8, color.RGBA{20, 70, 160, 255})
	}
	return img
}

func TestTintSettingFixed(t *testing.T) {
	for in, want := range map[string]string{"": "auto", "auto": "auto", "off": "off", "#123456": "#123456", "blue": "auto", "#12": "auto"} {
		s := defaultSettings()
		s.WallpaperTint = in
		s.fix()
		if s.WallpaperTint != want {
			t.Errorf("%q: %q, want %q", in, s.WallpaperTint, want)
		}
	}
}

// The System scheme's background is the wallpaper's tint, or the colour
// of your own; other schemes, and "off", are as they were.
func TestSystemSchemeTinted(t *testing.T) {
	pj := testJumper(t)
	th := zp.DarkTheme
	pj.theme = &th
	plain := pj.scheme("System").Background
	if _, ok := pj.tintBg(); ok {
		t.Fatal("a tint before the wallpaper's read")
	}
	pj.settings.Effects = "off" // (no fade)
	pj.tint.wall = blueWallpaper()
	pj.retint()
	want := schemes.WallpaperTint(pj.tint.wall, true, schemes.TintDominant).Background
	if got := pj.scheme("System").Background; got != want || got == plain {
		t.Errorf("System's background %v, want the tint %v (untinted %v)", got.Hex(), want.Hex(), plain.Hex())
	}
	if cs := pj.scheme("System"); cs.Foreground.Contrast(cs.Background) < 4.5 {
		t.Error("text doesn't read on the tint")
	}
	if pj.scheme("Dracula").Background == want {
		t.Error("another scheme tinted")
	}
	pj.settings.WallpaperTint = "off"
	if got := pj.scheme("System").Background; got != plain {
		t.Errorf("off: %v", got.Hex())
	}
	pj.settings.WallpaperTint = "#203040"
	if got := pj.scheme("System").Background; got != zp.Hex("#203040") {
		t.Errorf("your own: %v", got.Hex())
	}
}

// A new tint fades in, from the one drawn.
func TestTintFades(t *testing.T) {
	pj := testJumper(t)
	th := zp.DarkTheme
	pj.theme = &th
	pj.settings.Effects = "full"
	pj.tint.wall = blueWallpaper()
	pj.retint() // the first: at once
	first := pj.tint.cur
	orange := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range 16 {
		orange.SetRGBA(i%4, i/4, color.RGBA{190, 100, 20, 255})
	}
	pj.tint.wall = orange
	pj.posts = make(chan func(), 64)
	pj.retint()
	if pj.tint.cur != first {
		t.Fatal("jumped to the new tint")
	}
	pj.tint.start = time.Now().Add(-tintFade / 2)
	pj.stepTint()
	if pj.tint.cur == first || pj.tint.cur == pj.tint.to {
		t.Error("not between at half way")
	}
	pj.tint.start = time.Now().Add(-tintFade)
	if !pj.stepTint() || pj.tint.cur != pj.tint.to {
		t.Error("not at the new tint when done")
	}
}

// While the System scheme's the app's and tinted, the window's theme is
// in the tint (settings, the palette, menus); otherwise it's as it was.
func TestThemeTinted(t *testing.T) {
	pj := testJumper(t)
	pj.settings.Scheme = "System"
	pj.settings.Effects = "off" // (no fade)
	pj.applyTheme()
	plain := *pj.untinted
	if *pj.theme != plain {
		t.Fatal("tinted before the wallpaper's read")
	}
	pj.tint.wall = blueWallpaper()
	pj.retint()
	bg, _ := pj.tintBg()
	if want := schemes.TintTheme(plain, bg); *pj.theme != want || pj.theme.Window == plain.Window {
		t.Errorf("window %v, want %v (untinted %v)", pj.theme.Window.Hex(), want.Window.Hex(), plain.Window.Hex())
	}
	pj.settings.Scheme = "Dracula"
	pj.setTheme()
	if *pj.theme != plain {
		t.Error("tinted with another scheme")
	}
	pj.settings.Scheme, pj.settings.WallpaperTint = "System", "off"
	pj.setTheme()
	if *pj.theme != plain {
		t.Error("tinted with the tint off")
	}
}

// A tint of your own is there from the start, before the desktop's
// appearance is read again.
func TestThemeTintedAtStart(t *testing.T) {
	pj := testJumper(t)
	th := zp.DarkTheme
	pj.theme, pj.untinted = &th, &th
	pj.settings.Scheme, pj.settings.WallpaperTint = "System", "#203040"
	pj.setTheme()
	if *pj.theme != schemes.TintTheme(th, zp.Hex("#203040")) {
		t.Errorf("window %v", pj.theme.Window.Hex())
	}
}

// A focused pane's frame in the tint is solid: the accent in the tint's
// frame colour, not the accent with the tint showing through.
func TestTintedFocusFrame(t *testing.T) {
	pj := testJumper(t)
	th := zp.DarkTheme
	pj.theme, pj.untinted = &th, &th
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	p := pj.current().focus
	pj.settings.Scheme, pj.settings.WallpaperTint = "System", "off"
	if pj.tintedPane(p) {
		t.Error("tinted with the tint off")
	}
	pj.settings.WallpaperTint = "#203040"
	if !pj.tintedPane(p) {
		t.Error("not tinted")
	}
	// The frame, and the glow as focus comes, in the tint: not the accent.
	pj.settings.QuietFocus = false
	if c, tinted := pj.focusColour(&th, p); !tinted || c == th.Accent.WithAlpha(0.7) {
		t.Errorf("tinted focus %v (tinted %v)", c, tinted)
	}
	p.schemeOver = "Dracula"
	if pj.tintedPane(p) {
		t.Error("another scheme's pane tinted")
	}
	if c, tinted := pj.focusColour(&th, p); tinted || c != th.Accent.WithAlpha(0.7) {
		t.Errorf("untinted focus %v, want the accent", c)
	}
}
