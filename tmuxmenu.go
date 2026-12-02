package main

import (
	"slices"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// The tmux menu, as PuddleJumper's: this computer's sessions (choosing one
// attaches), New Session…, Connect to Host… (over ssh) and Detach.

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
		item("tmux.new", "&New Session…", pj.askTmuxSession),
		item("tmux.host", "&Connect to Host…", pj.askTmuxHost),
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

// askTmuxSession asks for a tmux session's name, here, to attach to (or
// start).
func (pj *jumper) askTmuxSession() {
	pj.ask(question{title: "New tmux Session", value: "main", confirm: "Attach",
		note: "A session by that name is attached to if it's running already.",
		done: func(text, _ string) {
			if name := strings.TrimSpace(text); name != "" {
				pj.reportErr(pj.attachTmux("", name))
			}
		}})
}

// askTmuxHost asks for a host (the saved ones and ssh's config's to pick
// from, or another), then a tmux session's name there.
func (pj *jumper) askTmuxHost() {
	var items []promptItem
	for _, o := range pj.hostSuggestions("") {
		title := o.Label
		if title == "" {
			title = o.Value
		}
		items = append(items, promptItem{id: o.Value, title: title, detail: o.Detail, icon: "server"})
	}
	pj.ask(question{title: "Connect to Host", pick: true, allowOther: true, items: items, placeholder: "user@host",
		note: "Over ssh, which has to log in without a prompt (a key or an agent): there's no terminal to type a password into.",
		done: func(text, id string) {
			host := strings.TrimSpace(text + id)
			if host == "" {
				return
			}
			pj.ask(question{title: "A tmux session on " + host, value: "main", confirm: "Connect",
				note: "A session by that name is attached to if it's running already.",
				done: func(text, _ string) {
					if name := strings.TrimSpace(text); name != "" {
						pj.reportErr(pj.attachTmux(host, name))
					}
				}})
		}})
}
