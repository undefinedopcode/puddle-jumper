package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Rex keymaps, as PuddleJumper has them (rexactions.cpp): the app's
// actions carry Rex names ("client.tab.new", "pane.split.right"), and a
// Rex session sends them, with their shortcuts as default bindings, in
// client.keymap. The server merges in its init.lua and the client's
// scripts, and answers with the keymap for that session's panes. There,
// keys go by it: a binding to one of the app's actions runs it here, one
// to the server's (a Lua action, a block's) runs there with client.action,
// and a binding to client.key.forward (a key handler in the client's
// scripts) sends the key with client.key. A key the app would take but
// the keymap doesn't bind (init.lua unbound it) goes to the terminal.
// Until a keymap comes, and in other tabs, the app's shortcuts work as
// ever.
//
// The scripts file (Settings › Terminal › Rex) is sent with
// client.set_script on attaching, when the setting changes, and with
// Resend Rex Scripts.

const cmdResendScripts = "resend-rex-scripts"

// appAction is one of the app's actions under its Rex name.
type appAction struct {
	name, cmd, title, category string
	description                string
	args                       rex.Object // its arguments' JSON schema
}

var appActions = []appAction{
	{"client.tab.new", cmdNewTab, "New Tab", "Tab", "", nil},
	{"client.tab.close", cmdCloseTab, "Close Tab", "Tab", "", nil},
	{"client.tab.rename", "", "Rename Tab…", "Tab", "", nil},
	{"client.tab.next", cmdNextTab, "Next Tab", "Tab", "", nil},
	{"client.tab.previous", cmdPrevTab, "Previous Tab", "Tab", "", nil},
	{"client.settings", cmdSettings, "Settings…", "App", "", nil},
	{"client.quit", cmdQuit, "Quit", "App", "", nil},
	{"pane.copy", "", "Copy", "Pane", "", nil},
	{"pane.paste", "", "Paste", "Pane", "", nil},
	{"client.find.open", cmdFind, "Find…", "Find", "", nil},
	{"client.quickview.open", cmdQuickView, "Quick View", "Pane", "Show the file paths the terminal shows", nil},
	{"client.screenshot.region", cmdShotRegion, "Screenshot Region…", "Pane", "", nil},
	{"client.screenshot.pane", cmdShotTerm, "Screenshot Terminal", "Pane", "", nil},
	{"client.workspace.next", cmdNextSpace, "Next Workspace", "Workspace", "", nil},
	{"client.workspace.previous", cmdPrevSpace, "Previous Workspace", "Workspace", "", nil},
	{"client.palette.toggle", cmdPalette, "Command Palette", "App", "", nil},
	{"client.scripts.resend", cmdResendScripts, "Resend Rex Scripts", "Rex", "", nil},
	{"client.font.increase", cmdZoomIn, "Zoom In", "View", "", nil},
	{"client.font.decrease", cmdZoomOut, "Zoom Out", "View", "", nil},
	{"client.font.reset", cmdZoomReset, "Reset Zoom", "View", "", nil},
	{"pane.split.right", cmdSplitRight, "Split Right", "Pane", "", nil},
	{"pane.split.down", cmdSplitDown, "Split Down", "Pane", "", nil},
	{"pane.close", cmdClosePane, "Close Pane", "Pane", "", nil},
	{"session.undo_close", cmdUndoClose, "Undo Close", "Pane", "", nil},
	{"pane.float", cmdFloatPane, "Float Pane", "Pane", "", nil},
	{"pane.zoom", cmdZoomPane, "Zoom Pane", "Pane", "", nil},
	{"pane.swap_next", cmdSwapPane, "Swap with Next Pane", "Pane", "", nil},
	{"pane.focus_next", cmdNextPane, "Next Pane", "Pane", "", nil},
	{"pane.focus_previous", cmdPrevPane, "Previous Pane", "Pane", "", nil},
	{"pane.focus_left", cmdPaneLeft, "Pane to the Left", "Pane", "", nil},
	{"pane.focus_right", cmdPaneRight, "Pane to the Right", "Pane", "", nil},
	{"pane.focus_up", cmdPaneUp, "Pane Above", "Pane", "", nil},
	{"pane.focus_down", cmdPaneDown, "Pane Below", "Pane", "", nil},
	{"client.sidebar.toggle", cmdToggleSidebar, "Toggle Sidebar", "View", "", nil},
}

