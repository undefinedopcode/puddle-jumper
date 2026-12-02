package main

import (
	_ "embed"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
)

// About PuddleJumper: its mark (the original's portal prompt), version,
// what it is, the system it's on, credits and its page.

// appVersion is PuddleJumper's version; About adds the commit built from.
const appVersion = "0.1.0"

const (
	cmdAbout = "about"
	homePage = "https://github.com/undefinedopcode/puddle-jumper"
)

//go:embed icons/app/portal-prompt.svg
var portalPrompt string

var iconPortal = zp.MustIcon(zp.SVGIcon(portalPrompt))

// aboutBox is the About dialog's state.
type aboutBox struct {
	open, copied bool
	system       string // the system line, found as it opens
}

// commit is the commit built from (with "+" if the tree had changes), or
// "" outside a git checkout.
func commit() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	rev, dirty := "", false
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if rev != "" && dirty {
		rev += "+"
	}
	return rev
}

func versionLine() string {
	if c := commit(); c != "" {
		return appVersion + " (" + c + ")"
	}
	return appVersion
}

// systemLine is "<OS> · <arch>".
func systemLine() string {
	return osName() + " · " + runtime.GOARCH
}

// osName is the system's name and version, as it calls itself.
func osName() string {
	switch runtime.GOOS {
	case "darwin":
		if out, err := exec.Command("sw_vers", "-productVersion").Output(); err == nil {
			return "macOS " + strings.TrimSpace(string(out))
		}
		return "macOS"
	case "linux":
		if b, err := os.ReadFile("/etc/os-release"); err == nil {
			if name := osRelease(string(b)); name != "" {
				return name
			}
		}
		return "Linux"
	}
	return runtime.GOOS
}

// osRelease is os-release's PRETTY_NAME, else its NAME.
func osRelease(s string) string {
	vals := map[string]string{}
	for _, l := range strings.Split(s, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			vals[k] = strings.Trim(v, `"'`)
		}
	}
	if v := vals["PRETTY_NAME"]; v != "" {
		return v
	}
	return vals["NAME"]
}

func (pj *jumper) aboutInfo() zp.AboutInfo {
	return zp.AboutInfo{
		Icon: iconPortal, Name: "PuddleJumper", Version: versionLine(),
		Summary: "A terminal for local shells, tmux and Rex sessions,\nwith split panes and a tab for each.",
		Details: []string{pj.about.system, "built on zeropoint and libghostty · icons from Lucide"},
		Link:    homePage,
	}
}

func (pj *jumper) openAbout() {
	pj.about = aboutBox{open: true, system: systemLine()}
}

func (pj *jumper) aboutView() *zp.El {
	t := pj.theme
	return zp.Modal(t, "about", pj.about.open, zp.AboutSheet(t, "about", pj.aboutInfo(), pj.about.copied))
}

// aboutEvent handles the About dialog's events.
func (pj *jumper) aboutEvent(ev zp.Event) bool {
	c, ok := ev.(zp.Click)
	if !ok || !strings.HasPrefix(c.ID, "about") {
		return false
	}
	switch c.ID {
	case "about", "about.close":
		pj.about.open = false
		pj.refocus()
	case "about.copy":
		pj.app.SetClipboard(pj.aboutInfo().VersionInfo())
		pj.about.copied = true
	case "about.link":
		pj.reportErr(openBrowser(homePage))
	default:
		return false
	}
	return true
}
