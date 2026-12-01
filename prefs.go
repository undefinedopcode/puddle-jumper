package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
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
	open       bool
	page       string // "appearance", "colours", "terminal", "window", "profiles", "servers"
	profile    string // the profile being edited
	server     string // the saved server being edited
	rexScripts string // the scripts file as Settings opened
	fonts      []string
	uiFonts    []string                  // all installed families, for the interface font
	dirty      bool                      // file has changes not written yet
	filter     string                    // the scheme gallery's
	gallery    map[string]zp.ColorScheme // its schemes, loaded once a dialog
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
	p.rexScripts = pj.settings.RexScripts
	if p.page == "" {
		p.page = "appearance"
	}
	if p.page == "servers" {
		pj.checkLocal()
	}
	if pj.file.profileIndex(p.profile) < 0 {
		p.profile = pj.file.DefaultProfile
	}
	if p.fonts == nil {
		p.fonts = []string{} // asked for once
		go func() {
			fonts, all := monospaceFonts(), allFonts()
			pj.post(func() { pj.prefs.fonts, pj.prefs.uiFonts = fonts, all })
		}()
	}
}

func (pj *jumper) closePrefs() {
	pj.prefs.open = false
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

// monospaceFonts are the installed monospace families, from fontconfig.
func monospaceFonts() []string {
	out, err := exec.Command("fc-list", ":spacing=mono", "family").Output()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var fonts []string
	for _, line := range strings.Split(string(out), "\n") {
		name, _, _ := strings.Cut(line, ",") // the first of its names
		if name = strings.TrimSpace(name); name != "" && !seen[name] {
			seen[name] = true
			fonts = append(fonts, name)
		}
	}
	slices.SortFunc(fonts, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return fonts
}

// ------------------------------------------------------------------ view --

func (pj *jumper) prefsView() *zp.El {
	t := pj.theme
	p := &pj.prefs
	item := func(key, label string, icon *zp.IconImage) *zp.El {
		return zp.Row(zp.Icon(icon, 16).Fg(t.TextDim), zp.Text(label)).Key(key).Gap(10).Align(zp.Center).Padding(7, 10)
	}
	nav := zp.ListView(t, "set.page", p.page,
		item("appearance", "Appearance", iconLocal),
		item("colours", "Colours", iconPalette),
		item("terminal", "Terminal", iconSettings),
		item("window", "Tabs & Window", iconWindow),
		item("profiles", "Profiles", iconProfiles),
		item("servers", "Servers & Rex", iconRex),
	).W(zp.Px(180)).Shrink(0)
	var page *zp.El
	switch p.page {
	case "colours":
		page = pj.coloursPage()
	case "window":
		page = pj.windowPage()
	case "terminal":
		page = pj.terminalPage()
	case "profiles":
		page = pj.profilesPage()
	case "servers":
		page = pj.serversPage()
	default:
		page = pj.appearancePage()
	}
	body := zp.Col(
		zp.Row(zp.Text("Settings").Bold().Size(t.FontSize+3), zp.Spacer(),
			zp.IconButton(t, "set.close", zp.IconClose).Tooltip("Close (Escape)")).Align(zp.Center),
		zp.Row(nav, zp.Scroll(page.Padding(0, 14, 0, 4)).Grow(1)).Gap(16).Grow(1).MinH(zp.Px(0)),
	).Gap(14).W(zp.Px(880)).H(zp.Px(600))
	return zp.Modal(t, "set", p.open, body)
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

func (pj *jumper) appearancePage() *zp.El {
	t := pj.theme
	s := pj.file
	return zp.Col(
		pj.section("Window",
			pj.field("Layout", "Where the toolbar and the sidebar go. With the sidebar hidden, the tabs run along the top either way.",
				zp.Select(t, "set.winlayout", layoutChoices, s.WindowLayout).W(zp.Px(240))),
			pj.field("Colours", "The desktop's colour scheme for dialogs, menus and the bars. The sidebar and panes take the terminal scheme's.",
				zp.Select(t, "set.colours", colourChoices, s.Colours).W(zp.Px(240))),
			pj.field("Interface font", "", zp.Select(t, "set.uifont", pj.uiFontOptions(s.UIFont), s.UIFont).W(zp.Px(240))),
		),
		pj.section("Font",
			pj.field("Family", "", zp.Select(t, "set.font", pj.fontOptions(s.Font, ""), s.Font).W(zp.Px(240))),
			pj.field("Size", "", zp.NumberInput(t, "set.size", float64(s.FontSize), 6, 48, 0.5).Suffix("pt")),
			pj.field("Line spacing", "The height of a line, in lines.", pj.slider("set.spacing", float64(s.LineSpacing), 0.8, 2, 0.05, "%.2f×")),
		),
		pj.section("Rendering",
			pj.field("Bold text in bright colors", "As older terminals drew it.", zp.Switch(t, "set.bold", "", s.BoldBright)),
			pj.field("Allow italic text", "", zp.Switch(t, "set.italic", "", s.Italic)),
		),
		pj.section("Panes",
			pj.field("Padding", "Around a terminal's text.", zp.NumberInput(t, "set.padding", float64(s.Padding), 0, 32, 1).Suffix("px")),
			pj.field("Gap", "Between split panes, and round them.", zp.NumberInput(t, "set.gap", float64(s.PaneGap), 2, 32, 1).Suffix("px")),
			pj.field("Margin follows a full-screen program's background", "An editor's colour fills the margin round it, and its pane's frame.",
				zp.Switch(t, "set.marginfollows", "", s.MarginFollows)),
			pj.field("Focused pane: a brighter frame, not the accent", "", zp.Switch(t, "set.quietfocus", "", s.QuietFocus)),
		),
		pj.section("Effects",
			pj.field("Effects", "A glow round a pane as focus moves to it, a bell's in a pane in the background, and a pulse round a program waiting on you.", zp.Select(t, "set.effects", effectLevels, s.Effects).W(zp.Px(170))),
			pj.field("Dim inactive panes", "The panes without the keyboard, a little darker.", zp.Switch(t, "set.diminactive", "", s.DimInactive)),
			pj.field("Desaturate inactive panes", "And greyer. Each costs a little drawing every frame it changes.", zp.Switch(t, "set.desatinactive", "", s.DesatInactive)),
			pj.field("Crossfade tabs", "Switching tabs fades from one to the other.", zp.Switch(t, "set.crossfadetabs", "", s.CrossfadeTabs)),
			pj.field("Follow the desktop's \"no animations\"", "Motion is turned off, and effects are subtle at most.",
				zp.Switch(t, "set.followreduced", "", s.FollowReducedMotion)),
		),
	)
}

// coloursPage is the scheme gallery, each scheme a card in its own
// colours (filtered as you type), and readability.
func (pj *jumper) coloursPage() *zp.El {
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
		pj.section("Readability",
			pj.field("Minimum contrast", "Lightens or darkens text too close to its background. 1 is off.",
				pj.slider("set.contrast", s.MinContrast, 1, 7, 0.5, "%.1f:1")),
			pj.field("Background opacity", "", pj.slider("set.opacity", float64(s.Opacity)*100, 30, 100, 5, "%.0f%%")),
		),
		pj.section("Window",
			pj.field("Window frame in the scheme's colours", "The title bar and border too, not only the sidebar and panes.",
				zp.Switch(t, "set.frame", "", s.FrameColours)),
		),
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

func (pj *jumper) terminalPage() *zp.El {
	t := pj.theme
	s := pj.file
	return zp.Col(
		pj.section("Cursor",
			pj.field("Shape", "Programs may ask for another.", zp.Select(t, "set.shape", []zp.Option{
				{Value: "block", Label: "Block"}, {Value: "underline", Label: "Underline"}, {Value: "bar", Label: "I-beam"},
			}, s.CursorShape).W(zp.Px(170))),
			pj.field("Blinking", "", zp.Select(t, "set.blink", []zp.Option{
				{Value: "program", Label: "As the program asks"}, {Value: "on", Label: "Always"}, {Value: "off", Label: "Never"},
			}, s.CursorBlink)),
		),
		pj.section("Scrollback",
			pj.field("Lines kept", "For each terminal (for new terminals).",
				zp.NumberInput(t, "set.scrollback", float64(s.Scrollback), 1000, 1000000, 1000).Suffix("lines").W(zp.Px(170))),
			pj.field("Scrollbar", "", zp.Select(t, "set.scrollbar", []zp.Option{
				{Value: "none", Label: "Hidden"}, {Value: "left", Label: "Left"}, {Value: "right", Label: "Right"},
			}, s.ScrollbarAt).W(zp.Px(170))),
		),
		pj.section("Pasting",
			pj.field("Confirm pastes of several lines", "A shell may run each line as a command.", zp.Switch(t, "set.confirm", "", s.ConfirmPaste)),
			pj.field("Drop the last newline", "So a pasted command waits for Enter.", zp.Switch(t, "set.trim", "", s.TrimPaste)),
		),
	)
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

// windowPage is Tabs & Window: the tab layout and cards, startup and
// quitting.
func (pj *jumper) windowPage() *zp.El {
	t := pj.theme
	s := pj.file
	return zp.Col(
		pj.section("Tabs",
			pj.field("Layout", "", zp.Select(t, "set.tablayout", []zp.Option{
				{Value: "standard", Label: "Along the top"}, {Value: "thumbnails", Label: "Thumbnail sidebar"},
			}, s.TabLayout).W(zp.Px(170))),
			pj.field("Compact cards", "A small thumbnail, the details beside it.", zp.Switch(t, "set.compact", "", s.Compact)),
			pj.field("Group cards by", "Headers show when there's more than one group.", zp.Select(t, "set.groupby", groupBys, s.GroupBy).W(zp.Px(170))),
			pj.field("Sidebar width", "", zp.NumberInput(t, "set.sidebarw", float64(s.SidebarWidth), 140, 600, 10).Suffix("px")),
		),
		pj.section("Watch a Terminal",
			pj.field("Silence", "Mark a tab when its output stops: a handy \"build finished\" cue. Output in a tab you aren't looking at marks it anyway.",
				zp.Row(disable(zp.NumberInput(t, "set.quietafter", float64(s.QuietAfter), 1, 3600, 1).Suffix("s"), !s.WatchQuiet),
					zp.Switch(t, "set.watchquiet", "", s.WatchQuiet)).Gap(10).Align(zp.Center)),
			pj.field("Notify when a program needs you, finishes or fails", "Only for tabs you aren't looking at.",
				zp.Switch(t, "set.notify", "", s.NotifyStatus)),
			pj.field("Tint tabs whose program needs you", "", zp.Switch(t, "set.tint", "", s.TintBlocked)),
			pj.field("Move them to the front until answered", "", zp.Switch(t, "set.float", "", s.FloatBlocked)),
			zp.Text("For programs that say what they're doing (OSC 7501), such as Claude Code.").
				Size(t.FontSize-1).Fg(t.TextDim),
		),
		pj.section("Notifications",
			pj.field("In the window", "While it has the keyboard: a tab that needs you, finishes or fails, scripts' notices, and copies. Off: the desktop's notifications instead (copies still show here).",
				zp.Select(t, "set.toasts", toastCorners, s.Toasts).W(zp.Px(170))),
			pj.field("Finished ones stay for", "Waiting for you and failed stay until you act. "+keysOf(cmdFocusToasts)+" goes to the newest.",
				zp.NumberInput(t, "set.toastsecs", float64(s.ToastSeconds), 1, 600, 1).Suffix("s")),
		),
		pj.section("Startup",
			pj.field("Reopen workspaces and tabs", "Each pane starts a fresh shell where it was.", zp.Switch(t, "set.reopen", "", s.Reopen)),
			pj.field("Start programs again that said how", "Claude Code, Codex and OpenCode come back where they were, as can others the rules in resume-rules.json trust. Never as root.",
				disable(zp.Switch(t, "set.resume", "", s.ResumePrograms), !s.Reopen)),
		),
		pj.section("Quitting",
			pj.field("Ask while programs run", "Before quitting, or closing a workspace, with programs running in its terminals.",
				zp.Switch(t, "set.confirmclose", "", s.ConfirmClose)),
		),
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
				zp.TextInput(t, "set.p.dir", str(pr.Dir)).Placeholder("~").W(zp.Px(206)),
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
		case "set.page":
			p.page = e.Value
			if p.page == "servers" {
				pj.checkLocal()
			}
		case "set.profile":
			p.profile = e.Value
		case "set.font":
			pj.change(func(s *Settings) { s.Font = e.Value })
		case "set.winlayout":
			pj.change(func(s *Settings) { s.WindowLayout = e.Value })
		case "set.colours":
			pj.change(func(s *Settings) { s.Colours = e.Value })
		case "set.uifont":
			pj.change(func(s *Settings) { s.UIFont = e.Value })
		case "set.scheme":
			pj.change(func(s *Settings) { s.Scheme = e.Value })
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
