package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

// The settings dialog. Changes apply as they're made, to the settings as
// stored (file) and so to what the window uses (settings: file plus the
// command line's overrides); the file is written when the dialog closes.

type prefsState struct {
	open bool
	// st: the page shown ("appearance", "colours", "terminal", "window",
	// "profiles", "rex", "servers"), the search, narrow or not.
	st         zp.SettingsState
	profile    string // the profile being edited
	server     string // the saved server being edited
	rexScripts string // the scripts file as Settings opened
	fonts      []string
	uiFonts    []string                  // all installed families, for the interface font
	dirty      bool                      // file has changes not written yet
	filter     string                    // the scheme gallery's
	gallery    map[string]zp.ColorScheme // its schemes, loaded once a dialog
	tintOpen   bool                      // the tint's colour picker is open
	// The arguments field as typed (it isn't re-quoted under the caret).
	args, argsFor string
}

const cmdSettings = "settings"

func (s *Settings) clone() *Settings {
	b, _ := json.Marshal(s)
	c := &Settings{}
	json.Unmarshal(b, c)
	return c
}

// change edits the stored settings and applies them.
func (pj *jumper) change(f func(s *Settings)) {
	f(pj.file)
	pj.file.fix()
	pj.settings = pj.file.clone()
	if pj.override != nil {
		pj.override(pj.settings)
	}
	pj.prefs.dirty = true
	if pj.win != nil {
		pj.win.SetStyleSheet(styleSheet(pj.settings))
		pj.applyEffects()
		pj.applyTheme()
		pj.applyFrame()
	}
}

func (pj *jumper) saveSettings() {
	if !pj.prefs.dirty {
		return
	}
	if err := pj.file.save(); err != nil {
		log.Printf("puddle-jumper: saving settings: %v", err)
		return
	}
	pj.prefs.dirty = false
}

func (pj *jumper) openPrefs() {
	p := &pj.prefs
	p.open = true
	p.st.ID = "set"
	if pj.win != nil {
		// Ctrl+F searches the settings, while they're open.
		pj.win.SetShortcuts(append([]zp.Shortcut{zp.SettingsFind("set")}, shortcuts...))
	}
	p.rexScripts = pj.settings.RexScripts
	if p.st.Page == "" {
		p.st.Page = "appearance"
	}
	if p.st.Page == "rex" {
		pj.checkLocal()
	}
	if pj.file.profileIndex(p.profile) < 0 {
		p.profile = pj.file.DefaultProfile
	}
	if p.fonts == nil {
		p.fonts = []string{} // asked for once
		go func() {
			fonts, all := installedFonts()
			pj.post(func() { pj.prefs.fonts, pj.prefs.uiFonts = fonts, all })
		}()
	}
}

func (pj *jumper) closePrefs() {
	pj.prefs.open = false
	if pj.recording("set.keys") != "" {
		pj.stopRecording()
	}
	if pj.win != nil {
		pj.win.SetShortcuts(shortcuts)
	}
	if pj.settings.RexScripts != pj.prefs.rexScripts {
		// Sent again as the setting changes, as PuddleJumper does.
		for _, s := range pj.rex {
			s.sendScripts(nil)
		}
	}
	pj.prefs.gallery = nil // schemes may be added before it opens again
	pj.saveSettings()
	if t := pj.current(); t != nil {
		pj.focus(t, t.focus)
	}
}

func (s *Settings) profileIndex(id string) int {
	return slices.IndexFunc(s.Profiles, func(p Profile) bool { return p.ID == id })
}

// ------------------------------------------------------------------ view --

func (pj *jumper) prefsView() *zp.El {
	t := pj.theme
	p := &pj.prefs
	w, h := float32(880), float32(600)
	p.st.Narrow = pj.winW > 0 && pj.winW < 760
	if p.st.Narrow {
		w = max(320, pj.winW-40)
	}
	if pj.winH > 0 {
		h = min(h, max(320, pj.winH-60))
	}
	body := zp.Col(
		zp.Row(zp.Text("Settings").Bold().Size(t.FontSize+3), zp.Spacer(),
			zp.IconButton(t, "set.close", zp.IconClose).Tooltip("Close (Escape)")).Align(zp.Center),
		zp.SettingsView(t, &p.st, pj.prefsPages(), pj.prefsSettings()),
	).Gap(14).W(zp.Px(w)).H(zp.Px(h))
	return modal(t, "set", p.open, body)
}

// prefsPages are the settings' pages: their settings are prefsSettings';
// some have content of their own (the scheme gallery, the profiles, Rex's,
// the servers), found by search through their keywords.
func (pj *jumper) prefsPages() []zp.SettingsPage {
	pages := []zp.SettingsPage{
		{Key: "appearance", Label: "Appearance", Icon: iconLocal},
		{Key: "colours", Label: "Colours", Icon: iconPalette, Keywords: []string{"scheme", "theme", "gallery", "import", "ghostty", "konsole"}},
		{Key: "terminal", Label: "Terminal", Icon: iconSettings},
		{Key: "window", Label: "Tabs & Window", Icon: iconWindow},
		{Key: "profiles", Label: "Profiles", Icon: iconProfiles, Keywords: []string{"profile", "program", "shell", "arguments", "ssh", "folder", "start in"}},
		{Key: "rex", Label: "Rex & atlantis", Icon: iconRex, Keywords: []string{"rex", "atlantis", "local", "this computer", "log", "scripts", "lua"}},
		{Key: "servers", Label: "Servers", Icon: iconServer, Keywords: []string{"server", "saved", "remote", "ssh", "tmux", "address"}},
		{Key: "keys", Label: "Keyboard", Icon: iconKeyboard, Keywords: []string{"shortcut", "keys", "keyboard", "bindings", "keymap", "rebind"}},
	}
	// Only the page shown builds its own content.
	switch pj.prefs.st.Page {
	case "colours":
		pages[1].Top = pj.schemeGallery()
	case "profiles":
		pages[4].Top = pj.profilesPage()
	case "rex":
		pages[5].Top = pj.rexPage()
	case "servers":
		pages[6].Top = pj.serversPage()
	case "keys":
		pages[7].Top = pj.keysPage()
	}
	return pages
}

