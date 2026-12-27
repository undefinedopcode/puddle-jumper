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
	if len(os.Args) == 3 && os.Args[1] == "--resume-helper" {
		os.Exit(runResumeHelper(os.Args[2])) // before anything: it becomes the program
	}
	if sock := os.Getenv(askpassEnv); sock != "" && os.Getenv("SSH_ASKPASS") != "" {
		os.Exit(runAskpass(sock)) // ssh asking (sshlogin.go)
	}
	fixLaunchEnv()
	startProfileToggle()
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
	// The command line overrides the settings for this run only: the
	// settings dialog saves the stored ones, without these.
	defaultProfile := ""
	if *profile != "" {
		for _, p := range settings.Profiles {
			if p.ID == *profile || p.Name == *profile {
				defaultProfile = p.ID
				break
			}
		}
		if defaultProfile == "" {
			fmt.Fprintf(os.Stderr, "puddle-jumper: no profile %q\n", *profile)
			os.Exit(2)
		}
	}
	var pj *jumper
	override := func(s *Settings) {
		if *font != "" {
			s.Font = *font
		}
		if *size > 0 && (pj == nil || !pj.zoomed) {
			s.FontSize = float32(*size)
		}
		if *scheme != "" {
			s.Scheme = *scheme
		}
		if defaultProfile != "" && s.profileIndex(defaultProfile) >= 0 {
			s.DefaultProfile = defaultProfile
		}
	}
	file := settings
	settings = file.clone()
	override(settings)

	app, err := zp.NewApp()
	if err != nil {
		log.Fatal(err)
	}
	desk, deskErr := desktop.ReadAppearance()
	theme := baseTheme(settings, desk, deskErr == nil)
	if _, ok := lookupScheme(settings.Scheme, &theme); !ok && *scheme != "" {
		fmt.Fprintf(os.Stderr, "puddle-jumper: no color scheme %q\n", settings.Scheme)
		os.Exit(2)
	}

	pj = &jumper{
		app:         app,
		theme:       &theme,
		untinted:    &theme,
		settings:    settings,
		file:        file,
		override:    override,
		warned:      map[string]bool{},
		posts:       make(chan func(), 8),
		deskReduced: desk.ReducedMotion,
		desk:        desk,
		deskOK:      deskErr == nil,
	}
	if len(flag.Args()) > 0 {
		pj.cmd = flag.Args()
	}
	pj.win = app.NewWindow(zp.WindowOptions{
		Title: "PuddleJumper", AppID: "puddle-jumper",
		Width: settings.Window.Width, Height: settings.Window.Height,
		MinWidth: 480, MinHeight: 300, Maximized: settings.Window.Maximized,
		Theme: &theme, ServerDecorations: settings.Frame == "desktop",
		NativeButtons: settings.Frame == "native",
	})
	pj.serverFrame, pj.nativeFrame = settings.Frame == "desktop", settings.Frame == "native"
	pj.win.SetStyleSheet(styleSheet(settings))
	if deskErr == nil {
		pj.win.SetButtonLayout(desk.Buttons()) // the desktop's side for them
	}
	pj.applyEffects()
	pj.watchDesktop()
	pj.watchWallpaper()
	pj.setTheme() // in a tint of your own (the wallpaper's comes when it's read)
	// Reopen the last session, unless the command line says what to open.
	tabsSet := false
	flag.Visit(func(f *flag.Flag) { tabsSet = tabsSet || f.Name == "tabs" })
	if !(settings.Reopen && pj.cmd == nil && !tabsSet && pj.restoreSession()) {
		pj.newSpace("Default", "", "")
		for range max(1, *tabs) {
			if err := pj.newTab(""); err != nil {
				log.Fatal(err)
			}
		}
	}
	if len(pj.space().tabs) == 0 && len(pj.spaces) == 1 {
		if err := pj.newTab(""); err != nil {
			log.Fatal(err)
		}
	}
	pj.switchTo(pj.cur)
	pj.runDone = make(chan struct{})
	go func() {
		pj.run()
		app.Post(app.Quit) // (a page's video may have a window open still)
	}()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
	pj.shutdown()
	if pj.media != nil {
		pj.media.Close()
	}
}
