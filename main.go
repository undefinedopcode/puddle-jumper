// PuddleJumper is a terminal for Linux built on zeropoint: tabs of split
// terminal panes with live thumbnails in a sidebar.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"
)

func main() {
	font := flag.String("font", "", "terminal font family (default: the settings')")
	size := flag.Float64("size", 0, "terminal font size (default: the settings')")
	tabs := flag.Int("tabs", 1, "tabs to open")
	scheme := flag.String("scheme", "", `color scheme: a name, or "System" to follow the desktop (default: the settings')`)
	profile := flag.String("profile", "", "the profile for new tabs, by name or ID (default: the settings' default)")
	flag.Parse()

	settings, migrated, err := loadSettings()
	if err != nil {
		log.Printf("puddle-jumper: settings: %v", err)
	}
	if migrated != "" {
		log.Printf("puddle-jumper: took settings and profiles from %s", migrated)
	}
	// The command line overrides the settings for this run only; nothing
	// saves the settings after this yet.
	if *font != "" {
		settings.Font = *font
	}
	if *size > 0 {
		settings.FontSize = float32(*size)
	}
	if *scheme != "" {
		settings.Scheme = *scheme
	}
	if *profile != "" {
		found := false
		for _, p := range settings.Profiles {
			if p.ID == *profile || p.Name == *profile {
				settings.DefaultProfile, found = p.ID, true
				break
			}
		}
		if !found {
			fmt.Fprintf(os.Stderr, "puddle-jumper: no profile %q\n", *profile)
			os.Exit(2)
		}
	}

	app, err := zp.NewApp()
	if err != nil {
		log.Fatal(err)
	}
	theme := zp.DarkTheme
	if a, err := desktop.ReadAppearance(); err == nil {
		theme = a.Theme(&zp.DarkTheme)
	}
	if _, ok := lookupScheme(settings.Scheme, &theme); !ok && *scheme != "" {
		fmt.Fprintf(os.Stderr, "puddle-jumper: no color scheme %q\n", settings.Scheme)
		os.Exit(2)
	}

	pj := &jumper{
		app:      app,
		theme:    &theme,
		settings: settings,
		warned:   map[string]bool{},
	}
	if len(flag.Args()) > 0 {
		pj.cmd = flag.Args()
	}
	pj.win = app.NewWindow(zp.WindowOptions{
		Title: "PuddleJumper", AppID: "puddle-jumper",
		Width: settings.Window.Width, Height: settings.Window.Height,
		MinWidth: 480, MinHeight: 300, Maximized: settings.Window.Maximized,
		Theme: &theme,
	})
	pj.win.SetStyleSheet(styleSheet(settings))
	for range max(1, *tabs) {
		if err := pj.newTab(""); err != nil {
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
