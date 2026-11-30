package main

import "testing"

// grid is a tab of four leaves: a | (b over (c | d)).
func grid() (root *pane, a, b, c, d *pane) {
	leaf := func(id string) *pane { return &pane{id: id, title: id} }
	a, b, c, d = leaf("a"), leaf("b"), leaf("c"), leaf("d")
	cd := &pane{id: "cd", ratio: 0.5, a: c, b: d}
	bcd := &pane{id: "bcd", vertical: true, ratio: 0.5, a: b, b: cd}
	root = &pane{id: "root", ratio: 0.5, a: a, b: bcd}
	for _, s := range []*pane{cd, bcd, root} {
		s.a.parent, s.b.parent = s, s
	}
	return
}

func TestNeighbor(t *testing.T) {
	root, a, b, c, d := grid()
	for _, tc := range []struct {
		from   *pane
		dx, dy int
		want   *pane
	}{
		{a, 1, 0, b}, // b overlaps a over half its height, as does c|d's c only a quarter
		{b, -1, 0, a},
		{c, -1, 0, a},
		{c, 1, 0, d},
		{d, 0, -1, b},
		{b, 0, 1, c}, // c and d tie: the first
		{a, -1, 0, nil},
		{d, 1, 0, nil},
	} {
		if got := neighbor(root, tc.from, tc.dx, tc.dy); got != tc.want {
			t.Errorf("from %s (%d,%d): %v, want %v", tc.from.id, tc.dx, tc.dy, got, tc.want)
		}
	}
}

func TestReplace(t *testing.T) {
	root, a, _, c, d := grid()
	cd := c.parent
	replace(&root, cd, d) // c closed: d takes the split's place
	if d.parent.b != d || len(root.leaves()) != 3 {
		t.Fatalf("after closing c: %v", root.leaves())
	}
	replace(&root, root, a)
	if root != a || a.parent != nil {
		t.Fatalf("root %v", root.id)
	}
}
