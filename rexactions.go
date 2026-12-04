package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/rex"
	"github.com/undefinedopcode/zeropoint/desktop"
)

// Rex actions, as PuddleJumper has them (rexactions.cpp, rexprompt.cpp):
//
//   - The palette and Servers › Rex Actions list the server's actions
//     beside the app's, with their keys from the keymap; running one sends
//     client.action (origin palette or menu), and what it gives back shows
//     in the status bar.
//   - The server can ask the app to run one of its actions
//     (client_perform_requested: another client's client.perform, or a
//     script's rex.perform), answered with client.reply; what an action
//     queued with rex.client.queue is done here, in order; and an action
//     can ask a question (client_prompt_requested), shown as a palette,
//     one at a time.
//   - The app's client actions take arguments: client.notify,
//     client.clipboard.set, client.url.open, client.block.reveal,
//     client.tab.goto, client.workspace.switch, client.colorscheme.set,
//     client.profile.apply and client.screenshot.save. What each does says
//     where it came from (the pane's tab, else the session), so a script
//     can't pass for something else.

// argsSchema is a JSON schema for an action's arguments.
func argsSchema(props map[string]string, required ...string) rex.Object {
	ps := rex.Object{}
	for k, t := range props {
		ps[k] = rex.Object{"type": t}
	}
	o := rex.Object{"type": "object", "properties": ps}
	if len(required) > 0 {
		r := make([]any, len(required))
		for i, x := range required {
			r[i] = x
		}
		o["required"] = r
	}
	return o
}

// clientActions take arguments, so they're for bindings and scripts.
var clientActions = []appAction{
	{"client.tab.goto", "", "Go to Tab", "Tab", "The tab at index (1 is the first, -1 the last)",
		argsSchema(map[string]string{"index": "integer"}, "index")},
	{"client.workspace.switch", "", "Switch to Workspace", "Workspace", "The workspace called name, or at index (1 is the first)",
		argsSchema(map[string]string{"name": "string", "index": "integer"})},
	{"client.block.reveal", "", "Reveal a Block", "Workspace",
		"Shows a Rex session's block (or window_id's window, or the session's active one): its workspace and tab come to the front, and the pane gets focus",
		argsSchema(map[string]string{"session_id": "string", "block_id": "string", "window_id": "string"}, "session_id")},
	{"client.notify", "", "Show a Notification", "App", "A desktop notification: title, and body if given, naming the tab it came from",
		argsSchema(map[string]string{"title": "string", "body": "string"}, "title")},
	{"client.clipboard.set", "", "Copy to the Clipboard", "Edit", "Puts text on this computer's clipboard",
		argsSchema(map[string]string{"text": "string"}, "text")},
	{"client.url.open", "", "Open a Link Here", "Tab",
		"Opens url (http, https or mailto) in this computer's browser or mail app. A file:// url is a file on the server: opened here only if the server is this computer's",
		argsSchema(map[string]string{"url": "string"}, "url")},
	{"client.colorscheme.set", "", "Set the Colour Scheme", "View",
		"Gives the terminal it came from (else the current one) the colour scheme called name, over its profile's, until set again; no name goes back to the profile's. tab true does every terminal in its tab",
		argsSchema(map[string]string{"name": "string", "tab": "boolean"})},
	{"client.profile.apply", "", "Apply a Profile", "View",
		"Gives the terminal it came from (else the current one) the profile called name: its colours and font now. Clears a colour scheme set by client.colorscheme.set. tab true does every terminal in its tab; tmux's follow their session and are skipped",
		argsSchema(map[string]string{"name": "string", "tab": "boolean"}, "name")},
	{"client.file.upload", "", "Copy Files to the Server", "Files",
		"Asks for files on this computer and copies them to the server: into to (relative paths start at the terminal's directory), else the terminal's directory. Done once asked; the copy shows its own progress",
		argsSchema(map[string]string{"to": "string"})},
	{"client.file.download", "", "Copy Files from the Server", "Files",
		"Copies path on the server (a file or folder; * and ? match names; relative paths start at the terminal's directory) into Downloads, never over a file there; ask true asks for the folder instead. Done once started",
		argsSchema(map[string]string{"path": "string", "ask": "boolean"}, "path")},
	{"client.screenshot.save", "", "Save a Screenshot", "Pane",
		"Saves a picture of the terminal it came from (else the current one), or of its whole tab with tab true, in the Pictures folder on this computer: as name (a file name, .png or .jpg, no folders), else puddle-jumper-<date and time>.png. Never over a file",
		argsSchema(map[string]string{"name": "string", "tab": "boolean"})},
}

