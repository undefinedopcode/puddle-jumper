package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/atlantis/pkg/client"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Connecting to a Rex server, as PuddleJumper's New Rex Tab: an address
// (the last one offered again), then a session picked from the server's
// (or a new one). A certificate the system doesn't trust is offered to be
// trusted by its hash. And the Servers menu: the saved servers, Connect
// to Rex Server…, and the current Rex session's Detach, Rename and End.

type rexConnect struct {
	stage     string // "address", "connecting", "pick", "untrusted" or "failed"
	addr      string
	name      string // a saved server's, for the title
	err       string
	untrusted *rex.UntrustedError
	sessions  []rexListed
	choice    string // the session picked; "" a new one
	gen       int    // the listing's, so a cancelled one's answer is dropped
	started   time.Time
	move      *tab // Move Window to Other Session: the window moved
}

type rexListed struct{ id, label string }

// newRexTab asks for a server's address (a saved one, this computer's,
// or another typed), then a session on it.
func (pj *jumper) newRexTab() {
	pj.askRexAddress(pj.settings.LastRexServer)
}

// askRexAddress asks for a Rex server's address: last, the one asked for
// last (or typed, going back), selected or typed in.
func (pj *jumper) askRexAddress(last string) {
	items := []promptItem{{id: "unix:", title: "This computer's server", subtitle: "unix:", icon: "terminal"}}
	names := map[string]string{}
	for _, sv := range pj.settings.Servers {
		if sv.Kind == "rex" && sv.Address != "" {
			items = append(items, promptItem{id: sv.Address, title: sv.displayName(), subtitle: sv.Address, detail: "saved", icon: "server"})
			names[sv.Address] = sv.displayName()
		}
	}
	q := question{title: "New Rex Tab", pick: true, allowOther: true, items: items, selected: "unix:",
		placeholder: "http://host:port, https:// for TLS, ssh://user@host, or unix:",
		note:        "A server saved, this computer's, or another's address.",
		done: func(text, id string) {
			addr := strings.TrimSpace(text + id)
			if addr != "" {
				pj.chooseRexSession(addr, names[addr])
			}
		}}
	if last != "" {
		if slices.ContainsFunc(items, func(it promptItem) bool { return it.id == last }) {
			q.selected = last
		} else {
			q.value = last
		}
	}
	pj.ask(q)
}

// chooseRexSession lists a server's sessions to pick one from. name is a
// saved server's, if it's one.
func (pj *jumper) chooseRexSession(addr, name string) {
	d := pj.rexConnect
	if d == nil {
		d = &rexConnect{}
		pj.rexConnect = d
	}
	d.gen++
	d.stage, d.addr, d.name, d.err, d.untrusted, d.choice = "connecting", addr, name, "", nil, ""
	d.started = time.Now()
	ep, err := rex.ParseAddress(addr)
	if err != nil {
		d.stage, d.err = "failed", fmt.Sprintf("“%s” is not a server address: %v", addr, err)
		return
	}
	gen, auth := d.gen, pj.rexAuthFor(addr)
	go func() {
		list, err := listRexSessions(ep, auth)
		pj.post(func() {
			if pj.rexConnect != d || d.gen != gen {
				return
			}
			var u *rex.UntrustedError
			switch {
			case errors.As(err, &u):
				d.stage, d.untrusted = "untrusted", u
			case err != nil:
				d.stage, d.err = "failed", err.Error()
			default:
				d.stage, d.sessions = "pick", list
				pj.askRexSession(d)
			}
		})
	}()
}

// listRexSessions connects and asks for the server's sessions.
func listRexSessions(ep client.Endpoint, auth rexAuth) ([]rexListed, error) {
	// Long enough for a sign-in in the browser (a certificate login).
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	c, err := auth.dial(ctx, ep)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	r, err := c.Call(ctx, "session.list", nil)
	if err != nil {
		return nil, err
	}
	var out []rexListed
	l, _ := r["sessions"].([]any)
	for _, v := range l {
		o, _ := v.(map[string]any)
		id, _ := o["session_id"].(string)
		label, _ := o["label"].(string)
		if id != "" {
			out = append(out, rexListed{id: id, label: label})
		}
	}
	return out, nil
}

// shortID is an ID's last part, to tell sessions apart.
func shortID(id string) string {
	if i := strings.LastIndexByte(id, ':'); i >= 0 {
		id = id[i+1:]
	}
	if len(id) > 8 {
		id = id[:8]
	}
	return id
}

