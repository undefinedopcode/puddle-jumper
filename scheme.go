package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// systemScheme reports whether a scheme's name is the System one's (the
// desktop's colours): "System", or none.
func systemScheme(name string) bool { return name == "" || name == "System" }

// lookupScheme finds a scheme by name: "System" (from theme), a built-in
// one, or a file in schemeDirs.
func lookupScheme(name string, theme *zp.Theme) (zp.ColorScheme, bool) {
	if systemScheme(name) {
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

// schemeNames are the schemes to choose from: the built-in ones, then
// the files in schemeDirs (Konsole's; Ghostty themes too, which have no
// extension), each name once.
func schemeNames() []string {
	var names []string
	seen := map[string]bool{"System": true}
	add := func(n string) {
		if n != "" && !seen[n] && !strings.HasPrefix(n, "_") { // PuddleJumper's live stand-ins
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, cs := range schemes.Builtin() {
		add(cs.Name)
	}
	var files []string
	for _, dir := range schemeDirs() {
		ents, _ := os.ReadDir(dir)
		ghostty := strings.HasSuffix(dir, filepath.Join("ghostty", "themes"))
		for _, e := range ents {
			n := e.Name()
			switch {
			case e.IsDir():
			case strings.HasSuffix(n, ".colorscheme"):
				files = append(files, strings.TrimSuffix(n, ".colorscheme"))
			case ghostty && !strings.Contains(n, "."):
				files = append(files, n)
			}
		}
	}
	slices.SortFunc(files, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	for _, n := range files {
		add(n)
	}
	return names
}
