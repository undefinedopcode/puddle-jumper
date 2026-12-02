package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// fixLaunchEnv makes up for how desktops start apps, as PuddleJumper
// does. From a launcher (the Finder, the Dock, a desktop entry) the
// working directory is /, so shells would start there: home instead. On
// a Mac, an app from the Finder also gets launchd's bare environment: no
// locale (shells fall back to ASCII) and no PATH beyond the system's
// (tmux, which the app runs itself, is Homebrew's or MacPorts').
func fixLaunchEnv() {
	if wd, err := os.Getwd(); err == nil && wd == "/" {
		if home, err := os.UserHomeDir(); err == nil {
			os.Chdir(home)
		}
	}
	if runtime.GOOS != "darwin" {
		return
	}
	if os.Getenv("LANG") == "" && os.Getenv("LC_ALL") == "" && os.Getenv("LC_CTYPE") == "" {
		apple := ""
		if out, err := exec.Command("defaults", "read", "-g", "AppleLocale").Output(); err == nil {
			apple = strings.TrimSpace(string(out))
		}
		os.Setenv("LANG", macLocale(apple, pathExists))
	}
	os.Setenv("PATH", withPackageDirs(os.Getenv("PATH"), isDir))
}

// macLocale is the LANG for macOS's AppleLocale ("en_AU", "de_DE@currency=EUR"):
// its language and region in UTF-8, if the system has that locale, else
// en_US.UTF-8.
func macLocale(apple string, has func(string) bool) string {
	name, _, _ := strings.Cut(apple, "@")
	if name != "" {
		l := name + ".UTF-8"
		if has(filepath.Join("/usr/share/locale", l)) {
			return l
		}
	}
	return "en_US.UTF-8"
}

// packageDirs are where Mac package managers put programs: Homebrew's
// (Apple silicon, then Intel) and MacPorts'.
var packageDirs = []string{"/opt/homebrew/bin", "/opt/homebrew/sbin", "/usr/local/bin", "/usr/local/sbin", "/opt/local/bin", "/opt/local/sbin"}

// withPackageDirs is path with packageDirs that exist after what's there.
func withPackageDirs(path string, dir func(string) bool) string {
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == ':' })
	for _, d := range packageDirs {
		if !slices.Contains(parts, d) && dir(d) {
			parts = append(parts, d)
		}
	}
	return strings.Join(parts, ":")
}

func pathExists(p string) bool { _, err := os.Stat(p); return err == nil }
