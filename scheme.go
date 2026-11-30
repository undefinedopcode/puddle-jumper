package main

import (
	"os"
	"path/filepath"
	"sync"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/schemes"
)

// schemeDirs are where scheme files are looked for, after the built-in
// schemes: the app's own, then PuddleJumper's, Konsole's and
// qtermwidget's (Konsole format), then Ghostty's themes.
func schemeDirs() []string {
	var dirs []string
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		if home, err := os.UserHomeDir(); err == nil {
			data = filepath.Join(home, ".local", "share")
		}
	}
	if data != "" {
		dirs = append(dirs,
			filepath.Join(data, "puddle-jumper", "color-schemes"),
			filepath.Join(data, "puddlejumper", "color-schemes"),
			filepath.Join(data, "konsole"))
	}
	dirs = append(dirs, "/usr/share/konsole", "/usr/share/qtermwidget6/color-schemes", "/usr/share/qtermwidget5/color-schemes")
	if cfg, err := os.UserConfigDir(); err == nil {
		dirs = append(dirs, filepath.Join(cfg, "ghostty", "themes"))
	}
	return dirs
}

// schemeCache keeps schemes read from files: a terminal's scheme is
// looked up every time the view is made.
var schemeCache = struct {
	sync.Mutex
	m map[string]*zp.ColorScheme // nil: not found
}{m: map[string]*zp.ColorScheme{}}

// lookupScheme finds a scheme by name: "System" (from theme), a built-in
// one, or a file in schemeDirs.
func lookupScheme(name string, theme *zp.Theme) (zp.ColorScheme, bool) {
	if name == "" || name == "System" {
		if theme == nil {
			theme = &zp.DarkTheme
		}
		return schemes.System(theme), true
	}
	if cs, ok := schemes.Named(name); ok {
		return cs, true
	}
	schemeCache.Lock()
	defer schemeCache.Unlock()
	if cs, ok := schemeCache.m[name]; ok {
		if cs == nil {
			return zp.ColorScheme{}, false
		}
		return *cs, true
	}
	var found *zp.ColorScheme
	for _, dir := range schemeDirs() {
		for _, file := range []string{name + ".colorscheme", name} {
			b, err := os.ReadFile(filepath.Join(dir, file))
			if err != nil {
				continue
			}
			if cs, err := schemes.Parse(b, name); err == nil {
				found = &cs
				break
			}
		}
		if found != nil {
			break
		}
	}
	schemeCache.m[name] = found
	if found == nil {
		return zp.ColorScheme{}, false
	}
	return *found, true
}