// prefsSettings are the settings, as the scaffold shows them: each with
// its value and default.
func (pj *jumper) prefsSettings() []zp.Setting {
	t := pj.theme
	s, d := pj.file, defaultSettings()
	f := func(v float32) float64 { return float64(v) }
	quiet := func(s *Settings) string { return fmt.Sprint(s.WatchQuiet, s.QuietAfter) }
	glassOK := pj.win != nil && pj.win.GlassSupported()
	glassSays := "The desktop shows through the sidebar, blurred."
	if !glassOK {
		glassSays = "The desktop shows through the sidebar, blurred, where the desktop can: this one doesn't blur behind windows now."
	}
	list := []zp.Setting{
		// Appearance
		{ID: "set.winlayout", Page: "appearance", Section: "Window", Label: "Layout",
			Description: "Where the toolbar and the sidebar go. With the sidebar hidden, the tabs run along the top either way.",
			Value:       s.WindowLayout, Default: d.WindowLayout, Options: layoutChoices},
		{ID: "set.colours", Page: "appearance", Section: "Window", Label: "Colours",
			Description: "For dialogs, menus and the bars: the desktop's colour scheme, or the style's own (macOS's, Windows', GNOME's or Breeze's) in the desktop's accent. The sidebar and panes take the terminal scheme's.",
			Value:       s.Colours, Default: d.Colours, Options: colourChoices},
		{ID: "set.frame", Page: "appearance", Section: "Window", Label: "Title bar and border", Keywords: []string{"frame", "decorations", "server-side", "csd", "ssd", "titlebar", "kwin"},
			Description: "PuddleJumper's (on a Mac, also with the Mac's own window buttons in it), or the desktop's own (Plasma's, the Mac's). GNOME has none to lend, so it's PuddleJumper's there.",
			Value:       s.Frame, Default: d.Frame, Options: frameChoices},
		{ID: "set.look", Page: "appearance", Section: "Window", Label: "Style", Keywords: []string{"look", "shape", "macos", "windows", "gnome", "breeze", "buttons"},
			Description: "The shapes of the buttons, fields and switches, and the window's buttons. The colours stay as set above, unless they're the style's.",
			Value:       s.Look, Default: d.Look, Options: lookChoices},
		{ID: "set.uifont", Page: "appearance", Section: "Window", Label: "Interface font", Keywords: []string{"font", "ui"},
			Value: s.UIFont, Default: d.UIFont, Options: pj.uiFontOptions(s.UIFont)},
		{ID: "set.font", Page: "appearance", Section: "Font", Label: "Family", Keywords: []string{"monospace", "typeface"},
			Value: s.Font, Default: d.Font, Options: pj.fontOptions(s.Font, "")},
		{ID: "set.size", Page: "appearance", Section: "Font", Label: "Size", Keywords: []string{"zoom", "points"},
			Value: f(s.FontSize), Default: f(d.FontSize), Min: 6, Max: 48, Step: 0.5, Suffix: "pt"},
		{ID: "set.spacing", Page: "appearance", Section: "Font", Label: "Line spacing", Description: "The height of a line, in lines.",
			Value: f(s.LineSpacing), Default: f(d.LineSpacing), Slider: true, Min: 0.8, Max: 2, Step: 0.05, Format: "%.2f×"},
		{ID: "set.bold", Page: "appearance", Section: "Rendering", Label: "Bold text in bright colors", Description: "As older terminals drew it.",
			Value: s.BoldBright, Default: d.BoldBright},
		{ID: "set.italic", Page: "appearance", Section: "Rendering", Label: "Allow italic text", Value: s.Italic, Default: d.Italic},
		{ID: "set.padding", Page: "appearance", Section: "Panes", Label: "Padding", Description: "Around a terminal's text.",
			Value: f(s.Padding), Default: f(d.Padding), Min: 0, Max: 32, Step: 1, Suffix: "px"},
		{ID: "set.gap", Page: "appearance", Section: "Panes", Label: "Gap", Description: "Between split panes, and round them.",
			Value: f(s.PaneGap), Default: f(d.PaneGap), Min: 2, Max: 32, Step: 1, Suffix: "px"},
		{ID: "set.marginfollows", Page: "appearance", Section: "Panes", Label: "Margin follows a full-screen program's background",
			Description: "An editor's colour fills the margin round it, and its pane's frame.", Value: s.MarginFollows, Default: d.MarginFollows},
		{ID: "set.quietfocus", Page: "appearance", Section: "Panes", Label: "Focused pane: a brighter frame, not the accent",
			Value: s.QuietFocus, Default: d.QuietFocus},
		{ID: "set.effects", Page: "appearance", Section: "Effects", Label: "Effects", Keywords: []string{"animation", "glow", "motion"},
			Description: "A glow round a pane as focus moves to it, a bell's in a pane in the background, and a pulse round a program waiting on you.",
			Value:       s.Effects, Default: d.Effects, Options: effectLevels, Segmented: true},
		{ID: "set.diminactive", Page: "appearance", Section: "Effects", Label: "Dim inactive panes",
			Description: "The panes without the keyboard, a little darker.", Value: s.DimInactive, Default: d.DimInactive},
		{ID: "set.desatinactive", Page: "appearance", Section: "Effects", Label: "Desaturate inactive panes",
			Description: "And greyer. Each costs a little drawing every frame it changes.", Value: s.DesatInactive, Default: d.DesatInactive},
		{ID: "set.crossfadetabs", Page: "appearance", Section: "Effects", Label: "Crossfade tabs",
			Description: "Switching tabs fades from one to the other.", Value: s.CrossfadeTabs, Default: d.CrossfadeTabs},
		{ID: "set.sidebarglass", Page: "appearance", Section: "Effects", Label: "Glass sidebar", Keywords: []string{"blur", "frosted", "transparency"},
			Description: glassSays, Value: s.SidebarGlass, Default: d.SidebarGlass, Disabled: !glassOK},
		{ID: "set.followreduced", Page: "appearance", Section: "Effects", Label: "Follow the desktop's \"no animations\"",
			Description: "Motion is turned off, and effects are subtle at most.", Keywords: []string{"reduced motion"},
			Value: s.FollowReducedMotion, Default: d.FollowReducedMotion},

		// Colours (after the gallery)
		{ID: "set.contrast", Page: "colours", Section: "Readability", Label: "Minimum contrast",
			Description: "Lightens or darkens text too close to its background. 1 is off.",
			Value:       s.MinContrast, Default: d.MinContrast, Slider: true, Min: 1, Max: 7, Step: 0.5, Format: "%.1f:1"},
		{ID: "set.opacity", Page: "colours", Section: "Readability", Label: "Background opacity", Keywords: []string{"transparency"},
			Value: f(s.Opacity) * 100, Default: f(d.Opacity) * 100, Slider: true, Min: 30, Max: 100, Step: 5, Format: "%.0f%%"},
		{ID: "set.frame", Page: "colours", Section: "Window", Label: "Window frame in the scheme's colours",
			Description: "The title bar and border too, not only the sidebar and panes.", Value: s.FrameColours, Default: d.FrameColours},
		{ID: "set.bgtint", Page: "colours", Section: "System scheme", Label: "Background tint", Keywords: []string{"wallpaper", "tint", "desktop picture", "background colour"},
			Description: "The System scheme's background: on a Mac, a wash of the wallpaper's colour, as the Mac tints windows by it; or none; or a colour of your own.",
			Value:       tintChoice(s.WallpaperTint), Default: tintChoice(d.WallpaperTint), Options: tintChoices},

		// Terminal
		{ID: "set.shape", Page: "terminal", Section: "Cursor", Label: "Shape", Description: "Programs may ask for another.",
			Value: s.CursorShape, Default: d.CursorShape, Segmented: true, Options: []zp.Option{
				{Value: "block", Label: "Block"}, {Value: "underline", Label: "Underline"}, {Value: "bar", Label: "I-beam"}}},
		{ID: "set.blink", Page: "terminal", Section: "Cursor", Label: "Blinking", Value: s.CursorBlink, Default: d.CursorBlink,
			Options: []zp.Option{{Value: "program", Label: "As the program asks"}, {Value: "on", Label: "Always"}, {Value: "off", Label: "Never"}}},
		{ID: "set.scrollback", Page: "terminal", Section: "Scrollback", Label: "Lines kept", Description: "For each terminal (for new terminals).",
			Value: float64(s.Scrollback), Default: float64(d.Scrollback), Min: 1000, Max: 1000000, Step: 1000, Suffix: "lines", Width: 170},
		{ID: "set.scrollbar", Page: "terminal", Section: "Scrollback", Label: "Scrollbar", Value: s.ScrollbarAt, Default: d.ScrollbarAt, Segmented: true,
			Options: []zp.Option{{Value: "none", Label: "Hidden"}, {Value: "left", Label: "Left"}, {Value: "right", Label: "Right"}}},
		{ID: "set.confirm", Page: "terminal", Section: "Pasting", Label: "Confirm pastes of several lines",
			Description: "A shell may run each line as a command.", Value: s.ConfirmPaste, Default: d.ConfirmPaste},
		{ID: "set.trim", Page: "terminal", Section: "Pasting", Label: "Drop the last newline",
			Description: "So a pasted command waits for Enter.", Value: s.TrimPaste, Default: d.TrimPaste},

		// Tabs & Window
		{ID: "set.tablayout", Page: "window", Section: "Tabs", Label: "Layout", Keywords: []string{"sidebar", "strip", "thumbnails"},
			Value: s.TabLayout, Default: d.TabLayout, Segmented: true,
			Options: []zp.Option{{Value: "standard", Label: "Along the top"}, {Value: "thumbnails", Label: "Sidebar"}}},
		{ID: "set.compact", Page: "window", Section: "Tabs", Label: "Compact cards", Description: "A small thumbnail, the details beside it.",
			Value: s.Compact, Default: d.Compact},
		{ID: "set.groupby", Page: "window", Section: "Tabs", Label: "Group cards by", Description: "Headers show when there's more than one group.",
			Value: s.GroupBy, Default: d.GroupBy, Options: groupBys, Width: 170},
		{ID: "set.sidebarw", Page: "window", Section: "Tabs", Label: "Sidebar width",
			Value: f(s.SidebarWidth), Default: f(d.SidebarWidth), Min: 140, Max: 600, Step: 10, Suffix: "px"},
		{ID: "set.watchquiet", Page: "window", Section: "Watch a Terminal", Label: "Silence", Keywords: []string{"quiet", "finished"},
			Description: "Mark a tab when its output stops: a handy \"build finished\" cue. Output in a tab you aren't looking at marks it anyway.",
			Control: func() *zp.El {
				return zp.Row(disable(zp.NumberInput(t, "set.quietafter", float64(s.QuietAfter), 1, 3600, 1).Suffix("s"), !s.WatchQuiet),
					zp.Switch(t, "set.watchquiet", "", s.WatchQuiet)).Gap(10).Align(zp.Center)
			},
			Value: quiet(s), Default: quiet(d),
			Reset: []zp.Event{zp.ValueChanged{ID: "set.quietafter", Value: float64(d.QuietAfter), Final: true}, zp.Toggled{ID: "set.watchquiet", On: d.WatchQuiet}}},
		{ID: "set.notify", Page: "window", Section: "Watch a Terminal", Label: "Notify when a program needs you, finishes or fails",
			Description: "Only for tabs you aren't looking at. For programs that say what they're doing (OSC 7501), such as Claude Code.",
			Value:       s.NotifyStatus, Default: d.NotifyStatus},
		{ID: "set.tint", Page: "window", Section: "Watch a Terminal", Label: "Tint tabs whose program needs you", Value: s.TintBlocked, Default: d.TintBlocked},
		{ID: "set.float", Page: "window", Section: "Watch a Terminal", Label: "Move them to the front until answered", Value: s.FloatBlocked, Default: d.FloatBlocked},
		{ID: "set.toasts", Page: "window", Section: "Notifications", Label: "In the window", Keywords: []string{"toasts", "notifications"},
			Description: "While it has the keyboard: a tab that needs you, finishes or fails, scripts' notices, and copies. Off: the desktop's notifications instead (copies still show here).",
			Value:       s.Toasts, Default: d.Toasts, Options: toastCorners, Width: 170},
		{ID: "set.toastsecs", Page: "window", Section: "Notifications", Label: "Finished ones stay for",
			Description: "Waiting for you and failed stay until you act. " + keysOf(cmdFocusToasts) + " goes to the newest.",
			Value:       float64(s.ToastSeconds), Default: float64(d.ToastSeconds), Min: 1, Max: 600, Step: 1, Suffix: "s"},
		{ID: "set.reopen", Page: "window", Section: "Startup", Label: "Reopen workspaces and tabs", Keywords: []string{"session", "restore"},
			Description: "Each pane starts a fresh shell where it was.", Value: s.Reopen, Default: d.Reopen},
		{ID: "set.resume", Page: "window", Section: "Startup", Label: "Start programs again that said how", Keywords: []string{"resume", "claude"},
			Description: "Claude Code, Codex and OpenCode come back where they were, as can others the rules in resume-rules.json trust. Never as root.",
			Value:       s.ResumePrograms, Default: d.ResumePrograms, Disabled: !s.Reopen},
		{ID: "set.confirmclose", Page: "window", Section: "Quitting", Label: "Ask while programs run",
			Description: "Before quitting, or closing a workspace, with programs running in its terminals.", Value: s.ConfirmClose, Default: d.ConfirmClose},
		{ID: "set.plainua", Page: "window", Section: "Web Pages", Label: "Tell sites only that this is zeropoint",
			Description: "Leave out the parts of the user agent borrowed from Chrome. Some sites then send a simpler page, or turn the browser away (Google's sign-in may). From the next page loaded.",
			Keywords:    []string{"user agent", "ua", "chrome", "compatibility", "browser"}, Value: s.PlainUserAgent, Default: d.PlainUserAgent},
	}
	if strings.HasPrefix(s.WallpaperTint, "#") { // a colour of your own: its well, after the choice
		at := slices.IndexFunc(list, func(x zp.Setting) bool { return x.ID == "set.bgtint" })
		list = slices.Insert(list, at+1, pj.tintColourSetting())
	}
	return list
}

