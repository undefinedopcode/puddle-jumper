package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
)

// Settings are the app's, stored as JSON in the user's config directory
// (settings.json under puddle-jumper). Fields missing from the file keep
// their defaults, so it can be edited by hand and stay small.
type Settings struct {
	Font          string  `json:"font"`
	FontSize      float32 `json:"fontSize"`
	Scheme        string  `json:"scheme"`      // a scheme's name; "System" follows the desktop's accent
	LineSpacing   float32 `json:"lineSpacing"` // the cell height, in line heights
	MinContrast   float64 `json:"minContrast"` // 1: off
	Opacity       float32 `json:"opacity"`     // the terminals' background
	BoldBright    bool    `json:"boldBright"`
	CursorBlink   string  `json:"cursorBlink"` // "program", "on" or "off"
	Padding       float32 `json:"padding"`     // around a terminal's text
	PaneGap       float32 `json:"paneGap"`
	Scrollback    int     `json:"scrollback"`
	Italic        bool    `json:"italic"`            // italic text in italics
	MarginFollows bool    `json:"paddingFollowsApp"` // a full-screen program's background fills the margin and pane
	QuietFocus    bool    `json:"quietFocus"`        // the focused pane: a brighter frame, not the accent
	CursorShape   string  `json:"cursorShape"`       // block, underline or bar
	ScrollbarAt   string  `json:"scrollbar"`         // right, left or none
	WatchQuiet    bool    `json:"monitorSilence"`    // mark a tab when its output stops
	QuietAfter    int     `json:"silenceTimeout"`    // seconds
	// Programs that say what they're doing (OSC 7501).
	NotifyStatus bool `json:"notifyProgramStatus"` // a notification when one needs you, finishes or fails
	TintBlocked  bool `json:"tintBlockedTabs"`     // tint the tabs waiting on you
	FloatBlocked bool `json:"floatBlockedTabs"`    // and move them to the front until answered
	// Notifications in the window, while it's focused: a corner, or off
	// (the desktop's instead).
	Toasts       string `json:"inWindowNotifications"`
	ToastSeconds int    `json:"finishedNotificationSeconds"` // how long finished ones stay
	// Effects: full, subtle or off; and whether the desktop's "no
	// animations" turns motion off.
	Effects             string `json:"effects"`
	FollowReducedMotion bool   `json:"followReducedMotion"`
	// Colours: the window's: "desktop", "own", or the style's own (its
	// platform's colours: "style" light or dark as the desktop is,
	// "style-dark", "style-light"); UIFont its font ("": the desktop's).
	Colours string `json:"windowColours"`
	UIFont  string `json:"uiFont"`
	// Look: the controls' and window buttons' shapes, a zeropoint look's
	// name ("zeropoint", "mac", ...) or "desktop" (the nearest the
	// desktop's).
	Look string `json:"look"`
	// Frame: the window's title bar and border, "own" (PuddleJumper's),
	// "native" (PuddleJumper's, with the Mac's own window buttons in it;
	// elsewhere as "own") or "desktop" (the compositor's, where it has
	// them: Plasma, not GNOME).
	Frame string `json:"windowFrame"`
	// WindowLayout: "toolbar" (the toolbar spans the window's top, the
	// sidebar below it) or "sidebar" (the sidebar runs the window's
	// height, the toolbar beside it).
	WindowLayout  string   `json:"windowLayout"`
	DimInactive   bool     `json:"dimInactivePanes"`        // the panes without the keyboard, a little darker
	DesatInactive bool     `json:"desaturateInactivePanes"` // and greyer (a layer each: off by default)
	CrossfadeTabs bool     `json:"crossfadeTabs"`
	SidebarGlass  bool     `json:"sidebarGlass"`       // the desktop shows through the sidebar, blurred
	SeenTips      []string `json:"seenTips,omitempty"` // the tips put away (helpkeys.go)
	// Shortcuts set (keybind.go): by command, or "rex:" and a Rex action.
	Keys map[string]KeyBinding `json:"keys,omitempty"`

	Reopen bool `json:"reopen"` // the last session's workspaces and tabs, at startup
	// Programs that said how (OSC 7577) start again when they're reopened.
	ResumePrograms bool `json:"resumePrograms"`
	ConfirmClose   bool `json:"confirmCloseWithRunningProcesses"`
	FrameColours   bool `json:"frameFollowsScheme"` // the window frame in the terminal scheme's colours
	// WallpaperTint colours the System scheme's background: "auto" (on a
	// Mac, a wash of the wallpaper's colour: tint.go), "off", or a
	// colour of your own ("#rrggbb").
	WallpaperTint string `json:"wallpaperTint"`
	ConfirmPaste  bool   `json:"confirmMultilinePaste"`
	TrimPaste     bool   `json:"trimPaste"`

	SidebarWidth float32 `json:"sidebarWidth"`
	TabLayout    string  `json:"tabLayout"`      // thumbnails (the sidebar) or standard (a strip)
	Compact      bool    `json:"sidebarCompact"` // small thumbnails, details beside them
	GroupBy      string  `json:"sidebarGroupBy"` // "", session, host or kind
	Window       struct {
		Width     float32 `json:"width"`
		Height    float32 `json:"height"`
		Maximized bool    `json:"maximized,omitempty"`
	} `json:"window"`

	Profiles       []Profile `json:"profiles"`
	DefaultProfile string    `json:"defaultProfile"`

	Servers       []SavedServer `json:"servers,omitempty"`        // the Servers menu's
	LastRexServer string        `json:"lastRexServer,omitempty"`  // as Connect to Rex Server last had it
	RexScripts    string        `json:"rexScriptsFile,omitempty"` // Lua sent to each Rex session (client.set_script)

	// This computer's server (localserver.go).
	LocalServer     string `json:"localServer,omitempty"`        // "atlantis" or "rex"; "": whichever is installed
	LocalServerPath string `json:"localServerPath,omitempty"`    // its program; "": found on PATH
	LocalSocket     string `json:"localSocket,omitempty"`        // atlantis's --socket; "": its own
	LocalFlags      string `json:"localServerFlags,omitempty"`   // more for server start (serve's flags)
	StartLocal      string `json:"startLocal,omitempty"`         // connecting with none running: "" asks, "auto", "off"
	StartAtLaunch   bool   `json:"startLocalAtLaunch,omitempty"` // started with the app

	QuickViewSource bool `json:"quickViewSource,omitempty"` // Markdown in Quick View as its source, not rendered
	// PlainUserAgent: web panes tell sites only that they're zeropoint,
	// without the tokens borrowed from Chrome (web.PlainUserAgent).
	PlainUserAgent bool `json:"webPlainUserAgent,omitempty"`
}

