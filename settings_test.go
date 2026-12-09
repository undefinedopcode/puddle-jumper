package main

import (
	"encoding/json"
	zp "github.com/undefinedopcode/zeropoint"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const sampleConf = `[appearance]
colorScheme=Nord
fontFamily=Agave Nerd Font Mono
fontSize=14
lineSpacing=0
minimumContrast=3
boldIntense=true
blinkingCursor=false
paneGap=10
terminalMargin=4

[input]
confirmMultilinePaste=false

[profiles]
aaaa\colorScheme=Dracula
aaaa\name=Remote
aaaa\shellArgs=-t, "host, with comma"
aaaa\shellProgram=/usr/bin/ssh
bbbb\name=Default
cccc\fontSize=18
cccc\name=Big
default=bbbb
order=bbbb, aaaa, cccc

[rex]
lastServer=http://127.0.0.1:51460
trustedCertificates=@Variant(\0\0\0\b)

[servers]
list="[{\"address\":\"http://box:51433\",\"id\":\"{abc}\",\"kind\":\"rex\",\"name\":\"Box\",\"signInCommand\":\"rexproxy login\"},{\"address\":\"me@host\",\"kind\":\"tmux\",\"session\":\"work\"},{\"address\":\"vnc:5900\",\"kind\":\"vnc\"}]"

[session]
state="{\"current\":2}"

[window]
height=1018
maximized=true
width=1834
`

// home points the config and data directories at a temporary one.
func home(t *testing.T) string {
	d := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(d, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(d, "data"))
	// The session and its resume helpers are under the state directory:
	// never the user's.
	t.Setenv("XDG_STATE_HOME", filepath.Join(d, "state"))
	t.Setenv("PUDDLEJUMPER_SHELL", "")
	t.Setenv("HOME", d) // ~/.ssh/config and the like: never the user's
	return d
}

func TestMigrate(t *testing.T) {
	d := home(t)
	conf := filepath.Join(d, "config", "puddlejumper", "puddlejumper.conf")
	os.MkdirAll(filepath.Dir(conf), 0o755)
	os.WriteFile(conf, []byte(sampleConf), 0o644)

	s, from, err := loadSettings()
	if err != nil || from != conf {
		t.Fatalf("load: %v (from %q)", err, from)
	}
	if s.Font != "Agave Nerd Font Mono" || s.FontSize != 14 || s.Scheme != "Nord" || s.LineSpacing != 1 ||
		s.MinContrast != 3 || !s.BoldBright || s.CursorBlink != "off" || s.PaneGap != 10 || s.Padding != 4 ||
		s.ConfirmPaste || s.Window.Width != 1834 || !s.Window.Maximized {
		t.Fatalf("settings %+v", s)
	}
	if len(s.Profiles) != 3 || s.DefaultProfile != "bbbb" || s.Profiles[1].Name != "Remote" {
		t.Fatalf("profiles %+v default %s", s.Profiles, s.DefaultProfile)
	}

	// Inheritance: the default profile is the globals; Remote overrides
	// the scheme and shell; Big only the size.
	if r := s.resolve(""); r.profile != "bbbb" || r.scheme != "Nord" || r.command != nil {
		t.Fatalf("default %+v", r)
	}
	r := s.resolve("aaaa")
	if r.scheme != "Dracula" || r.font != "Agave Nerd Font Mono" ||
		!slices.Equal(r.command, []string{"/usr/bin/ssh", "-t", "host, with comma"}) {
		t.Fatalf("remote %+v", r)
	}
	// The saved servers this app opens (not VNC), and the last Rex server.
	if s.LastRexServer != "http://127.0.0.1:51460" || len(s.Servers) != 2 {
		t.Fatalf("rex %q, servers %+v", s.LastRexServer, s.Servers)
	}
	if b := s.Servers[0]; b.ID != "{abc}" || b.Name != "Box" || b.Address != "http://box:51433" || b.SignIn != "rexproxy login" {
		t.Fatalf("rex server %+v", b)
	}
	if m := s.Servers[1]; m.ID == "" || m.Kind != "tmux" || m.Session != "work" || m.displayName() != "me@host: work" {
		t.Fatalf("tmux server %+v", m)
	}
	if r := s.resolve("cccc"); r.size != 18 || r.scheme != "Nord" {
		t.Fatalf("big %+v", r)
	}
	if r := s.resolve("gone"); r.profile != "bbbb" {
		t.Fatalf("a missing profile resolved to %+v", r)
	}
	t.Setenv("PUDDLEJUMPER_SHELL", "/bin/fish")
	if r := s.resolve("aaaa"); !slices.Equal(r.command, []string{"/bin/fish"}) {
		t.Fatalf("PUDDLEJUMPER_SHELL: %v", r.command)
	}

	// The migration was saved: the next load reads it, not the INI.
	os.Remove(conf)
	s2, from, err := loadSettings()
	if err != nil || from != "" || s2.Font != s.Font || len(s2.Profiles) != 3 {
		t.Fatalf("reload: %+v from %q: %v", s2, from, err)
	}
}

func TestLoadFixes(t *testing.T) {
	home(t)
	path, _ := settingsPath()
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(`{"fontSize": 500, "opacity": 3, "profiles": [{"name": "A"}, {"id": "x"}, {"id": "x"}], "defaultProfile": "nope"}`), 0o644)
	s, _, err := loadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if s.FontSize != 13 || s.Opacity != 1 || s.Font != "monospace" || s.Scrollback != 10000 {
		t.Fatalf("values %+v", s)
	}
	if len(s.Profiles) != 3 || s.Profiles[0].ID == "" || s.Profiles[1].ID == s.Profiles[2].ID || s.Profiles[1].Name == "" {
		t.Fatalf("profiles %+v", s.Profiles)
	}
	if s.DefaultProfile != s.Profiles[0].ID {
		t.Fatalf("default %q", s.DefaultProfile)
	}
}

