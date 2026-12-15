package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// webProtocols are the pages that handle links of URL schemes (pages
// register with navigator.registerProtocolHandler): a link to
// web+name:… or mailto: goes to the page instead. A page registering
// asks the person first; what's allowed is kept, in
// $XDG_STATE_HOME/puddle-jumper/protocol-handlers.json. Don't Allow is
// remembered for the run; Esc decides nothing.
type webProtocols struct {
	pj   *jumper
	mu   sync.Mutex
	path string
	// handlers: scheme → the page handling it
	handlers map[string]protoHandler
	refused  map[string]bool // origin + " " + scheme + " " + url
	asking   bool
}

type protoHandler struct {
	Scheme string `json:"scheme"`
	Origin string `json:"origin"`
	URL    string `json:"url"`
}

func (pj *jumper) webProtocolHandlers() *webProtocols {
	if pj.protocols == nil {
		w := &webProtocols{pj: pj, handlers: map[string]protoHandler{}, refused: map[string]bool{}}
		dir := os.Getenv("XDG_STATE_HOME")
		if !filepath.IsAbs(dir) {
			if home, err := os.UserHomeDir(); err == nil {
				dir = filepath.Join(home, ".local", "state")
			}
		}
		if dir != "" {
			w.path = filepath.Join(dir, "puddle-jumper", "protocol-handlers.json")
			w.load()
		}
		pj.protocols = w
	}
	return pj.protocols
}

func (w *webProtocols) load() {
	b, err := os.ReadFile(w.path)
	if err != nil {
		return
	}
	var f struct {
		Handlers []protoHandler `json:"handlers"`
	}
	if json.Unmarshal(b, &f) != nil {
		return
	}
	for _, h := range f.Handlers {
		if h.Scheme != "" && strings.Contains(h.URL, "%s") {
			w.handlers[h.Scheme] = h
		}
	}
}

// save writes the handlers (w.mu held).
func (w *webProtocols) save() {
	if w.path == "" {
		return
	}
	f := struct {
		Handlers []protoHandler `json:"handlers"`
	}{Handlers: []protoHandler{}}
	for _, h := range w.handlers {
		f.Handlers = append(f.Handlers, h)
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil || os.MkdirAll(filepath.Dir(w.path), 0o700) != nil {
		return
	}
	tmp := w.path + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, w.path)
	}
}

func (w *webProtocols) Handler(scheme string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.handlers[scheme].URL
}

func (w *webProtocols) Unregister(origin, scheme, handler string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if h, ok := w.handlers[scheme]; ok && h.Origin == origin && h.URL == handler {
		delete(w.handlers, scheme)
		w.save()
	}
}

// Register asks the person (on the app's goroutine), unless it's kept
// already, refused this run, or another page's asking now.
func (w *webProtocols) Register(origin, scheme, handler string) {
	key := origin + " " + scheme + " " + handler
	w.mu.Lock()
	if h := w.handlers[scheme]; h.Origin == origin && h.URL == handler || w.refused[key] || w.asking {
		w.mu.Unlock()
		return
	}
	w.asking = true
	w.mu.Unlock()
	w.pj.post(func() {
		done := func(allowed, decided bool) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.asking = false
			if allowed {
				w.handlers[scheme] = protoHandler{Scheme: scheme, Origin: origin, URL: handler}
				w.save()
			} else if decided {
				w.refused[key] = true
			}
		}
		q := question{title: protoTitle(origin, scheme), note: "Its links will open " + strings.Replace(handler, "%s", "…", 1), pick: true,
			items:     []promptItem{{id: "allow", title: "Allow"}, {id: "deny", title: "Don't Allow"}},
			selected:  "allow",
			done:      func(_, id string) { done(id == "allow", true) },
			cancelled: func() { done(false, false) }}
		if !w.pj.ask(q) {
			done(false, false) // (another question's open: the page may ask again)
		}
	})
}

// protoTitle: "example.com wants to open mailto links".
func protoTitle(origin, scheme string) string {
	site := origin
	if u, err := url.Parse(origin); err == nil && u.Host != "" {
		site = strings.TrimPrefix(u.Host, "www.")
	}
	return site + " wants to open " + scheme + " links"
}
