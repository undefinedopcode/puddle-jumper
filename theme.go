package main

import (
	"log"
	"runtime"
	"slices"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
	"github.com/undefinedopcode/zeropoint/schemes"
)

// The window's theme: the desktop's colours and fonts (zeropoint's
// desktop.Appearance: Plasma's colour scheme, GNOME's Adwaita), the
// style's own (macOS's, Windows', libadwaita's or Breeze's, light or
// dark, in the desktop's accent), or PuddleJumper's own dark, as Settings › Appearance › Colours
// says, with
// the interface font set there if any. It's the base the dialogs, menus,
// toolbar and status bar are drawn in; the sidebar, cards and panes take
// the terminal scheme's colours over it (chromeOf, paneChrome). It
// follows the desktop's changes as they happen.

var layoutChoices = []zp.Option{
	{Value: "toolbar", Label: "Toolbar across the top"}, {Value: "sidebar", Label: "Sidebar full height"},
}

// lookChoices are the looks: PuddleJumper's own (zeropoint's), the
// desktop's nearest, and the rest of zeropoint's.
var lookChoices = func() []zp.Option {
	opts := []zp.Option{{Value: "zeropoint", Label: "PuddleJumper's own"}, {Value: "desktop", Label: "Like the desktop"}}
	for _, l := range zp.Looks[1:] {
		opts = append(opts, zp.Option{Value: l.String(), Label: l.Label()})
	}
	return opts
}()

// lookOf is the look the settings name: "desktop", the desktop's
// nearest (zeropoint's if it wasn't read; on a Mac, its version's).
func lookOf(s *Settings, desk desktop.Appearance, ok bool) zp.Look {
	if s.Look == "desktop" {
		if runtime.GOOS == "darwin" {
			return zp.PlatformLook()
		}
		if !ok {
			return zp.LookZeropoint
		}
		return desk.Look()
	}
	l, _ := zp.ParseLook(s.Look)
	return l
}

var frameChoices = frameOptions(runtime.GOOS)

// frameOptions is the choices of title bar on goos: on a Mac also
// PuddleJumper's with the Mac's own window buttons in it.
func frameOptions(goos string) []zp.Option {
	o := []zp.Option{{Value: "own", Label: "PuddleJumper's"}}
	if goos == "darwin" {
		o = append(o, zp.Option{Value: "native", Label: "PuddleJumper's, with the Mac's buttons"})
	}
	return append(o, zp.Option{Value: "desktop", Label: "The desktop's"})
}

// applyFrame asks for the compositor's title bar and border, or none,
// and the system's window buttons or PuddleJumper's, as the settings
// say, when that's changed.
func (pj *jumper) applyFrame() {
	if want := pj.settings.Frame == "desktop"; want != pj.serverFrame {
		pj.serverFrame = want
		pj.win.SetServerDecorations(want)
	}
	if want := pj.settings.Frame == "native"; want != pj.nativeFrame {
		pj.nativeFrame = want
		pj.win.SetNativeButtons(want)
	}
}

var colourChoices = []zp.Option{
	{Value: "desktop", Label: "From the desktop"},
	{Value: "style", Label: "From the style", Detail: "Light or dark as the desktop is"},
	{Value: "style-dark", Label: "From the style, dark"},
	{Value: "style-light", Label: "From the style, light"},
	{Value: "own", Label: "PuddleJumper's own"},
}

// deskDark reports whether the desktop is dark: as it says, else as its
// colour scheme is, else (unread) yes.
func deskDark(desk desktop.Appearance, ok bool) bool {
	switch {
	case !ok:
		return true
	case desk.Scheme != desktop.NoPreference:
		return desk.Scheme == desktop.Dark
	case desk.Palette.Complete():
		t := desk.Theme(&zp.DarkTheme)
		return !t.IsLight()
	}
	return true
}

// pageDark is what web pages are told of the app's light or dark
// (prefers-color-scheme): dark as the window's theme is, following it.
func pageDark(t *zp.Theme) bool { return t != nil && !t.IsLight() }