// source is where an action came from, for what it says: the pane's tab,
// else the session.
func (pj *jumper) source(p *pane, from *rexSession) string {
	if p != nil {
		if _, t, _ := pj.paneOf(p.id); t != nil {
			return "“" + tabTitle(t) + "”"
		}
	}
	if from != nil {
		return "Rex " + from.label
	}
	return "Rex"
}

// clientAction runs one of the client actions with arguments; ok is false
// for another action.
func (pj *jumper) clientAction(name string, args map[string]any, p *pane, from *rexSession) (ok bool, err error) {
	str := func(k string) string { s, _ := args[k].(string); return strings.TrimSpace(s) }
	target := func() *pane {
		if p != nil {
			return p
		}
		return pj.focused()
	}
	switch name {
	case "client.notify":
		return true, pj.scriptNotify(str("title"), str("body"), p, from)
	case "client.clipboard.set":
		text, _ := args["text"].(string)
		if text == "" {
			return true, errors.New("client.clipboard.set needs text")
		}
		const max = 512 * 1024
		if n := len([]rune(text)); n > max {
			return true, fmt.Errorf("too much text for the clipboard: %d characters, at most %d", n, max)
		}
		pj.setClipboard(text)
		// Said, always: what's pasted next is no longer what was copied.
		pj.showStatus(fmt.Sprintf("Copied to the clipboard by %s: %d characters", pj.source(p, from), len([]rune(text))), 8*time.Second)
		return true, nil
	case "client.url.open":
		return true, pj.openURLHere(str("url"), from, pj.source(p, from))
	case "client.tab.goto":
		w := pj.space()
		f, isNum := args["index"].(float64)
		i := int(f)
		if !isNum || i == 0 || float64(i) != f {
			return true, errors.New("client.tab.goto needs an index (1 is the first tab, -1 the last)")
		}
		n := len(w.tabs)
		at := i - 1
		if i < 0 {
			at = n + i
		}
		if at < 0 || at >= n {
			return true, fmt.Errorf("there is no tab %d (this workspace has %d)", i, n)
		}
		pj.show(at)
		return true, nil
	case "client.workspace.switch":
		found := -1
		if want, isStr := args["name"].(string); isStr {
			for pass := 0; pass < 2 && found < 0; pass++ {
				for i, w := range pj.spaces {
					if w.name == strings.TrimSpace(want) || (pass == 1 && strings.EqualFold(w.name, strings.TrimSpace(want))) {
						found = i
						break
					}
				}
			}
			if found < 0 {
				return true, fmt.Errorf("there is no workspace “%s”", want)
			}
		} else if f, isNum := args["index"].(float64); isNum {
			i := int(f)
			if float64(i) != f || i < 1 || i > len(pj.spaces) {
				return true, fmt.Errorf("there is no workspace %v (there are %d)", f, len(pj.spaces))
			}
			found = i - 1
		} else {
			return true, errors.New("client.workspace.switch needs a name or an index")
		}
		if found != pj.cur {
			pj.switchTo(found)
		}
		return true, nil
	case "client.block.reveal":
		return true, pj.revealBlock(str("session_id"), str("block_id"), str("window_id"), from)
	case "client.tab.rename":
		v, has := args["title"]
		if !has {
			return false, nil // the dialog
		}
		title, isStr := v.(string)
		if !isStr {
			return true, errors.New("client.tab.rename's title is text")
		}
		t := pj.current()
		if p != nil {
			if _, tb, _ := pj.paneOf(p.id); tb != nil {
				t = tb
			}
		}
		if t != nil {
			pj.renameTab(t, title)
		}
		return true, nil
	case "client.colorscheme.set", "client.profile.apply":
		tp := target()
		if tp == nil {
			return true, fmt.Errorf("%s: no terminal to change", name)
		}
		panes := []*pane{tp}
		if tab, _ := args["tab"].(bool); tab {
			if _, t, _ := pj.paneOf(tp.id); t != nil {
				panes = t.root.leaves()
			}
		}
		want := str("name")
		if name == "client.colorscheme.set" {
			found := ""
			if want != "" {
				found = pickName(schemeNames(), want)
				if found == "" {
					return true, fmt.Errorf("no colour scheme is called “%s”", want)
				}
			}
			for _, q := range panes {
				q.schemeOver = found
			}
			return true, nil
		}
		var names []string
		for _, pr := range pj.settings.Profiles {
			names = append(names, pr.Name)
		}
		found := pickName(names, want)
		if found == "" {
			return true, fmt.Errorf("no profile is called “%s”", want)
		}
		changed := 0
		for _, q := range panes {
			if q.inTmux {
				continue // tmux's follow their session
			}
			for _, pr := range pj.settings.Profiles {
				if pr.Name == found {
					q.profile, q.schemeOver = pr.ID, ""
				}
			}
			changed++
		}
		if changed == 0 {
			return true, fmt.Errorf("%s: a tmux terminal follows its session, not a profile", name)
		}
		return true, nil
	case "client.file.upload", "client.file.download":
		return true, pj.fileAction(name, args, p, from)
	case "client.screenshot.save":
		tp := target()
		if tp == nil {
			return true, fmt.Errorf("%s: no terminal to take", name)
		}
		tab, _ := args["tab"].(bool)
		return true, pj.screenshotSave(tp, str("name"), tab, pj.source(p, from))
	}
	return false, nil
}