// field is a labelled row of a settings page.
func (pj *jumper) field(label, help string, control *zp.El) *zp.El {
	t := pj.theme
	text := zp.Col(zp.Text(label))
	if help != "" {
		text.Kids(zp.Text(help).Size(t.FontSize - 1).Fg(t.TextDim))
	}
	return zp.Row(text.Grow(1).Shrink(1).MinW(zp.Px(0)).Gap(2), control.Shrink(0)).Align(zp.Center).Gap(16).Padding(6, 0)
}

func (pj *jumper) section(title string, rows ...*zp.El) *zp.El {
	t := pj.theme
	return zp.Col(append([]*zp.El{zp.Text(title).Bold().Fg(t.TextDim).Size(t.FontSize-1).Margin(10, 0, 2, 0)}, rows...)...)
}

func (pj *jumper) schemeOptions(inherit string) []zp.Option {
	var opts []zp.Option
	if inherit != "" {
		opts = append(opts, zp.Option{Value: "", Label: "Inherit", Detail: inherit})
	}
	opts = append(opts, zp.Option{Value: "System", Label: "System", Detail: "the desktop's accent"})
	for _, n := range schemeNames() {
		opts = append(opts, zp.Option{Value: n, Label: n})
	}
	return opts
}

func (pj *jumper) fontOptions(current, inherit string) []zp.Option {
	var opts []zp.Option
	if inherit != "" {
		opts = append(opts, zp.Option{Value: "", Label: "Inherit", Detail: inherit})
	}
	fonts := pj.prefs.fonts
	if current != "" && !slices.Contains(fonts, current) {
		fonts = append([]string{current}, fonts...)
	}
	if !slices.Contains(fonts, "monospace") {
		fonts = append([]string{"monospace"}, fonts...)
	}
	for _, f := range fonts {
		o := zp.Option{Value: f, Label: f}
		if f == "monospace" {
			if m := pj.termFont(f); m != f {
				o.Detail = "The desktop's: " + m
			}
		}
		opts = append(opts, o)
	}
	return opts
}

