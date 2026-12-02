package main

import (
	"runtime"
	"strings"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

// About opens from its command, says what it is, and closes; on a Mac
// the menu's About and Settings go to the app menu (their roles).
func TestAbout(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	pj.command(cmdAbout)
	if !pj.about.open || !strings.HasSuffix(pj.about.system, " · "+runtime.GOARCH) {
		t.Fatalf("about %+v", pj.about)
	}
	a := pj.aboutInfo()
	if a.Name != "PuddleJumper" || !strings.HasPrefix(a.Version, appVersion) || a.Icon == nil || a.Link != homePage {
		t.Fatalf("info %+v", a)
	}
	if pj.aboutView() == nil {
		t.Fatal("no view")
	}
	if !pj.aboutEvent(zp.Click{ID: "about.close"}) || pj.about.open {
		t.Fatal("not closed")
	}
	if pj.aboutEvent(zp.Click{ID: "aboutness"}) {
		t.Fatal("took another's click")
	}

	menus, runs := pj.menuBar()
	roles := map[zp.MenuBarRole]string{}
	var walk func([]zp.MenuBarItem)
	walk = func(its []zp.MenuBarItem) {
		for _, it := range its {
			if it.Role != zp.MenuRoleNone {
				roles[it.Role] = it.ID
			}
			walk(it.Items)
		}
	}
	walk(menus)
	if roles[zp.MenuRoleAbout] != "cmd."+cmdAbout || roles[zp.MenuRoleSettings] != "cmd."+cmdSettings {
		t.Fatalf("roles %v", roles)
	}
	runs["cmd."+cmdAbout]()
	if !pj.about.open {
		t.Fatal("the menu item doesn't open it")
	}
}

func TestOSRelease(t *testing.T) {
	if got := osRelease("NAME=\"Arch Linux\"\nPRETTY_NAME=\"Arch Linux\"\nID=arch\n"); got != "Arch Linux" {
		t.Fatal(got)
	}
	if got := osRelease("NAME=Fedora\n"); got != "Fedora" {
		t.Fatal(got)
	}
}
