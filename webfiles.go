package main

import (
	"context"
	"time"

	"github.com/undefinedopcode/zeropoint/web"
	"github.com/undefinedopcode/zeropoint/web/filepick"
)

// webChoose shows the desktop's dialog for files a page wants. Tests make
// it nil.
var webChoose = filepick.Choose

// chooseFiles asks the person for files a page wants: which, in the
// desktop's dialog; whether it may have one again, or change it, in the
// prompt panel (web.ZeroOptions.ChooseFiles).
func (pj *jumper) chooseFiles(ctx context.Context, a web.FileAsk) []string {
	if a.Path == "" {
		if webChoose == nil {
			return nil
		}
		return webChoose(ctx, a)
	}
	title, note := filepick.Question(a)
	yes := make(chan bool, 1)
	deadline := time.Now().Add(time.Minute)
	var try func()
	try = func() {
		if ctx.Err() != nil {
			return
		}
		q := question{title: title, note: note, pick: true,
			items:    []promptItem{{id: "allow", title: "Allow"}, {id: "deny", title: "Don't Allow"}},
			selected: "deny",
			done:     func(_, id string) { yes <- id == "allow" }, cancelled: func() { yes <- false }}
		if pj.prompt == nil && pj.ask(q) {
			return
		}
		if time.Now().After(deadline) {
			yes <- false
			return
		}
		time.AfterFunc(500*time.Millisecond, func() { pj.post(try) })
	}
	pj.post(try)
	select {
	case ok := <-yes:
		if ok {
			return []string{a.Path}
		}
	case <-ctx.Done():
	}
	return nil
}
