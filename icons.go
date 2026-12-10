package main

import (
	"embed"

	zp "github.com/undefinedopcode/zeropoint"
)

// The protocol icons, PuddleJumper's: Lucide's (ISC; icons/lucide/LICENSE).
// Local terminals and tmux for now; ssh and Rex join them.

//go:embed icons/lucide/*.svg icons/connections/*.svg
var iconFiles embed.FS

func lucide(name string) *zp.IconImage {
	b, err := iconFiles.ReadFile("icons/lucide/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return zp.MustIcon(zp.SVGIcon(string(b)))
}

var (
	iconLocal  = lucide("square-terminal")
	iconServer = lucide("server")
	iconTmux   = connection("tmux-tab-icon")
)

// connection is one of PuddleJumper's own connection icons.
func connection(name string) *zp.IconImage {
	b, err := iconFiles.ReadFile("icons/connections/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return zp.MustIcon(zp.SVGIcon(string(b)))
}

// protocolIcon is the icon for what a pane is.
func protocolIcon(p *pane) *zp.IconImage {
	if p != nil && p.inTmux {
		return iconTmux
	}
	if p != nil && p.inRex {
		return iconRex
	}
	if p != nil && p.web != nil {
		return iconGlobe
	}
	return iconLocal
}
