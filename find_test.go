package main

import (
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// searchOf waits for p's search to settle, as the renderer would see it.
func searchOf(t *testing.T, p *pane, done func(zp.TermSearch) bool) zp.TermSearch {
	t.Helper()
	var sc zp.TermScreen
	deadline := time.Now().Add(3 * time.Second)
	for {
		p.term.Update(&sc)
		if done(sc.Search) || time.Now().After(deadline) {
			return sc.Search
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestFind(t *testing.T) {
	home(t)
	pj := testJumper(t)
	pj.cmd = []string{"sh", "-c", "printf 'alpha\\nbeta alpha\\nAlpha\\n'; sleep 30"}
	pj.theme = &zp.DarkTheme
	pj.ct = pj.chrome()
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	tb := pj.current()
	p := tb.focus
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(p.term.Text(), "Alpha") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}

	// Ctrl+Shift+F opens the focused pane's bar, the keyboard in its field.
	pj.command(cmdFind)
	if p.finding == nil || pj.focusTo != p.id+".find.query" {
		t.Fatalf("finding %v, focus to %q", p.finding, pj.focusTo)
	}
	pj.view() // builds with the bar

	// Typing searches, ignoring case until asked.
	if !pj.findEvent(zp.TextChanged{ID: p.id + ".find.query", Text: "alpha"}) {
		t.Fatal("the query wasn't the find bar's")
	}
	if st := searchOf(t, p, func(s zp.TermSearch) bool { return s.Done && s.Count == 3 }); st.Count != 3 || st.Index < 0 {
		t.Fatalf("search %+v, want 3 matches, one selected", st)
	}
	pj.findEvent(zp.Click{ID: p.id + ".find.case"})
	if st := searchOf(t, p, func(s zp.TermSearch) bool { return s.Done && s.Count == 2 }); st.Count != 2 {
		t.Fatalf("matching case: %+v, want 2", st)
	}
	// The renderer's report is kept for the bar's count.
	pj.findEvent(zp.TerminalSearch{ID: p.id, TermSearch: zp.TermSearch{Active: true, Count: 2, Index: 0, Done: true}})
	if p.finding.st.Count != 2 {
		t.Fatalf("kept %+v", p.finding.st)
	}

	// Closing it (× or Escape) ends the search and leaves the pane open.
	pj.findEvent(zp.Click{ID: p.id + ".find.close"})
	if p.finding != nil || len(tb.root.leaves()) != 1 || pj.current() != tb {
		t.Fatal("not closed, or the pane went with it")
	}
	if st := searchOf(t, p, func(s zp.TermSearch) bool { return !s.Active }); st.Active {
		t.Fatalf("still searching: %+v", st)
	}
}
