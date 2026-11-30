// PuddleJumper is a terminal for Linux built on zeropoint: tabs of
// terminal panes with live thumbnails in a sidebar.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
	"github.com/undefinedopcode/zeropoint/schemes"
)

func main() {
	font := flag.String("font", "monospace", "terminal font family")
	size := flag.Float64("size", 13, "terminal font size")
	tabs := flag.Int("tabs", 1, "tabs to open")
	scheme := flag.String("scheme", "System", `color scheme: a built-in name, or "System" to follow the desktop`)
	flag.Parse()

	app, err := zp.NewApp()
	if err != nil {
		log.Fatal(err)
	}
	theme := zp.DarkTheme
	if a, err := desktop.ReadAppearance(); err == nil {
		theme = a.Theme(&zp.DarkTheme)
	}
	cs := schemes.System(&theme)
	if *scheme != "System" {
		var ok bool
		if cs, ok = schemes.Named(*scheme); !ok {
			fmt.Fprintf(os.Stderr, "puddle-jumper: no color scheme %q\n", *scheme)
			os.Exit(2)
		}
	}

	pj := &jumper{
		app:    app,
		theme:  &theme,
		scheme: cs,
		font:   *font,
		size:   float32(*size),
		cmd:    flag.Args(),
	}
	pj.win = app.NewWindow(zp.WindowOptions{
		Title: "PuddleJumper", AppID: "puddle-jumper",
		Width: 1100, Height: 680, MinWidth: 480, MinHeight: 300,
		Theme: &theme,
	})
	pj.win.SetStyleSheet(style)
	for range max(1, *tabs) {
		if err := pj.newTab(); err != nil {
			log.Fatal(err)
		}
	}
	pj.show(0)
	go pj.run()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
	pj.closeAll()
}