// modeActions enter and leave keymap modes, by binding them.
var modeActions = []appAction{
	{"client.mode.enter", "", "Enter Mode", "Keys", "", nil},
	{"client.mode.exit", "", "Exit Mode", "Keys", "", nil},
	{"client.mode.exit_all", "", "Exit All Modes", "Keys", "", nil},
}

func appActionNamed(name string) *appAction {
	for _, l := range [][]appAction{appActions, modeActions, clientActions} {
		for i := range l {
			if l[i].name == name {
				return &l[i]
			}
		}
	}
	return nil
}

// keymapRequest is client.keymap's request: the app's actions, its own
// shortcuts as the default bindings, and those set here (keys) over the
// rest.
func keymapRequest(keys map[string]KeyBinding) rex.Object {
	var actions, bindings []any
	for _, a := range append(append(append([]appAction{}, appActions...), modeActions...), clientActions...) {
		ac := rex.Object{"name": a.name, "kind": "client", "title": a.title, "category": a.category}
		if a.description != "" {
			ac["description"] = a.description
		}
		if a.args != nil {
			ac["args"] = a.args
		}
		if a.name == "client.mode.enter" {
			ac["args"] = rex.Object{"type": "object", "properties": rex.Object{"mode": rex.Object{"type": "string"}},
				"required": []any{"mode"}}
		}
		if a.name == "client.tab.rename" {
			ac["args"] = rex.Object{"type": "object", "properties": rex.Object{"title": rex.Object{"type": "string"}}}
		}
		actions = append(actions, ac)
		for _, s := range builtinShortcuts() {
			if a.cmd != "" && s.ID == a.cmd {
				if k := spell(s); k != "" {
					bindings = append(bindings, rex.Object{"keys": []any{k}, "action": a.name})
				}
			}
		}
	}
	bindings = append(bindings,
		rex.Object{"keys": []any{"ctrl+shift+c"}, "action": "pane.copy"},
		rex.Object{"keys": []any{"ctrl+shift+v"}, "action": "pane.paste"})
	req := rex.Object{"actions": actions,
		"defaults": []any{rex.Object{"name": "puddlejumper", "bindings": bindings}}}
	if len(keys) > 0 {
		req["overrides"] = []any{userKeymapLayer(keys)}
	}
	return req
}

// fetchKeymap asks for the session's keymap (again).
func (s *rexSession) fetchKeymap() {
	c := s.conn
	if c == nil || s.ended {
		return
	}
	if s.keymapPending {
		s.keymapAgain = true // the answer coming may be from before a change
		return
	}
	s.keymapPending = true
	req := keymapRequest(s.pj.settings.Keys)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		r, err := c.Call(ctx, "client.keymap", req)
		s.pj.post(func() {
			s.keymapPending = false
			if s.keymapAgain {
				s.keymapAgain = false
				s.fetchKeymap()
				return
			}
			if err != nil {
				// An older server: no keymap, the app's shortcuts stand.
				log.Printf("puddle-jumper: Rex %s: no keymap: %v", s.label, err)
				return
			}
			s.keymap.parse(r)
			s.keymapChanged()
		})
	}()
}

// keymapChanged: a keymap came.
func (s *rexSession) keymapChanged() {
	pj := s.pj
	if d := s.keymap.diagnostics; len(d) > 0 {
		for _, x := range d {
			log.Printf("puddle-jumper: Rex %s: keymap: %s", s.label, x)
		}
		msg := "Rex keymap: " + d[0]
		if len(d) > 1 {
			msg += fmt.Sprintf(" (and %d more)", len(d)-1)
		}
		pj.showStatus(msg, 10*time.Second)
	}
	if pj.rexKeys == s {
		pj.rexTyped = nil
		if !s.keymap.hasMode(pj.rexMode) {
			pj.rexMode = ""
		}
	}
}