// SavedServer is a server in the Servers menu, as PuddleJumper's: a Rex
// server (a session picked when connecting), or a host's tmux session.
type SavedServer struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // "rex" or "tmux"
	Name    string `json:"name"`
	Address string `json:"address"`           // Rex: its address; tmux: the host (ssh's)
	Session string `json:"session,omitempty"` // tmux: the session's name
	// Rex: a command that gets through an auth proxy in front of it, and
	// one that puts a new SSH certificate in the agent (signing in).
	SignIn    string `json:"signInCommand,omitempty"`
	CertLogin string `json:"certLoginCommand,omitempty"`
}

// server is the saved server with an ID, or nil.
func (s *Settings) server(id string) *SavedServer {
	for i := range s.Servers {
		if s.Servers[i].ID == id {
			return &s.Servers[i]
		}
	}
	return nil
}

// displayName is a saved server's name, or its address.
func (v SavedServer) displayName() string {
	if n := strings.TrimSpace(v.Name); n != "" {
		return n
	}
	if v.Kind == "tmux" && v.Session != "" {
		return v.Address + ": " + v.Session
	}
	return v.Address
}

// Profile is a named set of overrides for the terminals opened with it.
// A field left out inherits the global setting.
type Profile struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Scheme   *string  `json:"scheme,omitempty"`
	Font     *string  `json:"font,omitempty"`
	FontSize *float32 `json:"fontSize,omitempty"`
	Shell    *string  `json:"shell,omitempty"` // the program; its arguments are Args
	Args     []string `json:"args,omitempty"`
	Dir      *string  `json:"dir,omitempty"` // where new tabs start
}

