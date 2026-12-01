package main

import (
	"slices"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// The tmux menu, as PuddleJumper's: this computer's sessions (choosing one
// attaches), New Session…, Connect to Host… (over ssh) and Detach.

// tmuxDraft is the New Session / Connect to Host dialog's fields.
type tmuxDraft struct {
	remote bool
	host   string
	name   string
}

// watchTmuxSessions keeps pj.tmuxList up to date, for the menu.
func (pj *jumper) watchTmuxSessions() {
	go func() {
		var last []string
		for {
			names := tmuxSessions()
			if !slices.Equal(names, last) {
				last = names
				pj.post(func() { pj.tmuxList = names })
			}
			time.Sleep(3 * time.Second)
		}
	}()
}

// tmuxMenu is the menu bar's tmux menu.
func (pj *jumper) tmuxMenu(item func(id, label string, run func()) zp.MenuBarItem) zp.MenuBarItem {
	m := zp.MenuBarItem{Label: "t&mux"}
	attached := map[string]bool{}
	for _, s := range pj.tmux {
		if s.host == "" {
			attached[s.name] = true
		}
	}
	for _, name := range pj.tmuxList {
		it := item("tmux.attach."+name, strings.ReplaceAll(name, "&", "&&"), func() { pj.reportErr(pj.attachTmux("", name)) })
		it.Check, it.Checked = zp.MenuCheckBox, attached[name]
		m.Items = append(m.Items, it)
	}
	if len(pj.tmuxList) == 0 {
		m.Items = append(m.Items, zp.MenuBarItem{Label: "No sessions running", Disabled: true})
	}
	m.Items = append(m.Items, zp.MenuBarItem{Separator: true},
		item("tmux.new", "&New Session…", func() { pj.tmuxEdit = &tmuxDraft{name: "main"} }),
		item("tmux.host", "&Connect to Host…", func() { pj.tmuxEdit = &tmuxDraft{remote: true, name: "main"} }),
		zp.MenuBarItem{Separator: true})
	detach := item("tmux.detach", "&Detach", func() {
		if t := pj.current(); t != nil && t.tmux != nil {
			t.tmux.detach()
		}
	})
	if t := pj.current(); t != nil && t.tmux != nil {
		detach.Label = "&Detach " + strings.ReplaceAll(t.tmux.label, "&", "&&")
	} else {
		detach.Disabled = true
	}
	m.Items = append(m.Items, detach)
	return m
}

// tmuxDialog asks for a session's name (and the host, connecting).
func (pj *jumper) tmuxDialog() *zp.El {
	t := pj.theme
	d := pj.tmuxEdit
	if d == nil {
		d = &tmuxDraft{}
	}
	title, ok := "New tmux Session", "Attach"
	note := "A session by that name is attached to if it's running already."
	var host *zp.El
	if d.remote {
		title, ok = "Connect to Host", "Connect"
		note = "ssh has to log in without a prompt (a key or an agent): there's no terminal to type a password into."
		host = pj.field("Host", "", zp.Combobox(t, "tmux.edit.host", d.host, pj.hostSugg.get(d.host, pj.hostSuggestions), false).Placeholder("user@host").AutoFocus().W(zp.Px(240)))
	}
	name := zp.TextInput(t, "tmux.edit.name", d.name).W(zp.Px(240))
	if !d.remote {
		name.AutoFocus()
	}
	rows := []*zp.El{zp.Text(title).Bold().Size(t.FontSize + 2)}
	if host != nil {
		rows = append(rows, host)
	}
	ready := strings.TrimSpace(d.name) != "" && (!d.remote || strings.TrimSpace(d.host) != "")
	rows = append(rows,
		pj.field("Session", "", name),
		zp.Text(note).Size(t.FontSize-1).Fg(t.TextDim),
		zp.Row(zp.Spacer(), zp.Button(t, "tmux.edit.cancel", "Cancel"),
			disable(zp.PrimaryButton(t, "tmux.edit.ok", ok), !ready)).Gap(8).Margin(6, 0, 0, 0))
	return zp.Modal(t, "tmux.edit", pj.tmuxEdit != nil, zp.Col(rows...).Gap(12).W(zp.Px(440)))
}

func (pj *jumper) tmuxDialogEvent(ev zp.Event) bool {
	d := pj.tmuxEdit
	if d == nil {
		return false
	}
	finish := func() {
		host, name := strings.TrimSpace(d.host), strings.TrimSpace(d.name)
		if name == "" || d.remote && host == "" {
			return
		}
		pj.tmuxEdit = nil
		if !d.remote {
			host = ""
		}
		pj.reportErr(pj.attachTmux(host, name))
	}
	switch e := ev.(type) {
	case zp.TextChanged:
		switch e.ID {
		case "tmux.edit.host":
			d.host = e.Text
		case "tmux.edit.name":
			d.name = e.Text
		default:
			return false
		}
	case zp.Submit:
		if !strings.HasPrefix(e.ID, "tmux.edit.") {
			return false
		}
		finish()
	case zp.Click:
		switch e.ID {
		case "tmux.edit.ok":
			finish()
		case "tmux.edit.cancel", "tmux.edit":
			pj.tmuxEdit = nil
			pj.refocus()
		default:
			return false
		}
	default:
		return false
	}
	return true
}