// baseTheme is the window's theme from the settings and the desktop's
// appearance (ok: it was read).
func baseTheme(s *Settings, desk desktop.Appearance, ok bool) zp.Theme {
	look := lookOf(s, desk, ok)
	base := zp.DarkTheme
	own := s.Colours == "own"
	style := false
	switch s.Colours {
	case "style":
		base, own, style = look.Theme(deskDark(desk, ok)), true, true
	case "style-dark", "style-light":
		base, own, style = look.Theme(s.Colours == "style-dark"), true, true
	}
	if style && ok {
		// The style's colours in the desktop's accent (its own, else its
		// scheme's; the style's if it has neither).
		base.Accent = desk.Theme(&base).Accent
	}
	t := base
	if ok {
		if own {
			// Those colours, the desktop's fonts.
			desk = desktop.Appearance{Font: desk.Font, Mono: desk.Mono}
		}
		t = desk.Theme(&base)
	}
	if s.UIFont != "" {
		t.Font = s.UIFont
	}
	t = t.WithLook(look)
	t.Tabs = tabStyleOn(runtime.GOOS)
	return t
}

// tabStyleOn is how the strip's tabs are drawn on an OS, in every look:
// on a Mac as Safari's (capsules on a track), elsewhere as buttons.
func tabStyleOn(goos string) zp.TabStyle {
	if goos == "darwin" {
		return zp.TabsCapsules
	}
	return zp.TabsButtons
}

// applyTheme makes the window's theme what the settings and desktop say,
// live.
func (pj *jumper) applyTheme() {
	t := baseTheme(pj.settings, pj.desk, pj.deskOK)
	pj.untinted = &t
	pj.retint() // light or dark may have changed
	pj.setTheme()
}

// setTheme gives the window its theme: the settings' and desktop's, in
// the System scheme's tint while that's the app's scheme (tint.go), so
// settings, the palette, menus and dialogs are in it with the panes.
func (pj *jumper) setTheme() {
	if pj.untinted == nil {
		return
	}
	t := *pj.untinted
	if bg, ok := pj.tintBg(); ok && systemScheme(pj.settings.Scheme) {
		t = schemes.TintTheme(t, bg)
	}
	if pj.theme != nil && *pj.theme == t {
		return
	}
	pj.theme = &t // a new one: never written through (it may be shared)
	if pj.win != nil {
		pj.win.SetTheme(pj.theme)
	}
}

// watchDesktop follows the desktop's appearance as it changes: its
// colours and fonts, and its "no animations".
func (pj *jumper) watchDesktop() {
	_, err := desktop.WatchAppearance(func(a desktop.Appearance) {
		pj.post(func() {
			pj.desk, pj.deskOK = a, true
			pj.win.SetButtonLayout(a.Buttons())
			if a.ReducedMotion != pj.deskReduced {
				pj.deskReduced = a.ReducedMotion
				pj.applyEffects()
			}
			pj.applyTheme()
		})
	})
	if err != nil {
		log.Printf("puddle-jumper: appearance: %v", err)
	}
}

// termFont is a terminal's font family: the one its profile or the
// settings name, or for "monospace" (the default) the desktop's
// monospace font, if it has one.
func (pj *jumper) termFont(name string) string {
	if (name == "" || name == "monospace") && pj.theme != nil && pj.theme.Mono != "" && pj.theme.Mono != "monospace" {
		return pj.theme.Mono
	}
	return name
}

// uiFontOptions: the desktop's (the default), then the installed
// families.
func (pj *jumper) uiFontOptions(current string) []zp.Option {
	desk := "zeropoint's"
	if pj.deskOK && pj.desk.Font.Family != "" {
		desk = pj.desk.Font.Family
	}
	opts := []zp.Option{{Value: "", Label: "From the desktop", Detail: desk}}
	fonts := pj.prefs.uiFonts
	if current != "" && !slices.Contains(fonts, current) {
		fonts = append([]string{current}, fonts...)
	}
	for _, f := range fonts {
		opts = append(opts, zp.Option{Value: f, Label: f})
	}
	return opts
}

// shownFont says whether a family is one to offer: not macOS's own
// hidden ones (".SF NS", ".AppleSystemUIFont"…), which are named with a
// dot to keep them out of font menus and don't draw as themselves when
// asked for by name.
func shownFont(name string) bool { return name != "" && !strings.HasPrefix(name, ".") }

// installedFonts are the installed font families, monospace and all,
// as zeropoint finds them (by the names it knows them by, on any
// platform: fontconfig's aren't always those, and Macs haven't it).
func installedFonts() (mono, all []string) {
	fs, err := zp.FontFamilies()
	if err != nil {
		return nil, nil
	}
	for _, f := range fs {
		if !shownFont(f.Name) {
			continue
		}
		all = append(all, f.Name)
		if f.Mono {
			mono = append(mono, f.Name)
		}
	}
	return mono, all
}