// --------------------------------------------------------------- keys --

// rexKey routes a key captured in a Rex pane by its session's keymap.
func (pj *jumper) rexKey(k zp.KeyPressed) {
	_, t, p := pj.paneOf(k.ID)
	s := rexOf(t)
	if s == nil || p == nil || !s.keymap.loaded {
		pj.typeKey(k)
		return
	}
	sp := spellings(k.Key, k.Unshifted, k.Mods)
	if len(sp) == 0 {
		pj.typeKey(k)
		return
	}
	if pj.rexKeys != s {
		pj.rexKeys, pj.rexTyped, pj.rexMode = s, nil, ""
	}
	typed := append(append([][]string{}, pj.rexTyped...), sp)
	res, b := s.keymap.lookup(pj.rexMode, typed, func(action string) bool {
		return strings.HasPrefix(action, "client.mode.") || action == "client.key.forward" ||
			s.keymap.action(action) != nil || appActionNamed(action) != nil
	})
	if (res == keyUnbound || res == keySwallow) && pj.rexMode != "" && len(pj.rexTyped) == 0 && k.Key == zp.KeyEscape {
		// Esc leaves a mode (an exclusive one too) unless the mode binds it.
		pj.rexMode = ""
		pj.showStatus("", 0)
		return
	}
	switch res {
	case keyRun:
		long := len(typed) > 1
		pj.rexTyped = nil
		if pj.rexMode != "" || long {
			pj.showStatus("", 0)
		}
		if b.action == "client.key.forward" {
			// The server's: its handler runs, or it types the key.
			s.forwardKey(p, keyEvent(k), b.keys[:len(b.keys)-1])
			return
		}
		pj.runRexAction(s, p, b.action, b.args, "key")
		if pj.rexMode != "" {
			pj.showStatus("Mode: "+pj.rexMode+" (Esc leaves it)", 0)
		}
	case keyPrefix:
		pj.rexTyped = typed
		var shown []string
		for _, s := range typed {
			shown = append(shown, s[0])
		}
		pj.showStatus(keyDisplay(shown)+" …", 0)
	case keySwallow:
		pj.rexTyped = nil
	default:
		switch {
		case len(pj.rexTyped) > 0:
			// A key that ends no binding: the sequence is dropped, and it.
			pj.rexTyped = nil
			pj.showStatus("", 0)
		default:
			pj.typeKey(k) // the terminal's
		}
	}
}

// typeKey passes a captured key on to its terminal.
func (pj *jumper) typeKey(k zp.KeyPressed) {
	switch {
	case pj.typeTo != nil:
		pj.typeTo(k)
	case pj.win != nil:
		pj.win.TerminalKey(k.ID, k)
	}
}

// forwardKey sends a key to the server's handler (client.key).
func (s *rexSession) forwardKey(p *pane, key map[string]any, prefix []string) {
	c := s.conn
	if c == nil || p.rexBlock == "" {
		return
	}
	args := rex.Object{"session_id": s.id, "block_id": p.rexBlock, "key": key}
	if len(prefix) > 0 {
		pre := make([]any, len(prefix))
		for i, x := range prefix {
			pre[i] = x
		}
		args["prefix"] = pre
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := c.Call(ctx, "client.key", args); err != nil {
			s.pj.post(func() { s.pj.showStatus("client.key.forward: "+rexMessage(err), 8*time.Second) })
		}
	}()
}

// rexMessage is an error as the server put it.
func rexMessage(err error) string {
	var e *rex.Error
	if errors.As(err, &e) && e.Message != "" {
		return e.Message
	}
	return err.Error()
}

// runRexAction runs a binding's action: the app's here, the server's there.
func (pj *jumper) runRexAction(s *rexSession, p *pane, name string, args map[string]any, origin string) {
	if appActionNamed(name) != nil {
		if err := pj.performAction(name, args, p, s); err != nil {
			pj.showStatus(err.Error(), 5*time.Second)
		}
		return
	}
	s.runAction(name, args, p, origin)
}