// askRexSession asks which of a server's sessions to open (or a new one),
// or move a window to.
func (pj *jumper) askRexSession(d *rexConnect) {
	where := d.name
	if where == "" {
		where = rexDisplay(d.addr)
	}
	q := question{title: "A session on " + where, pick: true, placeholder: "Filter",
		cancelled: func() {
			if pj.rexConnect == d {
				pj.rexConnect = nil
			}
		},
		done: func(_, id string) {
			if pj.rexConnect != d {
				return
			}
			d.choice = id
			if id == "new" {
				d.choice = ""
			}
			pj.openRexChoice()
		}}
	if d.move == nil {
		q.items = append(q.items, promptItem{id: "new", title: "New session", subtitle: "A shell in a new session", icon: "plus"})
		q.selected = "new"
	} else {
		q.title = "Move “" + tabTitle(d.move) + "” to"
		q.note = "Another session on " + where + "."
	}
	for _, s := range d.sessions {
		if m := rexOf(d.move); m != nil && s.id == m.id {
			continue
		}
		label := s.label
		if label == "" {
			label = "Session"
		}
		q.items = append(q.items, promptItem{id: s.id, title: label, subtitle: shortID(s.id), icon: "terminal"})
	}
	if !pj.ask(q) {
		pj.rexConnect = nil
	}
}

// openRexChoice attaches to the session picked (a new one, for "").
func (pj *jumper) openRexChoice() {
	d := pj.rexConnect
	if d == nil || d.stage != "pick" {
		return
	}
	pj.rexConnect = nil
	if d.move != nil {
		if s := rexOf(d.move); s != nil && d.choice != "" {
			s.transferWindow(d.move, d.choice)
		}
		pj.refocus()
		return
	}
	if d.name == "" {
		pj.change(func(s *Settings) { s.LastRexServer = d.addr })
		pj.saveSettings()
	}
	pj.reportErr(pj.attachRex(d.addr, d.choice))
	pj.refocus()
}

// rexConnectView is the dialog, at its stage.
func (pj *jumper) rexConnectView() *zp.El {
	t := pj.theme
	d := pj.rexConnect
	if d == nil {
		d = &rexConnect{}
	}
	where := d.name
	if where == "" {
		where = rexDisplay(d.addr)
	}
	note := func(s string) *zp.El { return zp.Text(s).Size(t.FontSize - 1).Fg(t.TextDim).Wrap() }
	buttons := func(kids ...*zp.El) *zp.El {
		return zp.Row(append([]*zp.El{zp.Spacer()}, kids...)...).Gap(8).Margin(6, 0, 0, 0)
	}
	cancel := zp.Button(t, "rexc.cancel", "Cancel")
	rows := []*zp.El{zp.Text("New Rex Tab").Bold().Size(t.FontSize + 2)}
	switch d.stage {
	case "connecting":
		rows = append(rows, zp.Spinner(t, 16, "Connecting to "+where+"…"))
		for _, n := range pj.sshNotesSince(d.started, hostOfAddress(d.addr)) { // ssh's: a Duo push…
			rows = append(rows, note(n))
		}
		rows = append(rows, buttons(cancel))
	case "failed":
		rows = append(rows, zp.Text("Could not connect to "+where+".").Bold(), note(d.err),
			buttons(zp.Button(t, "rexc.back", "Back"), zp.PrimaryButton(t, "rexc.retry", "Try Again")))
	case "untrusted":
		u := d.untrusted
		title, text, ok := "Untrusted certificate", fmt.Sprintf("%s's certificate isn't trusted by this computer: %v.\n\n"+
			"atlantis prints its certificate's SHA-256 when it starts, and in “atlantis server status”. "+
			"Trust this certificate for %s if it matches.", u.Host, u.Reason, u.Host), "Trust"
		if u.Changed {
			title, ok = "The certificate has changed", "Trust the New Certificate"
			text = fmt.Sprintf("The certificate of %s has changed since you trusted it. This happens when it's renewed "+
				"with a new key, but it could also be someone in the way.\n\nTrust the new certificate only if you expected the change.", u.Host)
		}
		trust := zp.PrimaryButton(t, "rexc.trust", ok)
		if u.Changed {
			trust = zp.DangerButton(t, "rexc.trust", ok)
		}
		rows = append(rows, zp.Text(title).Bold(), note(text),
			zp.Text("For "+u.Subject).Size(t.FontSize-1),
			zp.Text("SHA-256 "+rex.Fingerprint(u.SHA256)).Mono().Size(t.FontSize-2).Wrap(),
			buttons(cancel, trust))
	}
	// Its address and its session are asked as prompts (askRexAddress,
	// askRexSession): this is the rest, connecting and what went wrong.
	shown := pj.rexConnect != nil && d.stage != "pick" && d.stage != ""
	return modal(t, "rexc", shown, zp.Col(rows...).Gap(12).W(zp.Px(460)))
}

