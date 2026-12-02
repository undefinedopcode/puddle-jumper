package main

import (
	"strconv"
	"strings"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"
)

// answer answers the open prompt as a person would: typed is typed in
// (for a line of text, or a pick's filter), then the row for id (or, ""
// the typed text's) is chosen with Enter.
func answer(t *testing.T, pj *jumper, typed, id string) {
	t.Helper()
	p := pj.prompt
	if p == nil {
		t.Fatal("no prompt")
	}
	if !p.pick || typed != "" {
		pj.dispatch(zp.TextChanged{ID: "rexprompt.query", Text: typed})
	}
	key := "use"
	if id != "" {
		key = ""
		for i, it := range p.items {
			if it.id == id {
				key = "item." + strconv.Itoa(i)
			}
		}
		if key == "" {
			t.Fatalf("no item %q in %+v", id, p.items)
		}
	}
	if pj.theme != nil {
		pj.promptView() // as shown
	}
	pj.dispatch(zp.Activated{ID: "rexprompt", Value: key})
}

// The app's own questions are the rex.ui prompt: a line of text (its
// placeholder, note and confirm row), a pick with typing allowed, Esc.
func TestAsk(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	var got []string
	pj.ask(question{title: "Name?", note: "Any name", placeholder: "a name", value: "x", confirm: "Use",
		done: func(text, id string) { got = append(got, "text:"+text+" id:"+id) }})
	if v := pj.promptView(); v == nil || pj.prompt.note != "Any name" {
		t.Fatal("not shown")
	}
	if pj.ask(question{title: "Another"}) {
		t.Fatal("two at once")
	}
	answer(t, pj, "bob", "")
	pj.ask(question{title: "Which?", pick: true, allowOther: true,
		items: []promptItem{{id: "a", title: "A"}, {id: "b", title: "B"}}, selected: "b",
		done: func(text, id string) { got = append(got, "text:"+text+" id:"+id) }})
	if pj.prompt.selected != "item.1" {
		t.Fatalf("selected %q", pj.prompt.selected)
	}
	answer(t, pj, "", "b")
	pj.ask(question{title: "Which?", pick: true, allowOther: true, items: []promptItem{{id: "a", title: "A"}},
		done: func(text, id string) { got = append(got, "text:"+text+" id:"+id) }})
	answer(t, pj, "zed", "")
	cancelled := false
	pj.ask(question{title: "Esc", done: func(string, string) { t.Fatal("answered") }, cancelled: func() { cancelled = true }})
	pj.dispatch(zp.Click{ID: "rexprompt"})
	if want := "text:bob id: | text: id:b | text:zed id:"; strings.Join(got, " | ") != want || !cancelled || pj.prompt != nil {
		t.Fatalf("got %q, cancelled %v", got, cancelled)
	}
}

// Renaming a tab, the tmux questions: as prompts.
func TestAskPrompts(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.newSpace("A", "", "")
	for range 2 {
		if err := pj.newTab(""); err != nil {
			t.Fatal(err)
		}
	}
	tb := pj.current()
	pj.askRename(tb, "old")
	if pj.prompt.title != "Rename Tab" || pj.prompt.query != "old" {
		t.Fatalf("rename %+v", pj.prompt)
	}
	answer(t, pj, "  new  ", "")
	if tb.name != "new" {
		t.Fatalf("name %q", tb.name)
	}
	// Closing the tab takes its question away.
	pj.askRename(tb, "")
	pj.closeTab(tb)
	if pj.prompt != nil {
		t.Fatal("the question outlived its tab")
	}

	pj.settings.Servers = []SavedServer{{ID: "s", Kind: "tmux", Address: "april@pi"}}
	pj.askTmuxHost()
	if !pj.prompt.pick || !pj.prompt.allowOther || len(pj.prompt.items) == 0 || pj.prompt.items[0].title != "april@pi" {
		t.Fatalf("host %+v", pj.prompt)
	}
	answer(t, pj, "me@box", "")
	if p := pj.prompt; p == nil || p.title != "A tmux session on me@box" || p.query != "main" {
		t.Fatalf("session %+v", p)
	}
	pj.dispatch(zp.Click{ID: "rexprompt"}) // not connecting anywhere in a test
	pj.askTmuxSession()
	if pj.prompt.title != "New tmux Session" || pj.prompt.confirm != "Attach" {
		t.Fatalf("tmux %+v", pj.prompt)
	}
}