// schemeGallery is the Colours page's own content: the scheme gallery,
// each scheme a card in its own colours (filtered as you type).
func (pj *jumper) schemeGallery() *zp.El {
	t := pj.theme
	s := pj.file
	p := &pj.prefs
	words := strings.Fields(strings.ToLower(p.filter))
	var cards []*zp.El
	for _, name := range append([]string{"System"}, schemeNames()...) {
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(strings.ToLower(name), w)
		}
		if !ok {
			continue
		}
		cs := pj.galleryScheme(name).WithMinContrast(s.MinContrast) // as the terminals will show it
		cards = append(cards, zp.SchemeCard(t, "set.scheme."+name, cs, name == s.Scheme).MinW(zp.Px(0)).Tooltip(name))
	}
	if len(cards) == 0 {
		cards = append(cards, zp.Text("No schemes match").Fg(t.TextDim).Padding(20, 0))
	}
	editLabel := "Edit…"
	if s.Scheme == "System" {
		editLabel = "Edit a Copy…"
	}
	return zp.Col(
		zp.Row(
			zp.TextInput(t, "set.filter", p.filter).Placeholder("Filter schemes").W(zp.Px(220)),
			zp.Spacer(),
			zp.Text("Using").Fg(t.TextDim),
			zp.Text(s.Scheme).Bold().Ellipsis().Shrink(1).MinW(zp.Px(0)),
			pj.iconTextButton("set.scheme-edit", iconEdit, editLabel).Tooltip("Edit "+s.Scheme+"'s colours"),
		).Align(zp.Center).Gap(10).Margin(4, 0, 8, 0),
		// Three columns sharing the page's width (the dialog's is fixed),
		// so the gallery's edges line up with the row above.
		zp.Grid([]zp.Track{zp.Fr(1), zp.Fr(1), zp.Fr(1)}, cards...).Gap(10).ID("set.gallery").Droppable(zp.DropFiles),
		zp.Row(
			zp.Text("System follows the desktop's colours. Your own schemes are edited in place; others are copied first. "+
				"Drop a Ghostty theme or a Konsole scheme on the gallery to import it.").
				Size(t.FontSize-1).Fg(t.TextDim).Grow(1).Shrink(1).MinW(zp.Px(0)),
			pj.iconTextButton("set.import", iconImport, "Import…").Tooltip("Import a Ghostty theme or a Konsole colour scheme"),
		).Gap(12).Align(zp.Center).Margin(8, 0, 0, 0),
	)
}