// pickName is want among names, by its own spelling, else ignoring case.
func pickName(names []string, want string) string {
	for _, n := range names {
		if n == want {
			return n
		}
	}
	for _, n := range names {
		if strings.EqualFold(n, want) {
			return n
		}
	}
	return ""
}

// scriptNotify is client.notify: at most one a second from a tab, naming
// it; a click shows the tab.
func (pj *jumper) scriptNotify(title, body string, p *pane, from *rexSession) error {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		return errors.New("client.notify needs a title")
	}
	key, tabID := "", ""
	if p != nil {
		if _, t, _ := pj.paneOf(p.id); t != nil {
			key, tabID = t.id, t.id
		}
	}
	if key == "" && from != nil {
		key = "rex:" + from.id
	}
	if pj.scriptNotified == nil {
		pj.scriptNotified = map[string]time.Time{}
	}
	if time.Since(pj.scriptNotified[key]) < time.Second {
		return errors.New("too many notifications: one a second")
	}
	pj.scriptNotified[key] = time.Now()
	if r := []rune(title); len(r) > 200 {
		title = string(r[:200])
	}
	if r := []rune(body); len(r) > 2000 {
		body = string(r[:2000])
	}
	if pj.winFocused && pj.toastsOn() {
		pj.addNote(noteToast{tab: tabID, title: title + " — " + pj.source(p, from), body: body, timeout: 8 * time.Second})
		return nil
	}
	note := desktop.Notification{App: "PuddleJumper", Icon: "utilities-terminal",
		Title: title + " — " + pj.source(p, from), Body: escapeMarkup(body), DesktopEntry: "puddle-jumper",
		Actions: []desktop.Action{{ID: "default", Label: "Show"}}}
	if pj.notify != nil {
		pj.notify(note)
		return nil
	}
	if pj.win != nil {
		pj.watchNotifications()
	}
	go func() {
		nid, err := desktop.Notify(note)
		if err != nil {
			log.Printf("puddle-jumper: notifying: %v", err)
			return
		}
		if tabID != "" {
			pj.post(func() {
				if pj.scriptNotes == nil {
					pj.scriptNotes = map[uint32]string{}
				}
				pj.scriptNotes[nid] = tabID
			})
		}
	}()
	return nil
}

