package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	zp "github.com/undefinedopcode/zeropoint"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Files to a real server and back: a tree with a link, by cp's rules
// there, and back here never over anything.
func TestRexFileCopy(t *testing.T) {
	srv := newRexServer(t)
	ctx := context.Background()
	c, err := rex.Dial(ctx, clientEP(srv.sock), rex.Options{Name: "copier"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, _, err := c.Create(ctx, "session.create", rex.Object{"label": "copy"})
	if err != nil {
		t.Fatal(err)
	}
	session, _ := r["session_id"].(string)
	if _, err := c.Call(ctx, "session.attach", rex.Object{"session_id": session}); err != nil {
		t.Fatal(err)
	}

	// The server keeps 2 GiB free where it writes: not in a small /tmp.
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	remote, err := os.MkdirTemp(cache, "pj-copy-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(remote) })
	src, back := t.TempDir(), t.TempDir()
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(src, "a", "x"), "ex")
	write(filepath.Join(src, "a", "sub", "y"), "why")
	os.Symlink("x", filepath.Join(src, "a", "l"))
	write(filepath.Join(src, "b.txt"), "bee")

	var last [2]int64
	where, err := rex.Upload(ctx, c, session, remote, "", []string{filepath.Join(src, "a"), filepath.Join(src, "b.txt")},
		func(d, n int64) { last = [2]int64{d, n} })
	if err != nil {
		t.Fatal(err)
	}
	if where != remote || last != [2]int64{8, 8} {
		t.Fatalf("to %q, progress %v", where, last)
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	if read(filepath.Join(remote, "a", "sub", "y")) != "why" || read(filepath.Join(remote, "b.txt")) != "bee" {
		t.Fatal("not there")
	}
	if l, _ := os.Readlink(filepath.Join(remote, "a", "l")); l != "x" {
		t.Fatalf("link %q", l)
	}
	if st, _ := os.Stat(filepath.Join(remote, "a", "x")); st == nil || st.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", st)
	}

	// Back, twice: the second beside the first.
	for _, want := range [][]string{{"a", "b.txt"}, {"a (2)", "b (2).txt"}} {
		placed, err := rex.Download(ctx, c, session, remote, []string{"a", "*.txt"}, back, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(placed) != 2 || placed[0] != filepath.Join(back, want[0]) || placed[1] != filepath.Join(back, want[1]) {
			t.Fatalf("placed %q", placed)
		}
	}
	if read(filepath.Join(back, "a (2)", "sub", "y")) != "why" || read(filepath.Join(back, "b.txt")) != "bee" {
		t.Fatal("not back")
	}
	if es, _ := os.ReadDir(back); len(es) != 4 {
		t.Fatalf("left behind: %v", es) // the staging directory's gone
	}

	if _, err := rex.Download(ctx, c, session, remote, []string{"nothing-*"}, back, nil); err == nil {
		t.Fatal("a pattern matching nothing")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := rex.Download(cctx, c, session, remote, []string{"a"}, back, nil); !errors.Is(err, rex.ErrCancelled) {
		t.Fatalf("cancelled: %v", err)
	}
}

// The app's copies: client.file.download into Downloads, an upload to a
// folder there, and Copy from Server's question answered.
func TestRexCopyActions(t *testing.T) {
	srv := newRexServer(t)
	cache, _ := os.UserCacheDir()
	remote, err := os.MkdirTemp(cache, "pj-copy-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(remote) })
	downloads, src := t.TempDir(), t.TempDir()
	t.Setenv("XDG_DOWNLOAD_DIR", downloads)
	os.WriteFile(filepath.Join(remote, "r.txt"), []byte("remote"), 0o644)
	os.WriteFile(filepath.Join(src, "l.txt"), []byte("local"), 0o644)

	pj := testJumper(t)
	pj.theme = &zp.DarkTheme
	pj.posts = make(chan func(), 256)
	w := &workspace{id: "w", name: "W"}
	pj.spaces = []*workspace{w}
	if err := pj.attachRex(srv.sock, ""); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the session", func() bool { return len(w.tabs) == 1 && w.tabs[0].root.rexBlock != "" })
	s, p := pj.rex[0], w.tabs[0].root
	if pj.dropsUpload(p) {
		t.Fatal("a drop on this computer's server is copied")
	}
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }

	if err := pj.performAction("client.file.download", map[string]any{"path": filepath.Join(remote, "r.txt")}, p, s); err != nil {
		t.Fatal(err)
	}
	pump(t, pj, "the download", func() bool { return read(filepath.Join(downloads, "r.txt")) == "remote" && len(pj.copies) == 0 })
	if len(pj.notes) != 1 || !strings.HasPrefix(pj.notes[0].title, "Copied to ") || pj.notes[0].kind != zp.ToastSuccess {
		t.Fatalf("notes %+v", pj.notes)
	}
	pj.dispatch(zp.ToastDismissed{ID: "toasts", Key: pj.notes[0].key})

	pj.copyToRex(s, p, []string{filepath.Join(src, "l.txt")}, false, remote)
	pump(t, pj, "the upload", func() bool { return read(filepath.Join(remote, "l.txt")) == "local" && len(pj.copies) == 0 })

	// Copy from Server…: asked, then into a folder given.
	back := t.TempDir()
	pj.copyFromRex(s, p, "", back, nil)
	pump(t, pj, "the question", func() bool { return pj.prompt != nil })
	pj.promptView()
	pj.dispatch(zp.TextChanged{ID: "rexprompt.query", Text: filepath.Join(remote, "*.txt")})
	pj.dispatch(zp.Submit{ID: "rexprompt.query"})
	pump(t, pj, "the copy", func() bool { return read(filepath.Join(back, "l.txt")) == "local" && len(pj.copies) == 0 })
	if read(filepath.Join(back, "r.txt")) != "remote" {
		t.Fatal("not both")
	}

	// A failure is said.
	pj.copyFromRex(s, p, filepath.Join(remote, "nothing"), back, nil)
	failed := func() *noteToast {
		for _, n := range pj.notes {
			if n.kind == zp.ToastError {
				return n
			}
		}
		return nil
	}
	pump(t, pj, "the failure", func() bool { return failed() != nil })
	if n := failed(); n.title != "Copy failed" || n.timeout != 0 {
		t.Fatalf("failure %+v", n)
	}
	pj.dispatch(zp.ToastAction{ID: "toasts", Key: failed().key, Action: "dismiss"})
	if failed() != nil {
		t.Fatal("not dismissed")
	}
}