// chooseProfileDir asks the desktop for a profile's starting folder.
func (pj *jumper) chooseProfileDir(id string) {
	start := ""
	if pr := pj.file.profile(id); pr != nil && pr.Dir != nil {
		start = expandHome(*pr.Dir)
	}
	go func() {
		paths, err := desktop.OpenFiles(context.Background(), desktop.FileDialog{
			Title: "Start In", AcceptLabel: "Choose", Directory: true, Folder: start})
		if err != nil {
			if !errors.Is(err, desktop.ErrCancelled) {
				pj.post(func() { pj.reportErr(err) })
			}
			return
		}
		if len(paths) == 0 {
			return
		}
		dir := tildeHome(paths[0])
		pj.post(func() {
			pj.change(func(s *Settings) {
				if pr := s.profile(id); pr != nil && pr.ID == id {
					pr.Dir = &dir
				}
			})
		})
	}()
}

// iconTextButton is a button with an icon before its label, as
// PuddleJumper's Edit… and Import.
func (pj *jumper) iconTextButton(id string, icon *zp.IconImage, label string) *zp.El {
	t := pj.theme
	return zp.Row(zp.Icon(icon, 14), zp.Text(label)).ID(id).Focusable().Gap(6).Align(zp.Center).
		H(zp.Px(30)).Padding(0, 12).Radius(t.ControlRadius).Bg(t.Surface).Border(1, t.Border).
		Cursor(zp.CursorPointer).Transition(t.Transition).Shrink(0).
		Hover(func(s *zp.Style) { s.Background = t.Surface.Mix(t.Text, 0.06) }).
		Focused(func(s *zp.Style) { s.BorderColor = t.Accent })
}