// isLocal reports whether the session's server is this computer's.
func (s *rexSession) isLocal() bool {
	ep, err := rex.ParseAddress(s.addr)
	if err != nil {
		return false
	}
	if ep.Socket != "" {
		return true
	}
	h := ep.SSH.Host
	if !ep.IsSSH() {
		u, err := url.Parse(ep.URL)
		if err != nil {
			return false
		}
		h = u.Hostname()
	}
	ip := net.ParseIP(h)
	return h == "localhost" || (ip != nil && ip.IsLoopback())
}

// openURLHere is client.url.open: a link from a Rex server opened on this
// computer. Only links a browser or mail app takes: a server can't start
// programs here through a scheme of theirs.
func (pj *jumper) openURLHere(input string, from *rexSession, where string) error {
	u, err := url.Parse(input)
	scheme := ""
	if err == nil {
		scheme = strings.ToLower(u.Scheme)
	}
	if input == "" || err != nil || scheme == "" {
		return fmt.Errorf("client.url.open needs a URL, such as https://example.com, not “%s”", clip(input, 200))
	}
	here := from == nil || from.isLocal()
	open := pj.browser
	if open == nil {
		open = openBrowser
	}
	if scheme == "file" {
		if u.Path == "" || (u.Host != "" && u.Host != "localhost") {
			return fmt.Errorf("client.url.open needs a file:// URL with a path, not “%s”", clip(input, 200))
		}
		if !here {
			return pj.downloadAndOpen(from, u.Path)
		}
		if st, err := os.Stat(u.Path); err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("%s isn't a file", u.Path)
		}
		if err := open((&url.URL{Scheme: "file", Path: u.Path}).String()); err != nil {
			return fmt.Errorf("this computer has no app to open %s", u.Path)
		}
		pj.showStatus("Opened "+u.Path+" for "+where, 8*time.Second)
		return nil
	}
	if scheme != "http" && scheme != "https" && scheme != "mailto" {
		return fmt.Errorf("client.url.open opens http, https, mailto and file links, not %s:", scheme)
	}
	// localhost on the server isn't localhost here; opening it would reach
	// this computer.
	if h := strings.ToLower(u.Hostname()); !here && scheme != "mailto" {
		ip := net.ParseIP(h)
		if h == "localhost" || strings.HasSuffix(h, ".localhost") || (ip != nil && ip.IsLoopback()) {
			return fmt.Errorf("%s is on the server's own localhost, which PuddleJumper can't reach from here", clip(input, 200))
		}
	}
	if err := open(u.String()); err != nil {
		return fmt.Errorf("this computer has no app to open %s", clip(input, 200))
	}
	pj.showStatus("Opened "+clip(input, 200)+" for "+where, 8*time.Second)
	return nil
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// revealBlock is client.block.reveal: a session's block (or window) to
// the front.
func (pj *jumper) revealBlock(sessionID, blockID, windowID string, from *rexSession) error {
	if sessionID == "" {
		return errors.New("client.block.reveal needs a session_id")
	}
	// The session as opened here, from the caller's server if it's open
	// from more than one (ids are only the server's own).
	var s *rexSession
	for _, x := range pj.rex {
		if x.id == sessionID && !x.ended && (s == nil || (from != nil && x.addr == from.addr)) {
			s = x
		}
	}
	if s == nil {
		return fmt.Errorf("session %s isn't open in any workspace here", sessionID)
	}
	var t *tab
	var p *pane
	if blockID != "" {
		if p = s.panes[blockID]; p != nil {
			_, t, _ = pj.paneOf(p.id)
		}
		if t == nil {
			return fmt.Errorf("block %s isn't shown in session “%s” here", blockID, s.label)
		}
	} else {
		if windowID == "" {
			windowID = s.active
		}
		if rw := s.windows[windowID]; rw != nil {
			t = rw.tab
		}
		if t == nil {
			if windowID == "" {
				return fmt.Errorf("session “%s” has no windows here", s.label)
			}
			return fmt.Errorf("window %s isn't shown in session “%s” here", windowID, s.label)
		}
	}
	pj.goToTab(t.id)
	if p != nil {
		pj.focus(t, p)
	}
	return nil
}