func defaultSettings() *Settings { return defaultSettingsOn(runtime.GOOS) }

// defaultSettingsOn is the defaults on goos: on a Mac, the look of its
// version (Tahoe's from macOS 26) and the sidebar full height, as the
// Mac's own apps have them.
func defaultSettingsOn(goos string) *Settings {
	s := &Settings{
		Font: "monospace", FontSize: 13, Scheme: "System",
		LineSpacing: 1, MinContrast: 1, Opacity: 1,
		CursorBlink: "program", Padding: 8, PaneGap: 8, Scrollback: 10000,
		CursorShape: "block", ScrollbarAt: "right", QuietAfter: 10,
		NotifyStatus: true, TintBlocked: true, FloatBlocked: true, Toasts: "top-right", ToastSeconds: 6,
		Effects: "full", FollowReducedMotion: true, DimInactive: true, CrossfadeTabs: true, Colours: "desktop", Look: "zeropoint", Frame: "own",
		Italic: true, MarginFollows: true, QuietFocus: true,
		ConfirmPaste: true, SidebarWidth: 220, Reopen: true, WallpaperTint: "auto", ResumePrograms: true, ConfirmClose: true, FrameColours: true,
	}
	s.Window.Width, s.Window.Height = 1100, 680
	s.WindowLayout = "toolbar"
	if goos == "darwin" {
		s.Look, s.WindowLayout = "desktop", "sidebar"
	}
	return s
}

// fix keeps the settings usable whatever the file said: values in range,
// and a default profile that exists.
func (s *Settings) fix() {
	d := defaultSettings()
	if s.Font == "" {
		s.Font = d.Font
	}
	if s.FontSize < 4 || s.FontSize > 96 {
		s.FontSize = d.FontSize
	}
	if s.Scheme == "" {
		s.Scheme = d.Scheme
	}
	if s.Frame != "desktop" && s.Frame != "native" {
		s.Frame = "own"
	}
	if s.WindowLayout != "sidebar" {
		s.WindowLayout = "toolbar"
	}
	switch s.Colours {
	case "own", "style", "style-dark", "style-light":
	default:
		s.Colours = "desktop"
	}
	if _, ok := zp.ParseLook(s.Look); !ok && s.Look != "desktop" {
		s.Look = "zeropoint"
	}
	if s.Effects != "subtle" && s.Effects != "off" {
		s.Effects = "full"
	}
	if !validCorner(s.Toasts) {
		s.Toasts = d.Toasts
	}
	if s.ToastSeconds < 1 || s.ToastSeconds > 600 {
		s.ToastSeconds = d.ToastSeconds
	}
	if s.LineSpacing < 0.5 || s.LineSpacing > 3 {
		s.LineSpacing = 1
	}
	s.MinContrast = max(1, min(s.MinContrast, 21))
	s.Opacity = max(0, min(s.Opacity, 1))
	if _, ok := zp.ParseHex(s.WallpaperTint); s.WallpaperTint != "off" && !(ok && strings.HasPrefix(s.WallpaperTint, "#")) {
		s.WallpaperTint = "auto"
	}
	s.Padding = max(0, min(s.Padding, 64))
	s.PaneGap = max(2, min(s.PaneGap, 64))
	if s.Scrollback <= 0 {
		s.Scrollback = d.Scrollback
	}
	s.SidebarWidth = max(140, min(s.SidebarWidth, 600))
	if s.CursorShape != "underline" && s.CursorShape != "bar" {
		s.CursorShape = "block"
	}
	if s.ScrollbarAt != "left" && s.ScrollbarAt != "none" {
		s.ScrollbarAt = "right"
	}
	s.QuietAfter = max(1, min(s.QuietAfter, 3600))
	if s.TabLayout != "standard" {
		s.TabLayout = "thumbnails"
	}
	switch s.GroupBy {
	case "", "session", "host", "kind":
	default:
		s.GroupBy = ""
	}
	if s.Window.Width < 480 || s.Window.Height < 300 {
		s.Window = d.Window
	}
	seen := map[string]bool{}
	ps := s.Profiles[:0]
	for _, p := range s.Profiles {
		if p.ID == "" || seen[p.ID] {
			p.ID = newID()
		}
		seen[p.ID] = true
		if p.Name == "" {
			p.Name = "Profile"
		}
		ps = append(ps, p)
	}
	s.Profiles = ps
	if len(s.Profiles) == 0 {
		s.Profiles = []Profile{{ID: newID(), Name: "Default"}}
	}
	if !seen[s.DefaultProfile] {
		s.DefaultProfile = s.Profiles[0].ID
	}
}