// chooseSchemeFiles asks the desktop for scheme files to import (a
// portal dialog, off this goroutine), starting in Downloads.
func (pj *jumper) chooseSchemeFiles() {
	start := ""
	if home, err := os.UserHomeDir(); err == nil {
		start = filepath.Join(home, "Downloads")
	}
	go func() {
		paths, err := desktop.OpenFiles(context.Background(), desktop.FileDialog{
			Title: "Import Colour Scheme", AcceptLabel: "Import", Multiple: true, Folder: start,
			Filters: []desktop.FileFilter{
				{Name: "Ghostty themes and Konsole colour schemes", Patterns: []string{"*"}},
				{Name: "Konsole colour schemes", Patterns: []string{"*.colorscheme"}},
			}})
		if err != nil {
			if !errors.Is(err, desktop.ErrCancelled) {
				pj.post(func() { pj.reportErr(err) })
			}
			return
		}
		pj.post(func() { pj.importSchemes(paths) })
	}()
}

// importSchemes imports scheme files and uses the last one imported.
func (pj *jumper) importSchemes(paths []string) {
	last := ""
	for _, path := range paths {
		name, err := importScheme(path)
		if err != nil {
			pj.reportErr(err)
			continue
		}
		last = name
	}
	if last != "" {
		pj.prefs.gallery = nil
		pj.change(func(s *Settings) { s.Scheme = last })
	}
}

// galleryScheme is a scheme for its gallery card, loaded once a dialog.
func (pj *jumper) galleryScheme(name string) zp.ColorScheme {
	p := &pj.prefs
	if systemScheme(name) { // (as tinted now: not kept)
		cs := pj.scheme(name)
		cs.Name = name
		return cs
	}
	if cs, ok := p.gallery[name]; ok {
		return cs
	}
	if p.gallery == nil {
		p.gallery = map[string]zp.ColorScheme{}
	}
	cs, _ := lookupScheme(name, pj.theme)
	cs.Name = name
	p.gallery[name] = cs
	return cs
}

// rexScriptsSection is Settings › Servers' client scripts.
func (pj *jumper) rexScriptsSection() *zp.El {
	t := pj.theme
	s := pj.file
	return pj.section("Rex Client Scripts",
		pj.field("Scripts file", "Lua sent to each Rex session as it's attached: key handlers and actions of your own (client.set_script).",
			zp.Row(
				zp.TextInput(t, "set.rexscripts", s.RexScripts).Placeholder("~/.config/puddle-jumper/rex.lua").W(zp.Px(200)),
				zp.Button(t, "set.rexscripts.send", "Send Now").Tooltip("Send it to every Rex session now"),
			).Gap(6).Align(zp.Center)),
	)
}

func (pj *jumper) profilesPage() *zp.El {
	t := pj.theme
	s := pj.file
	var rows []*zp.El
	for _, pr := range s.Profiles {
		row := zp.Row(zp.Text(pr.Name).Ellipsis().Shrink(1).MinW(zp.Px(0))).Gap(6).Align(zp.Center)
		if pr.ID == s.DefaultProfile {
			row.Kids(zp.Icon(iconStar, 13).Fg(t.Accent).Tooltip("New tabs open with it"))
		}
		rows = append(rows, row.Key(pr.ID).Padding(6, 10))
	}
	i := s.profileIndex(pj.prefs.profile)
	if i < 0 {
		i = 0
	}
	pr := s.Profiles[i]
	isDefault := pr.ID == s.DefaultProfile
	list := zp.Col(
		zp.ListView(t, "set.profile", pr.ID, rows...).Grow(1),
		zp.Row(
			zp.IconButton(t, "set.profile.add", iconNew).Tooltip("New profile"),
			zp.IconButton(t, "set.profile.copy", iconCopy).Tooltip("Copy this profile"),
			disable(zp.IconButton(t, "set.profile.delete", iconMinus).Tooltip("Delete this profile (not the default)"), isDefault),
		).Gap(2),
	).W(zp.Px(170)).Shrink(0).Gap(6)

	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	size := 0.0
	if pr.FontSize != nil {
		size = float64(*pr.FontSize)
	}
	form := zp.Col(
		pj.field("Name", "", zp.TextInput(t, "set.p.name", pr.Name).W(zp.Px(240))),
		pj.field("Open new tabs with this profile", "", disable(zp.Checkbox(t, "set.p.default", "", isDefault), isDefault)),
		pj.section("Overrides",
			pj.field("Colour scheme", "", zp.Select(t, "set.p.scheme", pj.schemeOptions(s.Scheme), str(pr.Scheme)).W(zp.Px(240))),
			pj.field("Font", "", zp.Select(t, "set.p.font", pj.fontOptions(str(pr.Font), s.Font), str(pr.Font)).W(zp.Px(240))),
			pj.field("Size", "", zp.NumberInput(t, "set.p.size", size, 0, 48, 0.5).Special("Inherit").Suffix("pt")),
			pj.field("Program", "Empty: your login shell.", zp.TextInput(t, "set.p.shell", str(pr.Shell)).Placeholder("$SHELL").W(zp.Px(240))),
			pj.field("Arguments", "", disable(zp.TextInput(t, "set.p.args", pj.argsText(pr)).W(zp.Px(240)), pr.Shell == nil)),
			pj.field("Start in", "Empty: where the focused pane is.", zp.Row(
				zp.Combobox(t, "set.p.dir", str(pr.Dir), pj.dirSugg.get(str(pr.Dir), dirSuggestions), false).Placeholder("~").W(zp.Px(206)),
				zp.IconButton(t, "set.p.browse", iconImport).Tooltip("Choose a folder"),
			).Gap(6).Align(zp.Center)),
		),
		zp.Text("Changing the program doesn't restart open terminals; it's used for the next.").
			Size(t.FontSize-1).Fg(t.TextDim).Margin(8, 0, 0, 0),
	).Grow(1).MinW(zp.Px(0))
	return zp.Row(list, form).Gap(16)
}