// screenshotSave is client.screenshot.save: a picture of a pane (or its
// tab) in Pictures, as name or a dated one, never over a file.
func (pj *jumper) screenshotSave(p *pane, name string, tab bool, where string) error {
	const action = "client.screenshot.save"
	jpg := false
	if name != "" {
		if strings.ContainsAny(name, "/\\\x00") || strings.HasPrefix(name, ".") || len(name) > 200 {
			return fmt.Errorf("%s: name is a file name, with no folders", action)
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case "":
			name += ".png"
		case ".png":
		case ".jpg", ".jpeg":
			jpg = true
		default:
			return fmt.Errorf("%s: a .png or .jpg name", action)
		}
	}
	dir := picturesDir()
	if name == "" {
		stem := "puddle-jumper-" + time.Now().Format("20060102-150405")
		name = stem + ".png"
		for n := 2; fileExists(filepath.Join(dir, name)); n++ {
			name = stem + "-" + strconv.Itoa(n) + ".png"
		}
	}
	path := filepath.Join(dir, name)
	if fileExists(path) {
		return fmt.Errorf("%s: %s is already there", action, path)
	}
	id := p.id
	if tab {
		if _, t, _ := pj.paneOf(p.id); t != nil {
			id = t.id + ".body"
		}
	}
	pj.shotSaves = append(pj.shotSaves, shotSave{id: id, path: path, jpg: jpg, where: where})
	if pj.win != nil {
		pj.win.Capture(id)
	}
	return nil
}

// shotSave is a screenshot on its way to a file.
type shotSave struct {
	id, path, where string
	jpg             bool
}

// savedShot writes a captured screenshot; it reports whether the capture
// was one.
func (pj *jumper) savedShot(e zp.Captured) bool {
	for i, s := range pj.shotSaves {
		if s.id != e.ID {
			continue
		}
		pj.shotSaves = append(pj.shotSaves[:i], pj.shotSaves[i+1:]...)
		if e.Image == nil || e.Image.Rect.Empty() {
			pj.showStatus("client.screenshot.save: the terminal isn't showing anything to take", 8*time.Second)
			return true
		}
		if err := writeImage(s.path, e.Image, s.jpg); err != nil {
			pj.showStatus("client.screenshot.save: "+err.Error(), 8*time.Second)
			return true
		}
		pj.showStatus("Screenshot saved to "+s.path+" by "+s.where, 8*time.Second)
		return true
	}
	return false
}

// writeImage writes an image to a new file (never over one).
func writeImage(path string, img image.Image, jpg bool) error {
	var b bytes.Buffer
	var err error
	if jpg {
		err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 92})
	} else {
		err = png.Encode(&b, img)
	}
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s is already there", path)
		}
		return err
	}
	if _, err := f.Write(b.Bytes()); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

func fileExists(path string) bool { _, err := os.Lstat(path); return err == nil }

