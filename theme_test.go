package main

import (
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

func c(r, g, b uint8) zp.Color { return zp.RGBA(r, g, b, 1) }

// breezeLight is a stored Plasma appearance (Breeze Light's colours and
// Plasma's default fonts), never the desktop's own.
var breezeLight = desktop.Appearance{Desktop: "KDE",
	Palette: desktop.Palette{Window: c(239, 240, 241), Button: c(252, 252, 252), View: c(255, 255, 255),
		Titlebar: c(222, 224, 226), Text: c(35, 38, 41), TextDim: c(112, 125, 138), Negative: c(218, 68, 83),
		Selection: c(61, 174, 233), FrameContrast: 0.2},
	Font: desktop.Font{Family: "Noto Sans", Points: 10}, Mono: desktop.Font{Family: "Hack", Points: 10}}

// The window's theme: the desktop's colours and fonts by default; its
// own colours (still the desktop's fonts) with "own"; the interface font
// set wins; nothing read, zeropoint's dark.
func TestBaseTheme(t *testing.T) {
	s := defaultSettings()
	if s.Colours != "desktop" || s.UIFont != "" {
		t.Fatalf("defaults %q %q", s.Colours, s.UIFont)
	}
	th := baseTheme(s, breezeLight, true)
	if th.Window.Hex() != "#eff0f1" || th.Accent.Hex() != "#3daee9" || th.Font != "Noto Sans" || th.Mono != "Hack" || !th.IsLight() {
		t.Fatalf("desktop: window %s accent %s fonts %q %q", th.Window.Hex(), th.Accent.Hex(), th.Font, th.Mono)
	}
	s.Colours = "own"
	th = baseTheme(s, breezeLight, true)
	if th.Window != zp.DarkTheme.Window || th.Accent != zp.DarkTheme.Accent || th.Font != "Noto Sans" {
		t.Fatalf("own: window %s font %q", th.Window.Hex(), th.Font)
	}
	s.UIFont = "Inter"
	if th = baseTheme(s, breezeLight, true); th.Font != "Inter" {
		t.Fatalf("ui font %q", th.Font)
	}
	want := zp.DarkTheme
	want.Tabs = zp.TabsButtons // (the terminals' tabs, in every look)
	if th = baseTheme(defaultSettings(), desktop.Appearance{}, false); th != want {
		t.Fatal("unread desktop changed the theme")
	}
	s.Colours = "dazzling"
	s.fix()
	if s.Colours != "desktop" {
		t.Fatal(s.Colours)
	}
}

// Over the desktop's light theme, the sidebar and panes still take the
// terminal scheme's colours.
func TestSchemeChromeWins(t *testing.T) {
	home(t)
	was := zp.DarkTheme
	pj := testJumper(t)
	pj.desk, pj.deskOK = breezeLight, true
	pj.applyTheme()
	if !pj.theme.IsLight() {
		t.Fatal("base not the desktop's")
	}
	cs := zp.ColorScheme{Background: zp.Hex("#101418"), Foreground: zp.Hex("#d0d4d8")}
	ct := chromeOf(pj.theme, cs)
	if ct.IsLight() || ct.Text.Hex() != "#d0d4d8" || ct.Font != "Noto Sans" || ct.Accent.Hex() != "#3daee9" {
		t.Fatalf("chrome: light %v text %s font %q accent %s", ct.IsLight(), ct.Text.Hex(), ct.Font, ct.Accent.Hex())
	}
	if zp.DarkTheme != was {
		t.Fatal("DarkTheme written through")
	}
}

// Terminals: the desktop's monospace for "monospace" (the default), not
// over a font a profile or the settings name.
func TestTermFont(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.desk, pj.deskOK = breezeLight, true
	pj.applyTheme()
	if f := pj.termFont("monospace"); f != "Hack" {
		t.Fatalf("default %q", f)
	}
	if f := pj.termFont("JetBrains Mono"); f != "JetBrains Mono" {
		t.Fatalf("named %q", f)
	}
	pj.desk, pj.deskOK = desktop.Appearance{}, false
	pj.applyTheme()
	if f := pj.termFont("monospace"); f != "monospace" {
		t.Fatalf("no desktop %q", f)
	}
}

// The Style setting: PuddleJumper's own look by default, a named one, or
// the desktop's nearest; colours as Colours says either way.
func TestLookSetting(t *testing.T) {
	s := defaultSettings()
	if th := baseTheme(s, breezeLight, true); th.Look != zp.LookZeropoint || th.Window.Hex() != "#eff0f1" {
		t.Fatalf("default: %v", th.Look)
	}
	s.Look = "mac"
	if th := baseTheme(s, breezeLight, true); th.Look != zp.LookMac || th.ControlRadius != zp.DarkTheme.WithLook(zp.LookMac).ControlRadius || th.Window.Hex() != "#eff0f1" {
		t.Fatalf("mac: %v radius %v", th.Look, th.ControlRadius)
	}
	s.Look = "desktop"
	kde := breezeLight
	kde.Desktop = "KDE"
	if th := baseTheme(s, kde, true); th.Look != zp.LookBreeze {
		t.Fatalf("desktop on Plasma: %v", th.Look)
	}
	if th := baseTheme(s, desktop.Appearance{}, false); th.Look != zp.LookZeropoint {
		t.Fatalf("desktop unread: %v", th.Look)
	}
	s.Look = "amiga"
	s.fix()
	if s.Look != "zeropoint" {
		t.Fatalf("unknown look kept: %q", s.Look)
	}
}

// "From the style": the look's own colours, light or dark as the desktop
// is (or as set), with the desktop's fonts.
func TestStyleColours(t *testing.T) {
	s := defaultSettings()
	s.Look, s.Colours = "windows", "style"
	light := breezeLight
	light.Scheme = desktop.Light
	th := baseTheme(s, light, true)
	if want := zp.LookWindows.Theme(false); th.Window != want.Window || th.Accent != light.Theme(&zp.DarkTheme).Accent || th.Look != zp.LookWindows {
		t.Fatalf("light desktop: window %s accent %s", th.Window.Hex(), th.Accent.Hex())
	}
	if light.Font.Family != "" && th.Font != light.Font.Family {
		t.Fatalf("font %q, not the desktop's %q", th.Font, light.Font.Family)
	}
	light.Scheme = desktop.NoPreference // then as its colour scheme is
	if th := baseTheme(s, light, true); th.IsLight() != true {
		t.Fatal("no preference, light scheme: dark")
	}
	if th := baseTheme(s, desktop.Appearance{}, false); th.IsLight() {
		t.Fatal("unread: light")
	}
	s.Colours = "style-dark"
	if th := baseTheme(s, light, true); th.Window != zp.LookWindows.Theme(true).Window {
		t.Fatalf("style-dark: %s", th.Window.Hex())
	}
	s.Colours, s.Look = "style-light", "zeropoint"
	if th := baseTheme(s, light, true); th.Window != zp.LightTheme.Window {
		t.Fatalf("zeropoint's light: %s", th.Window.Hex())
	}
	s.Colours = "bogus"
	s.fix()
	if s.Colours != "desktop" {
		t.Fatalf("unknown colours kept: %q", s.Colours)
	}
}

// The style's colours take the desktop's accent: one set apart, else
// its scheme's; with neither, the style's own.
func TestStyleAccent(t *testing.T) {
	s := defaultSettings()
	s.Look, s.Colours = "mac", "style-dark"
	desk := breezeLight
	desk.Accent = zp.Hex("#e0a030")
	if th := baseTheme(s, desk, true); th.Accent.Hex() != "#e0a030" || th.Window != zp.LookMac.Theme(true).Window {
		t.Fatalf("accent set apart: %s", th.Accent.Hex())
	}
	if th := baseTheme(s, breezeLight, true); th.Accent != breezeLight.Theme(&zp.DarkTheme).Accent {
		t.Fatalf("scheme's accent: %s", th.Accent.Hex())
	}
	if th := baseTheme(s, desktop.Appearance{Font: breezeLight.Font}, true); th.Accent != zp.LookMac.Theme(true).Accent {
		t.Fatalf("no desktop accent: %s", th.Accent.Hex())
	}
	if th := baseTheme(s, desktop.Appearance{}, false); th.Accent != zp.LookMac.Theme(true).Accent {
		t.Fatalf("unread: %s", th.Accent.Hex())
	}
}

// The frame setting: PuddleJumper's by default; anything else unknown
// is PuddleJumper's.
func TestFrameSetting(t *testing.T) {
	s := defaultSettings()
	if s.Frame != "own" {
		t.Fatalf("default %q", s.Frame)
	}
	s.Frame = "kwin"
	s.fix()
	if s.Frame != "own" {
		t.Fatalf("unknown kept: %q", s.Frame)
	}
	s.Frame = "desktop"
	s.fix()
	if s.Frame != "desktop" {
		t.Fatal("desktop not kept")
	}
}

// The Mac's buttons are a choice on a Mac only; the setting keeps them
// anywhere (a settings file shared between machines).
func TestFrameChoices(t *testing.T) {
	has := func(goos string) bool {
		for _, o := range frameOptions(goos) {
			if o.Value == "native" {
				return true
			}
		}
		return false
	}
	if !has("darwin") || has("linux") {
		t.Fatal("native frame offered wrongly")
	}
	s := Settings{Frame: "native"}
	s.fix()
	if s.Frame != "native" {
		t.Fatalf("frame %q", s.Frame)
	}
}

func TestShownFont(t *testing.T) {
	for name, want := range map[string]bool{"Menlo": true, ".SF NS": false, ".AppleSystemUIFont": false, "": false} {
		if got := shownFont(name); got != want {
			t.Errorf("shownFont(%q) = %v", name, got)
		}
	}
}