// rexDisplay is an address as shown: its host, or this computer.
func rexDisplay(addr string) string {
	if ep, err := rex.ParseAddress(addr); err == nil && ep.Socket != "" {
		return "this computer's server"
	}
	return hostOfAddress(addr)
}

func (pj *jumper) rexConnectEvent(ev zp.Event) bool {
	d := pj.rexConnect
	if d == nil {
		return false
	}
	switch e := ev.(type) {
	case zp.Click:
		switch e.ID {
		case "rexc.retry":
			pj.chooseRexSession(d.addr, d.name)
		case "rexc.back":
			pj.rexConnect = nil
			pj.askRexAddress(d.addr)
		case "rexc.trust":
			if u := d.untrusted; u != nil {
				if err := pj.trust().Add(u.Host, u.SHA256); err != nil {
					d.stage, d.err = "failed", err.Error()
					return true
				}
				pj.chooseRexSession(d.addr, d.name)
			}
		case "rexc", "rexc.cancel":
			pj.rexConnect = nil
			pj.refocus()
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// openSavedServer connects to a saved server: a Rex server's sessions to
// pick from, or a host's tmux session.
func (pj *jumper) openSavedServer(sv SavedServer) {
	switch sv.Kind {
	case "rex":
		pj.chooseRexSession(sv.Address, sv.displayName())
	case "tmux":
		name := sv.Session
		if name == "" {
			name = "main"
		}
		pj.reportErr(pj.attachTmux(sv.Address, name))
	}
}

// currentRex is the shown tab's Rex session, or nil.
func (pj *jumper) currentRex() *rexSession {
	if t := pj.current(); t != nil {
		if s, ok := t.remote.(*rexSession); ok {
			return s
		}
	}
	return nil
}

// serversMenu is the menu bar's Servers menu.
func (pj *jumper) serversMenu(item func(id, label string, run func()) zp.MenuBarItem) zp.MenuBarItem {
	m := zp.MenuBarItem{Label: "&Servers"}
	for _, sv := range pj.settings.Servers {
		label := amp(sv.displayName())
		if sv.Kind == "tmux" {
			label += "  (tmux)"
		}
		m.Items = append(m.Items, item("srv.open."+sv.ID, label, func() { pj.openSavedServer(sv) }))
	}
	if len(m.Items) > 0 {
		m.Items = append(m.Items, zp.MenuBarItem{Separator: true})
	}
	m.Items = append(m.Items, item("srv.rex", "Connect to &Rex Server…", pj.newRexTab))
	if s := pj.currentRex(); s != nil {
		m.Items = append(m.Items, pj.signInItems(s, item)...)
		m.Items = append(m.Items, zp.MenuBarItem{Separator: true},
			item("srv.detach", "&Detach Rex Session “"+amp(s.label)+"”", func() { s.detach() }),
			item("srv.rename", "Re&name Rex Session “"+amp(s.label)+"”…", func() {
				pj.askRexRename(s)
			}),
			item("srv.end", "&End Rex Session “"+amp(s.label)+"”…", func() { pj.rexEnding = s }))
		if s.attached {
			m.Items = append(m.Items, zp.MenuBarItem{Separator: true})
			m.Items = append(m.Items, pj.copyMenu(s, item)...)
		}
	}
	m.Items = append(m.Items, pj.rexActionsMenu(item)...)
	m.Items = append(m.Items, zp.MenuBarItem{Separator: true},
		item("srv.edit", "&Edit Servers…", func() {
			pj.openPrefs()
			pj.prefs.st.Page = "servers"
		}))
	return m
}

// rexNewOn are the card menu's "New Rex Session on …" items: the current
// tab's server, and the saved Rex servers.
func (pj *jumper) rexNewOn(tb *tab) []*zp.El {
	t := pj.theme
	var items []*zp.El
	seen := map[string]bool{}
	add := func(id, addr, name string) {
		if seen[addr] {
			return
		}
		seen[addr] = true
		items = append(items, zp.MenuItem(t, "cm.rexnew."+id, "New Rex Session on "+name, ""))
	}
	if s, ok := tb.remote.(*rexSession); ok {
		add("tab", s.addr, rexDisplay(s.addr))
	}
	for _, sv := range pj.settings.Servers {
		if sv.Kind == "rex" {
			add(sv.ID, sv.Address, sv.displayName())
		}
	}
	return items
}

// rexNewOnEvent opens a new session from a card menu item.
func (pj *jumper) rexNewOnEvent(tb *tab, id string) bool {
	key, ok := strings.CutPrefix(id, "cm.rexnew.")
	if !ok {
		return false
	}
	addr := ""
	if s, ok := tb.remote.(*rexSession); ok && key == "tab" {
		addr = s.addr
	} else if sv := pj.settings.server(key); sv != nil {
		addr = sv.Address
	}
	if addr != "" {
		pj.reportErr(pj.attachRex(addr, ""))
	}
	return true
}

// Renaming and ending the current session.

// rexSessionBoxes are the session's dialogs, each a layer of its own over
// the app (a Stack of them, both closed, would take every click).
func (pj *jumper) rexSessionBoxes() []*zp.El {
	t := pj.theme
	m := zp.Message{Title: "End Rex Session?", Buttons: []zp.MessageButton{
		{ID: "rexend.cancel", Label: "Cancel", Default: true},
		{ID: "rexend.ok", Label: "End Session", Kind: zp.ButtonDanger},
	}}
	if s := pj.rexEnding; s != nil {
		m.Text = fmt.Sprintf("End Rex session %s? Its programs are stopped on %s.", s.label, s.where())
	}
	return []*zp.El{zp.MessageBox(t, "rexend.box", pj.rexEnding != nil, m)}
}

// askRexRename asks for a Rex session's new name.
func (pj *jumper) askRexRename(s *rexSession) {
	pj.ask(question{title: "Rename Rex Session", value: s.label, confirm: "Rename",
		done: func(text, _ string) {
			if name := strings.TrimSpace(text); name != "" {
				s.renameSession(name)
			}
		}})
}

func (pj *jumper) rexSessionEvent(ev zp.Event) bool {
	if s := pj.rexEnding; s != nil {
		if e, ok := ev.(zp.Click); ok && strings.HasPrefix(e.ID, "rexend.") {
			pj.rexEnding = nil
			if e.ID == "rexend.ok" {
				s.destroy()
			}
			pj.refocus()
			return true
		}
	}
	return false
}

// ------------------------------------------- Settings › Rex & atlantis --

// rexPage is this computer's Rex server and the scripts Rex sessions run.
func (pj *jumper) rexPage() *zp.El {
	return zp.Col(pj.localSection(), pj.rexScriptsSection())
}

// ------------------------------------------------- Settings › Servers --

func (pj *jumper) serversPage() *zp.El {
	t := pj.theme
	s := pj.file
	var rows []*zp.El
	for _, sv := range s.Servers {
		icon := iconRex
		if sv.Kind == "tmux" {
			icon = iconTmux
		}
		rows = append(rows, zp.Row(zp.Icon(icon, 14).Fg(t.TextDim).Shrink(0),
			zp.Text(sv.displayName()).Ellipsis().Shrink(1).MinW(zp.Px(0))).Gap(8).Align(zp.Center).Key(sv.ID).Padding(6, 10))
	}
	sel := s.server(pj.prefs.server)
	if sel == nil && len(s.Servers) > 0 {
		sel = &s.Servers[0]
		pj.prefs.server = sel.ID
	}
	selID := ""
	if sel != nil {
		selID = sel.ID
	}
	list := zp.Col(
		zp.ListView(t, "set.srv", selID, rows...).Grow(1),
		zp.Row(
			zp.IconButton(t, "set.srv.add", iconNew).Tooltip("New server"),
			disable(zp.IconButton(t, "set.srv.delete", iconMinus).Tooltip("Delete this server"), sel == nil),
		).Gap(2),
	).W(zp.Px(200)).Shrink(0).Gap(6)
	page := func(saved *zp.El) *zp.El {
		return pj.section("Saved Servers", saved.Margin(4, 0, 0, 0))
	}
	if sel == nil {
		return page(zp.Row(list.H(zp.Px(160)), zp.Text("No servers saved. Add one with +, and it's in the Servers menu.").Fg(t.TextDim).Grow(1)).Gap(16))
	}
	kinds := []zp.Option{{Value: "rex", Label: "Rex / atlantis"}, {Value: "tmux", Label: "tmux over ssh"}}
	form := []*zp.El{
		pj.field("Kind", "", zp.Select(t, "set.srv.kind", kinds, sel.Kind).W(zp.Px(240))),
		pj.field("Name", "Empty: its address.", zp.TextInput(t, "set.srv.name", sel.Name).W(zp.Px(240))),
	}
	if sel.Kind == "tmux" {
		form = append(form,
			pj.field("Host", "ssh's: user@host, or a Host from ~/.ssh/config.", zp.Combobox(t, "set.srv.addr", sel.Address, pj.hostSugg.get(sel.Address, pj.hostSuggestions), false).Placeholder("user@host").W(zp.Px(240))),
			pj.field("Session", "Attached to, or made.", zp.TextInput(t, "set.srv.session", sel.Session).Placeholder("main").W(zp.Px(240))))
	} else {
		form = append(form,
			pj.field("Address", "http://host:port (https:// for TLS), ssh://user@host (over ssh, with your keys and ~/.ssh/config), or unix: for this computer's.",
				zp.TextInput(t, "set.srv.addr", sel.Address).Placeholder("http://host:port").W(zp.Px(240))))
		if !strings.HasPrefix(strings.TrimSpace(sel.Address), "ssh://") { // ssh signs in itself
			form = append(form, pj.section("Signing in",
				pj.field("Sign-in command", "Gets through an auth proxy in front of the server.", zp.TextInput(t, "set.srv.signin", sel.SignIn).W(zp.Px(240))),
				pj.field("Certificate login", "Puts a new SSH certificate in the agent.", zp.TextInput(t, "set.srv.cert", sel.CertLogin).W(zp.Px(240)))))
		}
	}
	return page(zp.Row(list.H(zp.Px(260)), zp.Col(form...).Grow(1).MinW(zp.Px(0))).Gap(16))
}

func (pj *jumper) serversEvent(ev zp.Event) bool {
	p := &pj.prefs
	edit := func(f func(sv *SavedServer)) {
		pj.change(func(s *Settings) {
			if sv := s.server(p.server); sv != nil {
				f(sv)
			}
		})
	}
	switch e := ev.(type) {
	case zp.Click:
		switch e.ID {
		case "set.srv.add":
			id := newID()
			pj.change(func(s *Settings) {
				s.Servers = append(s.Servers, SavedServer{ID: id, Kind: "rex", Address: "http://"})
			})
			p.server = id
		case "set.srv.delete":
			// Its sign-in kept in the keychain goes with it.
			if sv := pj.settings.server(p.server); sv != nil && sv.Kind == "rex" {
				if ep, err := rex.ParseAddress(sv.Address); err == nil {
					pj.forgetKeychain(ep)
				}
			}
			pj.change(func(s *Settings) {
				s.Servers = slices.DeleteFunc(s.Servers, func(sv SavedServer) bool { return sv.ID == p.server })
			})
			p.server = ""
		default:
			return false
		}
	case zp.Selected:
		switch e.ID {
		case "set.srv":
			p.server = e.Value
		case "set.srv.kind":
			edit(func(sv *SavedServer) { sv.Kind = e.Value })
		default:
			return false
		}
	case zp.TextChanged:
		switch e.ID {
		case "set.srv.name":
			edit(func(sv *SavedServer) { sv.Name = e.Text })
		case "set.srv.addr":
			edit(func(sv *SavedServer) { sv.Address = strings.TrimSpace(e.Text) })
		case "set.srv.session":
			edit(func(sv *SavedServer) { sv.Session = strings.TrimSpace(e.Text) })
		case "set.srv.signin":
			edit(func(sv *SavedServer) { sv.SignIn = e.Text })
		case "set.srv.cert":
			edit(func(sv *SavedServer) { sv.CertLogin = e.Text })
		default:
			return false
		}
	default:
		return false
	}
	return true
}