// picturesDir is the Pictures folder (made if need be), else home.
func picturesDir() string {
	home, _ := os.UserHomeDir()
	dir := os.Getenv("XDG_PICTURES_DIR")
	if dir == "" {
		dir = filepath.Join(home, "Pictures")
	}
	if os.MkdirAll(dir, 0o755) != nil {
		return home
	}
	return dir
}

// ----------------------------------------------------- palette and menu --

// rexPalEntries are the server's actions for the palette, for the current
// pane's session.
func (pj *jumper) rexPalEntries() []palEntry {
	t := pj.current()
	s := rexOf(t)
	if s == nil || !s.keymap.loaded {
		return nil
	}
	p := t.focus
	var es []palEntry
	for _, a := range s.peopleActions() {
		cat := a.category
		if cat == "" {
			cat = "Actions"
		}
		es = append(es, palEntry{key: "rexact." + a.name, title: a.title, category: cat,
			keywords: a.keywords + " " + a.description, keys: keyDisplay(s.keymap.keysFor(a.name)),
			run: func() { s.runAction(a.name, nil, p, "palette") }})
	}
	return es
}

// peopleActions are the actions a person runs: the configured ones, and a
// block's titled ones, not its API methods.
func (s *rexSession) peopleActions() []rexAction {
	var out []rexAction
	for _, a := range s.keymap.actions {
		if a.titled || a.kind != "block" {
			out = append(out, a)
		}
	}
	return out
}

// rexActionsMenu is Servers › Rex Actions, by category.
func (pj *jumper) rexActionsMenu(item func(id, label string, run func()) zp.MenuBarItem) []zp.MenuBarItem {
	t := pj.current()
	s := rexOf(t)
	if s == nil || !s.keymap.loaded {
		return nil
	}
	p := t.focus
	cats := map[string][]zp.MenuBarItem{}
	for _, a := range s.peopleActions() {
		cat := a.category
		if cat == "" {
			cat = "Actions"
		}
		cats[cat] = append(cats[cat], item("rexact."+a.name, amp(a.title), func() { s.runAction(a.name, nil, p, "menu") }))
	}
	if len(cats) == 0 {
		return nil
	}
	names := make([]string, 0, len(cats))
	for c := range cats {
		names = append(names, c)
	}
	sort.Strings(names)
	m := zp.MenuBarItem{Label: "Rex &Actions"}
	if len(names) == 1 {
		m.Items = cats[names[0]]
	} else {
		for _, c := range names {
			m.Items = append(m.Items, zp.MenuBarItem{Label: amp(c), Items: cats[c]})
		}
	}
	return []zp.MenuBarItem{{Separator: true}, m}
}

// ------------------------------------------------------- server calls --

// performRequested is client_perform_requested: the server asks this app
// to run one of its actions, answered with client.reply.
func (s *rexSession) performRequested(call, action string, args map[string]any, block string) {
	var p *pane
	if block != "" {
		p = s.panes[block]
	}
	if err := s.pj.performAction(action, args, p, s); err != nil {
		s.replyCall(call, nil, rex.Object{"code": "not_supported", "message": err.Error()})
		return
	}
	s.replyCall(call, nil, nil)
}

// replyCall answers a call from the server (client.reply): result, or
// error if given.
func (s *rexSession) replyCall(call string, result any, errObj rex.Object) {
	c := s.conn
	if c == nil {
		return
	}
	req := rex.Object{"call_id": call}
	if errObj != nil {
		req["error"] = errObj
	} else {
		req["result"] = result
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		c.Call(ctx, "client.reply", req) // not_found: no one waits any more
	}()
}

// ------------------------------------------------------------- prompts --

// rexPrompt is a question from an action, shown as a palette: input (a
// line of text) or pick (from items, one, or several with multiple; with
// allow_other, typed text will do).
type rexPrompt struct {
	s          *rexSession
	call       string
	title      string
	pick       bool
	multiple   bool
	allowOther bool
	confirm    string
	query      string
	selected   string
	items      []promptItem
	local      func(rex.Object) // the app's own question: its answer (s and call unset)
	// The app's own questions also have these.
	note        string // what to type, under the title
	placeholder string
	cancelled   func() // Esc, or a click outside
	forTab      *tab   // a question about a tab: gone when it closes
}

