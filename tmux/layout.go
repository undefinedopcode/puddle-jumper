package tmux

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// Layout is a window's layout as tmux gives it, in cells: a pane, or
// panes side by side (Across) or stacked, each a Layout. Between them is
// a one-cell separator, counted in tmux's sizes.
type Layout struct {
	Cols, Rows int
	X, Y       int      // the top left, in the window's cells
	Pane       int      // a pane's ID; -1 for a split
	Across     bool     // a split's children side by side (else stacked)
	Kids       []Layout // a split's
}

// Leaf says whether l is a pane.
func (l *Layout) Leaf() bool { return len(l.Kids) == 0 }

// Panes are the IDs of l's panes, in order.
func (l *Layout) Panes() []int {
	if l.Leaf() {
		return []int{l.Pane}
	}
	var out []int
	for i := range l.Kids {
		out = append(out, l.Kids[i].Panes()...)
	}
	return out
}

var errLayout = errors.New("tmux: bad layout")

// ParseLayout reads a window layout, classic
// ("b25d,80x24,0,0{40x24,0,0,1,39x24,41,0,2}") or tmux 3.8's JSON
// ({"V":2,"L":{…}}).
func ParseLayout(s string) (Layout, error) {
	if strings.HasPrefix(s, "{") {
		var doc struct{ L jsonCell }
		if err := json.Unmarshal([]byte(s), &doc); err != nil {
			return Layout{}, err
		}
		return doc.L.layout()
	}
	// A four-digit checksum, then the root cell.
	_, rest, ok := strings.Cut(s, ",")
	if !ok {
		return Layout{}, errLayout
	}
	p := &layoutParser{s: rest}
	l, err := p.cell()
	if err != nil {
		return Layout{}, err
	}
	if p.i != len(p.s) {
		return Layout{}, errLayout
	}
	return l, nil
}

type layoutParser struct {
	s string
	i int
}

func (p *layoutParser) num() (int, error) {
	j := p.i
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
	}
	if j == p.i {
		return 0, errLayout
	}
	return strconv.Atoi(p.s[j:p.i])
}

func (p *layoutParser) expect(c byte) bool {
	if p.i < len(p.s) && p.s[p.i] == c {
		p.i++
		return true
	}
	return false
}

// cell := W 'x' H ',' X ',' Y ( ',' ID | '{' cell (',' cell)* '}' | '[' … ']' )
func (p *layoutParser) cell() (Layout, error) {
	var l Layout
	var err error
	l.Pane = -1
	if l.Cols, err = p.num(); err != nil || !p.expect('x') {
		return l, errLayout
	}
	if l.Rows, err = p.num(); err != nil || !p.expect(',') {
		return l, errLayout
	}
	if l.X, err = p.num(); err != nil || !p.expect(',') {
		return l, errLayout
	}
	if l.Y, err = p.num(); err != nil {
		return l, errLayout
	}
	if p.i < len(p.s) && (p.s[p.i] == '{' || p.s[p.i] == '[') {
		closer := byte(']')
		if p.s[p.i] == '{' {
			closer, l.Across = '}', true
		}
		p.i++
		for {
			k, err := p.cell()
			if err != nil {
				return l, err
			}
			l.Kids = append(l.Kids, k)
			if !p.expect(',') {
				break
			}
		}
		if !p.expect(closer) {
			return l, errLayout
		}
		return l, nil
	}
	if !p.expect(',') {
		return l, errLayout
	}
	if l.Pane, err = p.num(); err != nil {
		return l, errLayout
	}
	return l, nil
}

// jsonCell is a cell of tmux 3.8's JSON layout: "t" is "p" for a pane,
// "h" for side by side or "v" for stacked; "w"/"h" its size; "x"/"y"
// where; "I" a pane's ID ("%3"); "c" the children. Keys are read exactly
// ("i", a pane's index, isn't "I"), which encoding/json's struct fields
// wouldn't do.
type jsonCell map[string]json.RawMessage

func (c jsonCell) str(k string) string {
	var s string
	json.Unmarshal(c[k], &s)
	return s
}

func (c jsonCell) num(k string) int {
	var n int
	json.Unmarshal(c[k], &n)
	return n
}

func (c jsonCell) layout() (Layout, error) {
	l := Layout{Cols: c.num("w"), Rows: c.num("h"), X: c.num("x"), Y: c.num("y"), Pane: -1}
	switch c.str("t") {
	case "p":
		if l.Pane = parseID(c.str("I")); l.Pane < 0 {
			return l, errLayout
		}
		return l, nil
	case "h", "v":
		l.Across = c.str("t") == "h"
	default:
		return l, errLayout
	}
	var kids []jsonCell
	if err := json.Unmarshal(c["c"], &kids); err != nil || len(kids) == 0 {
		return l, errLayout
	}
	for _, k := range kids {
		kl, err := k.layout()
		if err != nil {
			return l, err
		}
		l.Kids = append(l.Kids, kl)
	}
	return l, nil
}