// performAction runs one of the app's actions by its Rex name, for the
// pane it came from.
func (pj *jumper) performAction(name string, args map[string]any, p *pane, from *rexSession) error {
	if ok, err := pj.clientAction(name, args, p, from); ok {
		return err
	}
	switch name {
	case "client.mode.enter":
		m, _ := args["mode"].(string)
		if m == "" {
			return errors.New("client.mode.enter needs a mode")
		}
		pj.rexMode = m
		pj.showStatus("Mode: "+m+" (Esc leaves it)", 0)
		return nil
	case "client.mode.exit", "client.mode.exit_all":
		pj.rexMode = ""
		pj.showStatus("", 0)
		return nil
	case "pane.copy", "pane.paste":
		if p == nil {
			p = pj.focused()
		}
		if p != nil && pj.win != nil {
			if name == "pane.copy" {
				pj.win.Copy(p.id)
			} else {
				pj.win.Paste(p.id)
			}
		}
		return nil
	case "client.tab.rename":
		t := pj.current()
		if p != nil {
			if _, tb, _ := pj.paneOf(p.id); tb != nil {
				t = tb
			}
		}
		if t == nil {
			return nil
		}
		if title, ok := args["title"].(string); ok {
			pj.renaming = &renameDraft{tab: t, text: title}
			pj.finishRename()
		} else {
			pj.renaming = &renameDraft{tab: t, text: t.name}
		}
		return nil
	}
	a := appActionNamed(name)
	if a == nil || a.cmd == "" {
		return fmt.Errorf("%s isn't one of PuddleJumper's actions", name)
	}
	pj.command(a.cmd)
	return nil
}

// runAction runs one of the server's actions (client.action), for a pane.
func (s *rexSession) runAction(name string, args map[string]any, p *pane, origin string) {
	c := s.conn
	if c == nil {
		s.pj.showStatus(name+": not connected", 5*time.Second)
		return
	}
	req := rex.Object{"action": name, "origin": origin, "session_id": s.id}
	if len(args) > 0 {
		req["args"] = args
	}
	block := ""
	if p != nil {
		block = p.rexBlock
	}
	if block != "" {
		req["block_id"] = block
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		r, err := c.Call(ctx, "client.action", req)
		s.pj.post(func() {
			pj := s.pj
			title := name
			if a := s.keymap.action(name); a != nil {
				title = a.title
			}
			if err != nil {
				pj.showStatus(title+": "+rexMessage(err), 8*time.Second)
				return
			}
			// What it queued with rex.client.queue is the client's to do, in
			// order (Rex performs none of it).
			for _, q := range list(r["client_actions"]) {
				qo := obj(q)
				act, _ := qo["action"].(string)
				if act == "" {
					continue
				}
				on := s.panes[block]
				if err := pj.performAction(act, obj(qo["args"]), on, s); err != nil {
					pj.showStatus(name+": "+act+": "+err.Error(), 8*time.Second)
				}
			}
			if text := resultText(r["result"]); text != "" {
				pj.showStatus(title+": "+text, 6*time.Second)
			}
		})
	}()
}

// resultText is an action's result, for the status bar ("" for nothing).
func resultText(v any) string {
	var text string
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		text = x
	case bool:
		text = strconv.FormatBool(x)
	case float64:
		text = strconv.FormatFloat(x, 'f', -1, 64)
	default:
		b, _ := json.Marshal(x)
		text = string(b)
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "{}" || text == "[]" {
		return ""
	}
	if r := []rune(text); len(r) > 200 {
		text = string(r[:200]) + "…"
	}
	return text
}

// ------------------------------------------------------------ scripts --