func TestFirstRun(t *testing.T) {
	home(t)
	s, from, err := loadSettings()
	if err != nil || from != "" || len(s.Profiles) != 1 || s.Profiles[0].Name != "Default" {
		t.Fatalf("%+v from %q: %v", s, from, err)
	}
	if path, _ := settingsPath(); !exists(path) {
		t.Fatal("not saved")
	}
}

func TestLookupScheme(t *testing.T) {
	d := home(t)
	dir := filepath.Join(d, "data", "konsole")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "Mine.colorscheme"), []byte("[Background]\nColor=1,2,3\n[Foreground]\nColor=200,200,200\n"), 0o644)
	if cs, ok := lookupScheme("Mine", nil); !ok || cs.Background.Hex() != "#010203" {
		t.Fatalf("Mine: %v %+v", ok, cs.Background)
	}
	if _, ok := lookupScheme("Nord", nil); !ok {
		t.Fatal("built-in Nord")
	}
	if _, ok := lookupScheme("NoSuchScheme", nil); ok {
		t.Fatal("found a missing scheme")
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// On a Mac the defaults are its version's look and the sidebar full
// height; elsewhere PuddleJumper's own, with the toolbar across.
func TestDefaultsOnMac(t *testing.T) {
	m, l := defaultSettingsOn("darwin"), defaultSettingsOn("linux")
	if m.Look != "desktop" || m.WindowLayout != "sidebar" {
		t.Errorf("mac: look %q, layout %q", m.Look, m.WindowLayout)
	}
	if l.Look != "zeropoint" || l.WindowLayout != "toolbar" {
		t.Errorf("linux: look %q, layout %q", l.Look, l.WindowLayout)
	}
	// A file that doesn't say keeps them.
	var s Settings = *m
	if err := json.Unmarshal([]byte(`{"sidebarGlass": true}`), &s); err != nil {
		t.Fatal(err)
	}
	s.fix()
	if s.Look != "desktop" || s.WindowLayout != "sidebar" || !s.SidebarGlass {
		t.Errorf("after a file: %+v", s)
	}
}

func TestTabStyleOn(t *testing.T) {
	if tabStyleOn("darwin") != zp.TabsCapsules || tabStyleOn("linux") != zp.TabsButtons {
		t.Fatal("tab styles")
	}
}
