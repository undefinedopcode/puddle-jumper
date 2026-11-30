package main

import (
	"embed"

	zp "github.com/undefinedopcode/zeropoint"
)

// The protocol icons, PuddleJumper's: Lucide's (ISC; icons/lucide/LICENSE).
// Only local terminals for now; ssh, tmux and Rex join them.

//go:embed icons/lucide/*.svg
var iconFiles embed.FS

func lucide(name string) *zp.IconImage {
	b, err := iconFiles.ReadFile("icons/lucide/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return zp.MustIcon(zp.SVGIcon(string(b)))
}

var iconLocal = lucide("square-terminal")

// protocolIcon is the icon for what a pane is.
func protocolIcon(p *pane) *zp.IconImage { return iconLocal }
