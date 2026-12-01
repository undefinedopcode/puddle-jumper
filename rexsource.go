package main

import (
	"errors"

	"github.com/undefinedopcode/zeropoint/ghostty"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// rexSource is a Rex block's stream as a terminal's Source: the snapshot
// each stream begins with goes to the terminal to start again from.
type rexSource struct{ *rex.Stream }

var (
	_ ghostty.Source     = rexSource{}
	_ ghostty.SourceExit = rexSource{}
)

func (r rexSource) Read(p []byte) (int, error) {
	n, err := r.Stream.Read(p)
	if errors.Is(err, rex.ErrSnapshot) {
		return 0, &ghostty.Snapshot{R: r.SnapshotReader()}
	}
	return n, err
}