// ---------------------------------------------------------------- events --

// prefsEvent handles the dialog's events; it reports whether ev was one.
func (pj *jumper) prefsEvent(ev zp.Event) bool {
	p := &pj.prefs
	if p.open && pj.serversEvent(ev) {
		return true
	}
	if p.open && pj.tintEvent(ev) {
		return true
	}
	if p.open {
		page := p.st.Page
		if r, ok := p.st.Event(ev, pj.prefsSettings()); ok {
			for _, c := range r.Changes {
				pj.prefsEvent(c)
			}
			if r.Focus != "" {
				pj.focusTo = r.Focus
			}
			if p.st.Page != page && p.st.Page == "rex" {
				pj.checkLocal()
			}
			return true
		}
	}
	edit := func(f func(pr *Profile)) {
		pj.change(func(s *Settings) {
			if i := s.profileIndex(p.profile); i >= 0 {
				f(&s.Profiles[i])
			}
		})
	}
	// Text is kept as typed (the field shows it back); resolve trims it.
	optional := func(v string) *string {
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return &v
	}
	switch e := ev.(type) {
	case zp.Dropped:
		if e.ID != "set.gallery" {
			return false
		}
		pj.importSchemes(e.Files)
	case zp.Click:
		if e.ID == "set.bgtintcolour" {
			p.tintOpen = !p.tintOpen
			return true
		}
		if name, ok := strings.CutPrefix(e.ID, "set.scheme."); ok {
			pj.change(func(s *Settings) { s.Scheme = name })
			return true
		}
		switch e.ID {
		case "set.rexscripts.send":
			pj.saveSettings()
			pj.resendScripts()
		case "set.p.browse":
			pj.chooseProfileDir(p.profile)
		case "set.scheme-edit":
			pj.editScheme(pj.file.Scheme)
		case "set.import":
			pj.chooseSchemeFiles()
		case "set", "set.close":
			pj.closePrefs()
		case "set.profile.add", "set.profile.copy":
			id := newID()
			pj.change(func(s *Settings) {
				pr := Profile{Name: "New profile"}
				if i := s.profileIndex(p.profile); e.ID == "set.profile.copy" && i >= 0 {
					pr = *s.clone().profile(p.profile) // deep: its pointers aren't shared
					pr.Name += " copy"
				}
				pr.ID = id
				s.Profiles = append(s.Profiles, pr)
			})
			p.profile = id
		case "set.profile.delete":
			if p.profile != pj.file.DefaultProfile {
				pj.change(func(s *Settings) {
					if i := s.profileIndex(p.profile); i >= 0 {
						s.Profiles = slices.Delete(s.Profiles, i, i+1)
					}
				})
				p.profile = pj.file.DefaultProfile
			}
		default:
			return strings.HasPrefix(e.ID, "set.")
		}
	case zp.Selected:
		switch e.ID {
		case "set.profile":
			p.profile = e.Value
		case "set.font":
			pj.change(func(s *Settings) { s.Font = e.Value })
		case "set.winlayout":
			pj.change(func(s *Settings) { s.WindowLayout = e.Value })
		case "set.colours":
			pj.change(func(s *Settings) { s.Colours = e.Value })
		case "set.frame":
			pj.change(func(s *Settings) { s.Frame = e.Value })
		case "set.look":
			pj.change(func(s *Settings) { s.Look = e.Value })
		case "set.uifont":
			pj.change(func(s *Settings) { s.UIFont = e.Value })
		case "set.scheme":
			pj.change(func(s *Settings) { s.Scheme = e.Value })
		case "set.bgtint":
			pj.chooseTint(e.Value)
		case "set.blink":
			pj.change(func(s *Settings) { s.CursorBlink = e.Value })
		case "set.shape":
			pj.change(func(s *Settings) { s.CursorShape = e.Value })
		case "set.scrollbar":
			pj.change(func(s *Settings) { s.ScrollbarAt = e.Value })
		case "set.effects":
			pj.change(func(s *Settings) { s.Effects = e.Value })
		case "set.toasts":
			pj.change(func(s *Settings) { s.Toasts = e.Value })
		case "set.tablayout":
			pj.change(func(s *Settings) { s.TabLayout = e.Value })
		case "set.groupby":
			pj.change(func(s *Settings) { s.GroupBy = e.Value })
		case "set.p.scheme":
			edit(func(pr *Profile) { pr.Scheme = optional(e.Value) })
		case "set.p.font":
			edit(func(pr *Profile) { pr.Font = optional(e.Value) })
		default:
			return false
		}
	case zp.ValueChanged:
		v := e.Value
		switch e.ID {
		case "set.size":
			pj.change(func(s *Settings) { s.FontSize = float32(v) })
		case "set.spacing":
			pj.change(func(s *Settings) { s.LineSpacing = float32(v) })
		case "set.contrast":
			pj.change(func(s *Settings) { s.MinContrast = v })
		case "set.opacity":
			pj.change(func(s *Settings) { s.Opacity = float32(v / 100) })
		case "set.padding":
			pj.change(func(s *Settings) { s.Padding = float32(v) })
		case "set.gap":
			pj.change(func(s *Settings) { s.PaneGap = float32(v) })
		case "set.scrollback":
			pj.change(func(s *Settings) { s.Scrollback = int(v) })
		case "set.toastsecs":
			pj.change(func(s *Settings) { s.ToastSeconds = int(v) })
		case "set.quietafter":
			pj.change(func(s *Settings) { s.QuietAfter = int(v) })
		case "set.sidebarw":
			pj.change(func(s *Settings) { s.SidebarWidth = float32(v) })
		case "set.p.size":
			edit(func(pr *Profile) {
				pr.FontSize = nil
				if v > 0 {
					f := float32(v)
					pr.FontSize = &f
				}
			})
		default:
			return false
		}
	case zp.Toggled:
		switch e.ID {
		case "set.bold":
			pj.change(func(s *Settings) { s.BoldBright = e.On })
		case "set.frame":
			pj.change(func(s *Settings) { s.FrameColours = e.On })
		case "set.italic":
			pj.change(func(s *Settings) { s.Italic = e.On })
		case "set.marginfollows":
			pj.change(func(s *Settings) { s.MarginFollows = e.On })
		case "set.followreduced":
			pj.change(func(s *Settings) { s.FollowReducedMotion = e.On })
		case "set.diminactive":
			pj.change(func(s *Settings) { s.DimInactive = e.On })
		case "set.desatinactive":
			pj.change(func(s *Settings) { s.DesatInactive = e.On })
		case "set.crossfadetabs":
			pj.change(func(s *Settings) { s.CrossfadeTabs = e.On })
		case "set.sidebarglass":
			pj.change(func(s *Settings) { s.SidebarGlass = e.On })
		case "set.plainua":
			pj.change(func(s *Settings) { s.PlainUserAgent = e.On })
			pj.applyUserAgent()
		case "set.quietfocus":
			pj.change(func(s *Settings) { s.QuietFocus = e.On })
		case "set.notify":
			pj.change(func(s *Settings) { s.NotifyStatus = e.On })
		case "set.tint":
			pj.change(func(s *Settings) { s.TintBlocked = e.On })
		case "set.float":
			pj.change(func(s *Settings) { s.FloatBlocked = e.On })
		case "set.watchquiet":
			pj.change(func(s *Settings) { s.WatchQuiet = e.On })
		case "set.compact":
			pj.change(func(s *Settings) { s.Compact = e.On })
		case "set.confirmclose":
			pj.change(func(s *Settings) { s.ConfirmClose = e.On })
		case "set.reopen":
			pj.change(func(s *Settings) { s.Reopen = e.On })
		case "set.resume":
			pj.change(func(s *Settings) { s.ResumePrograms = e.On })
		case "set.confirm":
			pj.change(func(s *Settings) { s.ConfirmPaste = e.On })
		case "set.trim":
			pj.change(func(s *Settings) { s.TrimPaste = e.On })
		case "set.p.default":
			if e.On {
				pj.change(func(s *Settings) { s.DefaultProfile = p.profile })
			}
		default:
			return false
		}
	case zp.TextChanged:
		switch e.ID {
		case "set.filter":
			p.filter = e.Text
		case "set.p.name":
			edit(func(pr *Profile) { pr.Name = e.Text })
		case "set.p.shell":
			edit(func(pr *Profile) { pr.Shell = optional(e.Text) })
		case "set.p.args":
			p.args, p.argsFor = e.Text, p.profile
			edit(func(pr *Profile) { pr.Args = splitArgs(e.Text) })
		case "set.p.dir":
			edit(func(pr *Profile) { pr.Dir = optional(e.Text) })
		case "set.rexscripts":
			pj.change(func(s *Settings) { s.RexScripts = e.Text })
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// splitArgs splits arguments as a shell would: on spaces, but not inside
// quotes, and a backslash escapes the next character.
func splitArgs(s string) []string {
	var out []string
	var cur strings.Builder
	in, quote, esc := false, byte(0), false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case esc:
			cur.WriteByte(c)
			esc, in = false, true
		case c == '\\' && quote != '\'':
			esc = true
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case c == '"' || c == '\'':
			quote, in = c, true
		case c == ' ' || c == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteByte(c)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

// joinArgs is splitArgs' inverse: arguments quoted where they need it.
func joinArgs(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\"'\\") {
			a = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		q[i] = a
	}
	return strings.Join(q, " ")
}

// slider is a Slider with its value beside it.
func (pj *jumper) slider(id string, v, lo, hi, step float64, format string) *zp.El {
	t := pj.theme
	return zp.Row(
		zp.Text(fmt.Sprintf(format, v)).Fg(t.TextDim).Size(t.FontSize-1).W(zp.Px(44)),
		zp.Slider(t, id, v, lo, hi, step).W(zp.Px(180)),
	).Align(zp.Center).Gap(8)
}

// disable greys a control out and takes it out of reach.
func disable(e *zp.El, on bool) *zp.El {
	if on {
		e.Inert(true).Opacity(0.45)
	}
	return e
}

// argsText is what the arguments field shows: what's being typed, or the
// profile's arguments quoted.
func (pj *jumper) argsText(pr Profile) string {
	if pj.prefs.argsFor == pr.ID {
		return pj.prefs.args
	}
	return joinArgs(pr.Args)
}