// profile is the profile with this ID; a missing one is the default.
func (s *Settings) profile(id string) *Profile {
	for i := range s.Profiles {
		if s.Profiles[i].ID == id {
			return &s.Profiles[i]
		}
	}
	for i := range s.Profiles {
		if s.Profiles[i].ID == s.DefaultProfile {
			return &s.Profiles[i]
		}
	}
	return &s.Profiles[0]
}

// resolved is what a terminal opened with a profile gets.
type resolved struct {
	profile string // its ID
	font    string
	size    float32
	scheme  string
	command []string // empty: the user's shell
	dir     string
}

// resolve applies profile id over the global settings. It's done each
// time a terminal is shown, so a global change reaches every profile
// that doesn't override it.
func (s *Settings) resolve(id string) resolved {
	p := s.profile(id)
	r := resolved{profile: p.ID, font: s.Font, size: s.FontSize, scheme: s.Scheme}
	set := func(v *string) bool { return v != nil && strings.TrimSpace(*v) != "" }
	if set(p.Font) {
		r.font = *p.Font
	}
	if p.FontSize != nil && *p.FontSize > 0 {
		r.size = *p.FontSize
	}
	if set(p.Scheme) {
		r.scheme = *p.Scheme
	}
	if set(p.Shell) {
		r.command = append([]string{expandHome(strings.TrimSpace(*p.Shell))}, p.Args...)
	}
	// As in PuddleJumper, an explicit per-run shell wins over profiles.
	if sh := os.Getenv("PUDDLEJUMPER_SHELL"); sh != "" {
		r.command = []string{sh}
	}
	if set(p.Dir) {
		r.dir = expandHome(strings.TrimSpace(*p.Dir))
	}
	return r
}

func newID() string {
	var b [4]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func expandHome(p string) string {
	if p == "~" || len(p) > 1 && p[:2] == "~/" {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}

// settingsPath is where the settings live.
func settingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "puddle-jumper", "settings.json"), nil
}

// loadSettings reads the settings. The first time, with no file yet, it
// takes what it can from PuddleJumper's config, and saves the result.
// migrated says where from ("" if not).
func loadSettings() (s *Settings, migrated string, err error) {
	s = defaultSettings()
	path, err := settingsPath()
	if err != nil {
		s.fix()
		return s, "", err
	}
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(b, s); err != nil {
			s = defaultSettings()
			s.fix()
			return s, "", fmt.Errorf("%s: %w", path, err)
		}
		s.fix()
		return s, "", nil
	case !errors.Is(err, fs.ErrNotExist):
		s.fix()
		return s, "", err
	}
	if conf := puddleJumperConf(); conf != "" {
		if err := migrate(s, conf); err == nil {
			migrated = conf
		}
	}
	s.fix()
	return s, migrated, s.save()
}

// save writes the settings, replacing the file whole so a crash can't
// leave half of it.
func (s *Settings) save() error {
	path, err := settingsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// pointsToPx is a font size in points (as the settings and PuddleJumper
// keep it) in zeropoint's logical pixels, at 96 to the inch as Qt has it.
func pointsToPx(pt float32) float32 { return pt * 96 / 72 }
