package main

import (
	"os"
	"testing"
	"time"
)

// Starting and stopping profiling writes both profiles.
func TestProfiling(t *testing.T) {
	dir := t.TempDir()
	p, err := startProfiling(dir)
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(50 * time.Millisecond); time.Now().Before(end); {
	}
	p.stop()
	p.stop() // (twice is harmless)
	for _, f := range []*os.File{p.goFile, p.jsFile} {
		st, err := os.Stat(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d bytes", f.Name(), st.Size())
	}
	if st, _ := os.Stat(p.goFile.Name()); st.Size() == 0 {
		t.Error("empty Go profile")
	}
}
