package rex

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A tar from a server is hostile: what it can't do.
func TestUnpackHostile(t *testing.T) {
	type ent struct {
		name, link string
		typ        byte
	}
	mk := func(es []ent, end bool) []byte {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		for _, e := range es {
			h := &tar.Header{Name: e.name, Typeflag: e.typ, Linkname: e.link, Mode: 0o644, Format: tar.FormatPAX}
			if e.typ == tar.TypeReg {
				h.Size = 1
			}
			tw.WriteHeader(h)
			if e.typ == tar.TypeReg {
				tw.Write([]byte("x"))
			}
		}
		tw.Flush()
		if end {
			tw.Close()
		}
		return b.Bytes()
	}
	want := announced{roots: 5, entries: 5, size: 5}
	for _, c := range []struct {
		what string
		es   []ent
		end  bool
		err  string
	}{
		{"fine", []ent{{"d/", "", tar.TypeDir}, {"d/f", "", tar.TypeReg}, {"l", "/etc", tar.TypeSymlink}}, true, ""},
		{"no end", []ent{{"f", "", tar.TypeReg}}, false, "end marker"},
		{"dot dot", []ent{{"../f", "", tar.TypeReg}}, true, "names"},
		{"absolute", []ent{{"/f", "", tar.TypeReg}}, true, "names"},
		{"twice", []ent{{"f", "", tar.TypeReg}, {"f", "", tar.TypeReg}}, true, "twice"},
		{"before its dir", []ent{{"d/f", "", tar.TypeReg}}, true, "before its directory"},
		{"through a link", []ent{{"l", "/tmp", tar.TypeSymlink}, {"l/f", "", tar.TypeReg}}, true, "symbolic link"},
		{"hard link", []ent{{"f", "", tar.TypeReg}, {"g", "f", tar.TypeLink}}, true, "hard link"},
		{"device", []ent{{"c", "", tar.TypeChar}}, true, "not a file"},
		{"too many", []ent{{"a", "", tar.TypeReg}, {"b", "", tar.TypeReg}, {"c", "", tar.TypeReg}, {"d", "", tar.TypeReg},
			{"e", "", tar.TypeReg}, {"f", "", tar.TypeReg}}, true, "more than"},
	} {
		stage := t.TempDir()
		_, err := unpackTar(bytes.NewReader(mk(c.es, c.end)), stage, want)
		switch {
		case c.err == "" && err != nil:
			t.Errorf("%s: %v", c.what, err)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s: %v, want %q", c.what, err, c.err)
		}
	}
}

// Nothing is put over what's there: "name (2).ext".
func TestPlaceNew(t *testing.T) {
	dir, stage := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("old"), 0o644)
	for i, want := range []string{"a (2).txt", "a (3).txt"} {
		src := filepath.Join(stage, "a.txt")
		os.WriteFile(src, []byte{byte('0' + i)}, 0o644)
		got, err := placeNew(src, dir, "a.txt")
		if err != nil || got != filepath.Join(dir, want) {
			t.Fatalf("%q, %v; want %s", got, err, want)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "old" {
		t.Fatal("replaced")
	}
}