type promptItem struct {
	id, title, subtitle, detail, icon string
	ticked                            bool
}

// promptIcons are Rex's icon names, drawn with the app's.
var promptIcons = map[string]string{"document": "file-text", "folder": "folder", "branch": "git-branch",
	"terminal": "square-terminal", "code": "code-xml", "server": "server", "database": "database",
	"package": "package", "globe": "globe", "link": "link", "person": "user", "tag": "tag", "clock": "clock",
	"star": "star", "gear": "settings", "plus": "plus"}

// promptRequested shows a prompt, if none is up and it's one the app can
// show.
func (s *rexSession) promptRequested(call string, pr map[string]any) {
	pj := s.pj
	str := func(k string) string { v, _ := pr[k].(string); return v }
	kind := str("kind")
	if str("title") == "" || (kind != "input" && kind != "pick") {
		s.replyCall(call, nil, rex.Object{"code": "not_supported", "message": "PuddleJumper can't show this prompt"})
		return
	}
	if pj.prompt != nil {
		s.replyCall(call, nil, rex.Object{"code": "not_supported", "message": "PuddleJumper shows one prompt at a time"})
		return
	}
	p := &rexPrompt{s: s, call: call, title: str("title"), pick: kind == "pick", confirm: str("confirm"), query: str("value")}
	p.multiple = p.pick && pr["multiple"] == true
	p.allowOther = p.pick && !p.multiple && pr["allow_other"] == true
	for _, v := range list(pr["items"]) {
		var it promptItem
		switch x := v.(type) {
		case string:
			it.id, it.title = x, x
		case map[string]any:
			it.id = fmt.Sprint(x["id"])
			if x["id"] == nil {
				it.id = ""
			}
			it.title, _ = x["title"].(string)
			if it.title == "" {
				it.title = it.id
			}
			it.subtitle, _ = x["subtitle"].(string)
			it.detail, _ = x["detail"].(string)
			icon, _ := x["icon"].(string)
			it.icon = promptIcons[icon]
			it.ticked = p.multiple && x["selected"] == true
		default:
			continue
		}
		p.items = append(p.items, it)
	}
	pj.prompt = p
}

// promptEnded: the server took the prompt back (answered elsewhere, or
// timed out).
func (s *rexSession) promptEnded(call string) {
	if p := s.pj.prompt; p != nil && p.s == s && p.call == call {
		s.pj.prompt = nil
		s.pj.refocus()
	}
}

// answer closes the prompt with this answer.
func (pj *jumper) answerPrompt(answer rex.Object) {
	p := pj.prompt
	pj.prompt = nil
	pj.refocus()
	switch {
	case p == nil:
	case p.local != nil: // the app's own question
		if answer["cancelled"] != true {
			p.local(answer)
		} else if p.cancelled != nil {
			p.cancelled()
		}
	default:
		p.s.replyCall(p.call, answer, nil)
	}
}

// matching are the items the query matches, as indexes.
func (p *rexPrompt) matching() []int {
	words := strings.Fields(strings.ToLower(p.query))
	var out []int
	for i, it := range p.items {
		hay := strings.ToLower(it.title + " " + it.subtitle + " " + it.id + " " + it.detail)
		ok := true
		for _, w := range words {
			ok = ok && strings.Contains(hay, w)
		}
		if ok {
			out = append(out, i)
		}
	}
	return out
}