// sendScripts sends the scripts file (client.set_script), then asks for
// the keymap with its bindings; done hears how it went.
func (s *rexSession) sendScripts(done func(ok bool, msg string)) {
	report := func(ok bool, msg string) {
		if done != nil {
			done(ok, msg)
		}
	}
	c := s.conn
	if c == nil || !s.attached || s.ended {
		report(false, "not connected yet")
		return
	}
	path := expandHome(strings.TrimSpace(s.pj.settings.RexScripts))
	if path == "" && !s.scriptsSent {
		s.fetchKeymap()
		report(true, "")
		return
	}
	scripts := []any{}
	name := filepath.Base(path)
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			s.pj.showStatus(name+": "+err.Error(), 8*time.Second)
			s.fetchKeymap()
			report(false, err.Error())
			return
		}
		scripts = append(scripts, rex.Object{"name": name, "source": string(b)})
	}
	where := s.where()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		r, err := c.Call(ctx, "client.set_script", rex.Object{"scripts": scripts})
		s.pj.post(func() {
			s.fetchKeymap() // with the handlers' bindings
			var e *rex.Error
			switch {
			case err == nil:
				s.scriptsSent = len(scripts) > 0
				// Loaded, but the server may say what it skipped.
				var notes []string
				for _, d := range list(r["diagnostics"]) {
					do := obj(d)
					msg, _ := do["message"].(string)
					if src, _ := do["source"].(string); src != "" {
						msg = src + ": " + msg
					}
					notes = append(notes, msg)
				}
				report(true, strings.Join(notes, "; "))
			case errors.As(err, &e) && e.Code == "method_not_found":
				report(false, where+" doesn't take client scripts (no client.set_script)")
			default:
				// The scripts before (if any) stay in use.
				s.pj.showStatus(name+": "+rexMessage(err), 8*time.Second)
				report(false, rexMessage(err))
			}
		})
	}()
}

// resendScripts sends the scripts file to every Rex session.
func (pj *jumper) resendScripts() {
	path := strings.TrimSpace(pj.settings.RexScripts)
	if path == "" {
		pj.showStatus("No Rex scripts file is set (Settings › Terminal › Rex)", 6*time.Second)
		return
	}
	name := filepath.Base(path)
	var live []*rexSession
	for _, s := range pj.rex {
		if !s.ended {
			live = append(live, s)
		}
	}
	if len(live) == 0 {
		pj.showStatus("No Rex session is open to send "+name+" to", 6*time.Second)
		return
	}
	pj.showStatus("Sending "+name+"…", 0)
	pending, sent := len(live), 0
	var problems, notes []string
	for _, s := range live {
		s.sendScripts(func(ok bool, msg string) {
			if ok {
				sent++
				if msg != "" && !contains(notes, msg) {
					notes = append(notes, msg)
				}
			} else {
				problems = append(problems, msg)
			}
			if pending--; pending > 0 {
				return
			}
			sessions := func(n int) string {
				if n == 1 {
					return "1 Rex session"
				}
				return strconv.Itoa(n) + " Rex sessions"
			}
			switch {
			case len(problems) == 0 && len(notes) > 0:
				pj.showStatus("Sent "+name+" to "+sessions(sent)+", with warnings: "+notes[0], 12*time.Second)
			case len(problems) == 0:
				pj.showStatus("Sent "+name+" to "+sessions(sent), 5*time.Second)
			default:
				msg := name + " not sent: " + problems[0]
				if sent > 0 {
					msg += fmt.Sprintf(" (sent to %d other%s)", sent, map[bool]string{true: "", false: "s"}[sent == 1])
				}
				pj.showStatus(msg, 12*time.Second)
			}
		})
	}
}

// ------------------------------------------------------------- status --

// showStatus puts a message in the status bar, for d (0: until replaced);
// "" clears it.
func (pj *jumper) showStatus(text string, d time.Duration) {
	pj.statusMsg = text
	pj.statusGen++
	if text == "" || d <= 0 || pj.posts == nil {
		return
	}
	gen := pj.statusGen
	time.AfterFunc(d, func() {
		pj.post(func() {
			if pj.statusGen == gen {
				pj.statusMsg = ""
			}
		})
	})
}
