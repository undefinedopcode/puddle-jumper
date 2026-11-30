package main

import (
	"fmt"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// What programs say they're doing (OSC 7501, the program status
// protocol), kept per pane as PuddleJumper's ProgramStatus keeps it, and
// shown as a pill on the tab's card: the most pressing record.

type statusRec struct {
	state    zp.TermStatusState
	kind     zp.TermStatusKind
	progress int
	app      string
	title    string
	msg      string
	at       time.Time
	seen     bool // the user typed in the pane since (Done and Failed then stop showing)
}

// setStatus records a report: a record replaced whole, or cleared with
// those under it.
func (p *pane) setStatus(e zp.TerminalStatus) {
	if e.State == zp.TermStatusClear {
		for id := range p.status {
			if e.Record == "" || id == e.Record || strings.HasPrefix(id, e.Record+"/") {
				delete(p.status, id)
			}
		}
		return
	}
	if p.status == nil {
		p.status = map[string]*statusRec{}
	}
	p.status[e.Record] = &statusRec{state: e.State, kind: e.Kind, progress: e.Progress,
		app: e.App, title: e.Title, msg: e.Message, at: time.Now()}
}

// markSeen is the user typing in the pane: finished and failed work has
// been looked at.
func (p *pane) markSeen() {
	for _, r := range p.status {
		r.seen = true
	}
}

// wantsTyping says whether typing in the pane would clear a mark.
func (p *pane) wantsTyping() bool {
	for _, r := range p.status {
		if rank(r) == 2 || rank(r) == 3 {
			return true
		}
	}
	return false
}

// rank orders records by how much they need the user: 0 not at all.
func rank(r *statusRec) int {
	switch r.state {
	case zp.TermStatusBlocked:
		return 4
	case zp.TermStatusError:
		if !r.seen {
			return 3
		}
	case zp.TermStatusDone:
		if !r.seen {
			return 2
		}
	case zp.TermStatusWorking:
		return 1
	}
	return 0
}

// tabStatus is the most pressing record in a tab's panes, or nil.
func tabStatus(t *tab) *statusRec {
	return mostPressing(t.root.leaves()...)
}

// mostPressing is the most pressing record in these panes, or nil: the
// highest rank, the latest of those.
func mostPressing(ps ...*pane) *statusRec {
	var best *statusRec
	for _, p := range ps {
		for _, r := range p.status {
			k := rank(r)
			if k == 0 {
				continue
			}
			if best == nil || k > rank(best) || (k == rank(best) && r.at.After(best.at)) {
				best = r
			}
		}
	}
	return best
}

func statusLabel(r *statusRec) string {
	switch r.state {
	case zp.TermStatusBlocked:
		switch r.kind {
		case zp.TermNeedsPermission:
			return "Needs approval"
		case zp.TermNeedsAnswer:
			return "Question"
		case zp.TermNeedsAuth:
			return "Needs sign-in"
		}
		return "Needs you"
	case zp.TermStatusWorking:
		if r.progress >= 0 {
			return fmt.Sprintf("Working %d%%", r.progress)
		}
		return "Working"
	case zp.TermStatusDone:
		return "Done"
	case zp.TermStatusError:
		return "Failed"
	}
	return ""
}

// statusColour: waiting on you stands out, done is quiet, working takes
// the accent (PuddleJumper's colours).
func statusColour(r *statusRec, accent zp.Color) zp.Color {
	switch r.state {
	case zp.TermStatusBlocked:
		return zp.Hex("#e8a317")
	case zp.TermStatusError:
		return zp.Hex("#e04f4f")
	case zp.TermStatusDone:
		return zp.Hex("#3fb950")
	}
	return accent
}

// statusPill is the label on a card's preview: a dot in the status's
// colour and its words, white on a dark pill; its tooltip says who and
// what.
func statusPill(r *statusRec, accent zp.Color) *zp.El {
	detail := statusLabel(r)
	var parts []string
	for _, s := range []string{r.app, r.title, r.msg} {
		if s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) > 0 {
		detail += ": " + strings.Join(parts, " · ")
	}
	return zp.Row(
		zp.Dot(statusColour(r, accent), 6),
		zp.Text(statusLabel(r)).Size(11).Fg(zp.Hex("#ffffff")).Ellipsis().MinW(zp.Px(0)),
	).Gap(5).Align(zp.Center).Padding(1, 8, 1, 6).Radius(9).Bg(zp.Hex("#000000").WithAlpha(0.67)).
		Shrink(1).MinW(zp.Px(0)).Tooltip(detail)
}