func (pj *jumper) promptView() *zp.El {
	p := pj.prompt
	if p == nil {
		return zp.Palette(pj.theme, "rexprompt", false, zp.PaletteSpec{})
	}
	spec := zp.PaletteSpec{Title: p.title, Note: p.note, Query: p.query, Selected: p.selected, Placeholder: p.placeholder}
	use := func() zp.PaletteItem {
		it := zp.PaletteItem{Key: "use", Label: "Use “" + p.query + "”"}
		if !p.pick && p.confirm != "" {
			it.Label, it.Detail = p.confirm, p.query
		}
		return it
	}
	switch {
	case !p.pick:
		spec.Items = []zp.PaletteItem{use()}
		spec.Footer = "↵ Submit    Esc Cancel"
	default:
		if spec.Placeholder == "" {
			spec.Placeholder = "Filter"
		}
		for _, i := range p.matching() {
			it := p.items[i]
			pi := zp.PaletteItem{Key: "item." + strconv.Itoa(i), Label: it.title, Detail: it.subtitle, Hint: it.detail,
				Checkable: p.multiple, Checked: it.ticked}
			if it.icon != "" {
				pi.Icon = lucide(it.icon)
			}
			spec.Items = append(spec.Items, pi)
		}
		if p.allowOther && strings.TrimSpace(p.query) != "" {
			spec.Items = append(spec.Items, use())
		}
		spec.Empty = "No matches"
		if len(p.items) == 0 {
			spec.Empty = "Nothing to choose from"
		}
		if p.multiple {
			done := p.confirm
			if done == "" {
				done = "Done"
			}
			spec.Footer = "↑↓ Move    ↵ Tick    Ctrl+↵ " + done + "    Esc Cancel"
		} else {
			spec.Footer = "↑↓ Move    ↵ Choose    Esc Cancel"
		}
	}
	if len(spec.Items) > 0 && !hasItem(spec.Items, spec.Selected) {
		spec.Selected = spec.Items[0].Key
	}
	return zp.Palette(pj.theme, "rexprompt", true, spec)
}

// promptEvent handles the prompt's events.
func (pj *jumper) promptEvent(ev zp.Event) bool {
	p := pj.prompt
	if p == nil {
		return false
	}
	activate := func(key string) {
		if key == "" {
			key = p.selectedKey()
		}
		switch {
		case !p.pick, key == "use":
			pj.answerPrompt(rex.Object{"text": p.query})
		case strings.HasPrefix(key, "item."):
			i, _ := strconv.Atoi(strings.TrimPrefix(key, "item."))
			if i < 0 || i >= len(p.items) {
				return
			}
			if p.multiple {
				p.items[i].ticked = !p.items[i].ticked
				p.selected = key
				return
			}
			pj.answerPrompt(rex.Object{"ids": []any{p.items[i].id}})
		}
	}
	switch e := ev.(type) {
	case zp.TextChanged:
		if e.ID != "rexprompt.query" {
			return false
		}
		p.query, p.selected = e.Text, ""
	case zp.Selected:
		if e.ID != "rexprompt" {
			return false
		}
		p.selected = e.Value
	case zp.Activated:
		if e.ID != "rexprompt" {
			return false
		}
		activate(e.Value)
	case zp.Submit:
		if e.ID != "rexprompt.query" {
			return false
		}
		if p.multiple {
			ids := []any{} // in the items' order
			for _, it := range p.items {
				if it.ticked {
					ids = append(ids, it.id)
				}
			}
			pj.answerPrompt(rex.Object{"ids": ids})
			return true
		}
		activate(p.selected)
	case zp.Click:
		if e.ID != "rexprompt" {
			return false
		}
		pj.answerPrompt(rex.Object{"cancelled": true})
	default:
		return false
	}
	return true
}

// selectedKey is the selected row's key, or the first row's.
func (p *rexPrompt) selectedKey() string {
	if p.selected != "" {
		return p.selected
	}
	if !p.pick {
		return "use"
	}
	if m := p.matching(); len(m) > 0 {
		return "item." + strconv.Itoa(m[0])
	}
	if p.allowOther && strings.TrimSpace(p.query) != "" {
		return "use"
	}
	return ""
}
