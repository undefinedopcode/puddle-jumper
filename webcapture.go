package main

import (
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/undefinedopcode/zeropoint/web"
)

// webCapture is the cameras and microphones pages may ask for: the
// system's. Tests make it none.
var webCapture = func() web.CaptureDevices { return web.SystemCaptureDevices("PuddleJumper") }

// webGamepads is the game controllers pages may read (once the person
// presses a button on one): the system's. Tests make it none.
var webGamepads = func() web.Gamepads { return web.SystemGamepads() }

// webSpeech speaks for pages (speechSynthesis): the system's (Piper),
// looked for once; pages see no speech without it. Tests make it none.
var webSpeech = sync.OnceValue(web.SystemSpeech)

// webRecognizer recognizes speech for pages (SpeechRecognition): a
// go-whisper server's ($GOWHISPER_ADDR, else localhost:8084), looked
// for once; pages see no recognition without one. Tests make it none.
var webRecognizer = sync.OnceValue(func() web.SpeechRecognizer {
	if w := web.FindWhisper(2 * time.Second); w != nil {
		return w
	}
	return nil
})

// webPerms are what each site's been allowed (or refused) for the run:
// a page asking for what's undecided asks the person, in the prompt
// panel. Esc decides nothing (the page may ask again).
type webPerms struct {
	pj *jumper
	mu sync.Mutex
	// decided: origin → permission name → granted
	decided map[string]map[string]bool
}

func (pj *jumper) webPermissions() *webPerms {
	if pj.perms == nil {
		pj.perms = &webPerms{pj: pj, decided: map[string]map[string]bool{}}
	}
	return pj.perms
}

func (w *webPerms) State(origin, name string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	g, ok := w.decided[origin][name]
	switch {
	case !ok:
		return "prompt"
	case g:
		return "granted"
	}
	return "denied"
}

func (w *webPerms) decide(origin string, names []string, granted bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.decided[origin]
	if m == nil {
		m = map[string]bool{}
		w.decided[origin] = m
	}
	for _, n := range names {
		m[n] = granted
	}
}

// Request asks, on the app's goroutine (waiting while another question's
// open: a minute at most, then it's no).
func (w *webPerms) Request(origin string, names []string, answer func(bool)) {
	deadline := time.Now().Add(time.Minute)
	var try func()
	try = func() {
		q := question{title: permTitle(origin, names), note: "For as long as PuddleJumper's open", pick: true,
			items:    []promptItem{{id: "allow", title: "Allow"}, {id: "deny", title: "Don't Allow"}},
			selected: "allow",
			done: func(_, id string) {
				ok := id == "allow"
				w.decide(origin, names, ok)
				answer(ok)
			},
			cancelled: func() { answer(false) }}
		if w.pj.prompt == nil && w.pj.ask(q) {
			return
		}
		if time.Now().After(deadline) {
			answer(false)
			return
		}
		time.AfterFunc(500*time.Millisecond, func() { w.pj.post(try) })
	}
	w.pj.post(try)
}

// permTitle: "example.com wants to use your camera and microphone".
func permTitle(origin string, names []string) string {
	site := origin
	if u, err := url.Parse(origin); err == nil && u.Host != "" {
		site = strings.TrimPrefix(u.Host, "www.")
	}
	if len(names) == 1 && names[0] == "notifications" {
		return site + " wants to show notifications"
	}
	if len(names) == 1 && names[0] == "clipboard-read" {
		return site + " wants to see what you've copied"
	}
	return site + " wants to use your " + strings.Join(names, " and ")
}

// pageClipboard is the clipboard, for the pages the person lets read it.
func (pj *jumper) pageClipboard() web.ClipboardReader {
	if pj.app == nil {
		return nil // (in tests)
	}
	return pj.app
}
