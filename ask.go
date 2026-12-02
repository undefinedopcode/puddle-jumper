package main

import (
	"slices"
	"strconv"
	"time"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// The app's own questions, as the server's rex.ui prompts are shown (the
// same panel at the top: a title, a note, a field, a list, its keys): a
// line of text, or one of a list (with typing something else, if
// allowOther).

// question is a question for ask.
type question struct {
	title, note, placeholder string
	value                    string // the text to start with
	confirm                  string // the text row's label ("Rename"), for a line of text
	// A choice: items to pick from (their ids; icons by Rex's names), the
	// one selected first.
	pick       bool
	items      []promptItem
	selected   string
	allowOther bool
	forTab     *tab
	// done gets the text typed (a line of text, or allowOther's), or the
	// id of the item picked; cancelled, Esc.
	done      func(text, id string)
	cancelled func()
}

// ask asks a question, as a prompt; false if one is open already.
func (pj *jumper) ask(q question) bool {
	if pj.prompt != nil {
		pj.showStatus("Answer the open question first", 4*time.Second)
		return false
	}
	p := &rexPrompt{title: q.title, note: q.note, placeholder: q.placeholder, query: q.value, confirm: q.confirm,
		pick: q.pick, allowOther: q.allowOther, items: q.items, cancelled: q.cancelled, forTab: q.forTab}
	p.items = slices.Clone(q.items)
	for i, it := range p.items {
		if n, ok := promptIcons[it.icon]; ok { // Rex's icon names, as the server's prompts
			p.items[i].icon = n
		}
		if q.selected != "" && it.id == q.selected {
			p.selected = "item." + strconv.Itoa(i)
		}
	}
	p.local = func(a rex.Object) {
		if t, ok := a["text"].(string); ok {
			q.done(t, "")
			return
		}
		if ids, _ := a["ids"].([]any); len(ids) == 1 {
			id, _ := ids[0].(string)
			q.done("", id)
		}
	}
	pj.prompt = p
	return true
}
