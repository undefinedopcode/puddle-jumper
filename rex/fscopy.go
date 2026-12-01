package rex

import (
	"archive/tar"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/sys/unix"
)

// Copying files to and from a server, as `rex cp` does (atlantis's
// docs/protocol.md, "The fs block", revision 23): a detached fs block in
// the session, one of its two methods, a plain PAX tar over a
// rex.data.bytes.v1 stream, then the block closed.
//
// Upload sends local files and directories to a path there, by cp's rules
// on the server. Download unpacks what the server sends beside where it
// goes, treating the tar as hostile, and only then moves each top-level
// entry in, never over anything: a name that's taken gets " (2)", " (3)"…

// BytesProtocol is the data channel's subprotocol for byte streams.
const BytesProtocol = "rex.data.bytes.v1"

// FSFlavor is the fs block's flavor.
const FSFlavor = "com.superlogical.fs.fs"

const chunkSize = 64 << 10

// Progress is told the bytes copied so far, of total.
type Progress func(done, total int64)

// ErrCancelled: the copy's context ended.
var ErrCancelled = errors.New("cancelled")

// Upload copies local paths to dest on the server (relative to workingDir
// there, else home; "" is workingDir), by cp's rules: into a directory
// that's there, else one path onto that name. It returns where they went,
// absolute.
func Upload(ctx context.Context, c *Conn, session, workingDir, dest string, paths []string, progress Progress) (string, error) {
	entries, roots, size, err := collect(paths)
	if err != nil {
		return "", err
	}
	block, err := openFSBlock(ctx, c, session, workingDir)
	if err != nil {
		return "", err
	}
	defer closeFSBlock(c, session, block)
	args := Object{"ref": "upload:" + newID(), "roots": roots, "entries": len(entries), "size": size}
	if dest != "" {
		args["path"] = dest
	}
	r, err := fsMethod(ctx, c, session, block, "upload_begin", args)
	if err != nil {
		return "", err
	}
	where, _ := r["path"].(string)
	ws, err := bytesStream(ctx, c, r)
	if err != nil {
		return "", err
	}
	defer ws.CloseNow()
	// The server's output ends at once; its close says how it went.
	closed := make(chan error, 1)
	go func() {
		for {
			if _, _, err := ws.Read(context.Background()); err != nil {
				closed <- err
				return
			}
		}
	}()
	// A write failing is the stream closing: the server's close says why.
	why := func(err error) error {
		select {
		case cerr := <-closed:
			return lostStream(cerr, true)
		case <-time.After(2 * time.Second):
			return lostStream(err, true)
		}
	}
	w := &msgWriter{ctx: ctx, ws: ws, total: size, progress: progress}
	if err := sendTar(w, entries); err != nil {
		var local *localErr
		switch {
		case ctx.Err() != nil:
			return "", ErrCancelled
		case errors.As(err, &local):
			return "", local.err // the server throws away what it has
		}
		return "", why(err)
	}
	if err := ws.Write(ctx, websocket.MessageBinary, nil); err != nil {
		if ctx.Err() != nil {
			return "", ErrCancelled
		}
		return "", why(err)
	}
	select {
	case err = <-closed:
	case <-ctx.Done():
		return "", ErrCancelled
	}
	if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		return "", lostStream(err, true)
	}
	if progress != nil {
		progress(size, size)
	}
	return where, nil
}

// Download copies remote paths (relative to workingDir there, else home;
// filepath.Match patterns allowed; directories with all they hold) into
// localDir, never over anything there. It returns the paths made.
func Download(ctx context.Context, c *Conn, session, workingDir string, remote []string, localDir string, progress Progress) ([]string, error) {
	if st, err := os.Stat(localDir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s isn't a folder here", localDir)
	}
	block, err := openFSBlock(ctx, c, session, workingDir)
	if err != nil {
		return nil, err
	}
	defer closeFSBlock(c, session, block)
	ps := make([]any, len(remote))
	for i, p := range remote {
		ps[i] = p
	}
	r, err := fsMethod(ctx, c, session, block, "download_begin", Object{"ref": "download:" + newID(), "paths": ps, "recursive": true})
	if err != nil {
		return nil, err
	}
	num := func(k string) int64 { f, _ := r[k].(float64); return int64(f) }
	want := announced{roots: num("roots"), entries: num("entries"), size: num("size")}
	// Unpacked beside where it goes, so each entry moves in whole.
	stage, err := os.MkdirTemp(localDir, ".puddle-jumper-copy-")
	if err != nil {
		return nil, fmt.Errorf("%s: can't write there", localDir)
	}
	defer os.RemoveAll(stage)
	ws, err := bytesStream(ctx, c, r)
	if err != nil {
		return nil, err
	}
	defer ws.CloseNow()
	// Nothing to send: this side's output ends at once.
	if err := ws.Write(ctx, websocket.MessageBinary, nil); err != nil {
		return nil, lostStream(err, false)
	}
	pr, pw := io.Pipe()
	// The stream's error, or nil once the server's output ended (or this
	// side stopped reading).
	ended := make(chan error, 1)
	var stopped atomic.Bool
	go func() {
		var got int64
		for {
			_, b, err := ws.Read(ctx)
			if err != nil {
				if stopped.Load() { // before the pipe hears of it
					err = nil
				}
				pw.CloseWithError(err)
				ended <- err
				return
			}
			if len(b) == 0 { // the end of its output
				pw.Close()
				ended <- nil
				return
			}
			if _, err := pw.Write(b); err != nil {
				ended <- nil // unpacking stopped
				return
			}
			if got += int64(len(b)); progress != nil {
				progress(min(got, want.size), want.size)
			}
		}
	}()
	meta, uerr := unpackTar(pr, stage, want)
	pr.CloseWithError(errors.New("unpacked"))
	if uerr != nil {
		stopped.Store(true)
		ws.CloseNow()
	}
	serr := <-ended
	switch {
	case ctx.Err() != nil:
		return nil, ErrCancelled
	case serr != nil:
		return nil, lostStream(serr, false)
	case uerr != nil:
		return nil, fmt.Errorf("the server sent something this client won't unpack: %w", uerr)
	}
	var placed []string
	for _, root := range meta.roots {
		to, err := placeNew(filepath.Join(stage, root), localDir, root)
		if err != nil {
			return placed, err
		}
		placed = append(placed, to)
	}
	for _, d := range meta.dirs { // deepest first
		at, ok := movedTo(d.rel, meta.roots, placed)
		if ok {
			os.Chmod(at, d.perm)
			os.Chtimes(at, d.mod, d.mod)
		}
	}
	if progress != nil {
		progress(want.size, want.size)
	}
	return placed, nil
}

// movedTo is where a staged directory went.
func movedTo(rel string, roots, placed []string) (string, bool) {
	first, rest, _ := strings.Cut(rel, "/")
	for i, r := range roots {
		if r == first && i < len(placed) {
			return filepath.Join(placed[i], filepath.FromSlash(rest)), true
		}
	}
	return "", false
}

// placeNew moves from into dir as name, or "name (2).ext"… if that's
// taken; never over anything, even something that appears meanwhile.
func placeNew(from, dir, name string) (string, error) {
	stem, ext := name, ""
	if i := strings.LastIndex(name, "."); i > 0 {
		stem, ext = name[:i], name[i:]
	}
	for n := 1; n < 10000; n++ {
		try := name
		if n > 1 {
			try = stem + " (" + strconv.Itoa(n) + ")" + ext
		}
		to := filepath.Join(dir, try)
		err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
		if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) {
			// A filesystem without it: checked, then moved.
			if _, lerr := os.Lstat(to); lerr == nil {
				continue
			}
			err = os.Rename(from, to)
		}
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("%s: can't put it in place: %w", to, err)
		}
		return to, nil
	}
	return "", fmt.Errorf("%s: every name is taken", filepath.Join(dir, name))
}

// lostStream says why a copy's stream ended badly.
func lostStream(err error, upload bool) error {
	switch websocket.CloseStatus(err) {
	case 4006:
		if upload {
			return errors.New("the server refused the copy: a file would have replaced a directory or a directory a file, or the copy broke one of the server's rules (its log says which); nothing was changed")
		}
		return errors.New("the server stopped the copy: it broke one of the server's rules")
	case websocket.StatusInternalError:
		if upload {
			return errors.New("the server couldn't write the files (its log says why); nothing was changed")
		}
		return errors.New("the server couldn't read the files (its log says why)")
	case websocket.StatusNormalClosure:
		return errors.New("the server ended the copy before it was done")
	}
	return fmt.Errorf("the connection was lost: %w", err)
}

// openFSBlock makes the session's fs block.
func openFSBlock(ctx context.Context, c *Conn, session, workingDir string) (string, error) {
	opts := Object{}
	if workingDir != "" {
		opts["working_dir"] = workingDir
	}
	r, _, err := c.Create(ctx, "session.new_block", Object{"session_id": session, "flavor": FSFlavor,
		"options": opts, "label": "PuddleJumper copy"})
	if err != nil {
		msg := err.Error()
		switch {
		case ctx.Err() != nil:
			return "", ErrCancelled
		case strings.Contains(msg, "flavor"):
			return "", errors.New("the server can't copy files (it has no fs block: an older server, or one started with --no-fs)")
		case strings.Contains(msg, "working_dir"):
			return "", fmt.Errorf("%s isn't a directory on the server", workingDir)
		}
		return "", err
	}
	id, _ := r["block_id"].(string)
	if id == "" {
		return "", errors.New("the server made no block for the copy")
	}
	return id, nil
}

func closeFSBlock(c *Conn, session, block string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c.Call(ctx, "block.close", Object{"session_id": session, "block_id": block})
}

func fsMethod(ctx context.Context, c *Conn, session, block, method string, args Object) (Object, error) {
	r, err := c.Call(ctx, "block.method", Object{"session_id": session, "block_id": block, "method": method, "args": args})
	if ctx.Err() != nil {
		return nil, ErrCancelled
	}
	return r, err
}

// bytesStream opens the byte stream a ticket is for.
func bytesStream(ctx context.Context, c *Conn, r Object) (*websocket.Conn, error) {
	tk, _ := r["ticket"].(string)
	ticket, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(tk, "="))
	if err != nil || len(ticket) != 16 {
		return nil, errors.New("the server gave no ticket for the copy")
	}
	hctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ws, err := c.DialStream(hctx, BytesProtocol)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ErrCancelled
		}
		return nil, err
	}
	if err := ws.Write(hctx, websocket.MessageBinary, append([]byte{1}, ticket...)); err != nil {
		ws.CloseNow()
		return nil, err
	}
	_, w, err := ws.Read(hctx)
	switch {
	case err != nil:
		ws.CloseNow()
		if ctx.Err() != nil {
			return nil, ErrCancelled
		}
		return nil, err
	case len(w) >= 2 && w[0] == 0x82:
		ws.CloseNow()
		return nil, fmt.Errorf("the server refused the copy's stream (reason %d)", w[1])
	case len(w) != 32 || w[0] != 0x81:
		ws.CloseNow()
		return nil, errors.New("the server's stream didn't start as it should")
	}
	ws.SetReadLimit(4 << 20)
	return ws, nil
}

func newID() string {
	var b [16]byte
	rand.Read(b[:])
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// ---------------------------------------------------------------- send --

// entry is something an upload sends.
type entry struct {
	path, name string // here, and in the tar
	mode       fs.FileMode
	size       int64
	mod        time.Time
	link       string
}

// collect is what sending paths puts in the tar: each a top-level entry
// named by its last part (a named link followed), a directory with all it
// holds (links in it as links; devices, FIFOs and sockets skipped).
func collect(paths []string) (es []entry, roots int, size int64, err error) {
	byName := map[string]string{}
	for _, given := range paths {
		p, err := filepath.Abs(given)
		if err != nil {
			return nil, 0, 0, err
		}
		name := filepath.Base(p)
		if name == "/" || name == "." {
			return nil, 0, 0, fmt.Errorf("%s can't be copied as a whole", given)
		}
		fi, err := os.Stat(p)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("%s: no such file or folder", given)
		}
		if !fi.Mode().IsRegular() && !fi.IsDir() {
			return nil, 0, 0, fmt.Errorf("%s isn't a file or a folder, so it can't be copied", given)
		}
		if other, ok := byName[name]; ok {
			return nil, 0, 0, fmt.Errorf("%s has the same name as %s, so one would replace the other", given, other)
		}
		byName[name] = given
		roots++
		var add func(p, rel string, fi fs.FileInfo) error
		add = func(p, rel string, fi fs.FileInfo) error {
			m := fi.Mode()
			e := entry{path: p, name: rel, mode: m, mod: fi.ModTime()}
			switch {
			case m.IsRegular():
				e.size = fi.Size()
				size += e.size
			case m&fs.ModeSymlink != 0:
				l, err := os.Readlink(p)
				if err != nil {
					return err
				}
				e.link = l
			case !m.IsDir():
				return nil // a device, FIFO or socket
			}
			es = append(es, e)
			if !m.IsDir() {
				return nil
			}
			ds, err := os.ReadDir(p)
			if err != nil {
				return err
			}
			sort.Slice(ds, func(i, j int) bool { return ds[i].Name() < ds[j].Name() })
			for _, d := range ds {
				cp := filepath.Join(p, d.Name())
				cfi, err := os.Lstat(cp)
				if err != nil {
					return err
				}
				if err := add(cp, path.Join(rel, d.Name()), cfi); err != nil {
					return err
				}
			}
			return nil
		}
		if err := add(p, name, fi); err != nil {
			return nil, 0, 0, err
		}
	}
	return es, roots, size, nil
}

// sendTar writes the entries as a tar.
func sendTar(w *msgWriter, es []entry) error {
	tw := tar.NewWriter(w)
	for _, e := range es {
		h := &tar.Header{Name: e.name, Mode: int64(e.mode.Perm()), ModTime: e.mod.Truncate(time.Second), Format: tar.FormatPAX}
		switch {
		case e.mode.IsDir():
			h.Typeflag, h.Name = tar.TypeDir, e.name+"/"
		case e.mode&fs.ModeSymlink != 0:
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		default:
			h.Typeflag, h.Size = tar.TypeReg, e.size
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		f, err := os.Open(e.path)
		if err != nil {
			return &localErr{err}
		}
		n, err := io.Copy(tw, &fileReader{io.LimitReader(f, e.size)})
		f.Close()
		if err != nil {
			var local *localErr
			if errors.As(err, &local) {
				return err
			}
			return err // the stream
		}
		if n < e.size {
			return &localErr{fmt.Errorf("%s shrank while it was copied", e.path)}
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return w.Flush()
}

// localErr is a file here that couldn't be read.
type localErr struct{ err error }

func (e *localErr) Error() string { return e.err.Error() }

// fileReader marks a file's read errors as this side's.
type fileReader struct{ r io.Reader }

func (f *fileReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if err != nil && err != io.EOF {
		err = &localErr{err}
	}
	return n, err
}

// msgWriter sends what's written in binary messages of up to chunkSize
// bytes, counting them.
type msgWriter struct {
	ctx         context.Context
	ws          *websocket.Conn
	buf         []byte
	sent, total int64
	progress    Progress
	told        time.Time
}

func (w *msgWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		k := min(chunkSize-len(w.buf), len(p))
		w.buf = append(w.buf, p[:k]...)
		p = p[k:]
		if len(w.buf) == chunkSize {
			if err := w.Flush(); err != nil {
				return 0, err
			}
		}
	}
	return n, nil
}

func (w *msgWriter) Flush() error {
	if len(w.buf) == 0 {
		return nil
	}
	err := w.ws.Write(w.ctx, websocket.MessageBinary, w.buf)
	w.sent += int64(len(w.buf))
	w.buf = w.buf[:0]
	if w.progress != nil && time.Since(w.told) > 100*time.Millisecond {
		w.told = time.Now()
		w.progress(min(w.sent, w.total), w.total)
	}
	return err
}

// ------------------------------------------------------------- receive --

// announced is what download_begin said the tar holds.
type announced struct{ roots, entries, size int64 }

type dirMeta struct {
	rel  string
	perm fs.FileMode
	mod  time.Time
}

type unpacked struct {
	roots []string
	dirs  []dirMeta // deepest first
}

// tailReader keeps the last 1024 bytes read: a tar's end marker.
type tailReader struct {
	r    io.Reader
	tail []byte
}

func (t *tailReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.tail = append(t.tail, p[:n]...)
	if len(t.tail) > 1024 {
		t.tail = t.tail[len(t.tail)-1024:]
	}
	return n, err
}

func (t *tailReader) endMarker() bool {
	if len(t.tail) < 1024 {
		return false
	}
	for _, c := range t.tail {
		if c != 0 {
			return false
		}
	}
	return true
}

// unpackTar writes a tar into stage, treating it as hostile: absolute or
// ".." names, a name twice, hard links, devices and other kinds, writing
// through a link the tar made, an entry before its directory, more than
// was announced, and a tar without its end marker are refused.
func unpackTar(r io.Reader, stage string, want announced) (*unpacked, error) {
	tr := &tailReader{r: r}
	rd := tar.NewReader(tr)
	seen := map[string]bool{}
	dirs := map[string]bool{}
	links := map[string]bool{}
	meta := &unpacked{}
	var entries, size int64
	for {
		h, err := rd.Next()
		if err == io.EOF {
			if !tr.endMarker() {
				return nil, errors.New("the tar has no end marker: it was cut short")
			}
			break
		}
		if err != nil {
			return nil, fmt.Errorf("a malformed tar: %w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := strings.TrimSuffix(h.Name, "/")
		if name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") {
			return nil, fmt.Errorf("the tar names %q", h.Name)
		}
		parts := strings.Split(name, "/")
		for _, part := range parts {
			if part == "" || part == "." || part == ".." {
				return nil, fmt.Errorf("the tar names %q", h.Name)
			}
		}
		if seen[name] {
			return nil, fmt.Errorf("the tar names %q twice", name)
		}
		seen[name] = true
		for i := 1; i < len(parts); i++ {
			prefix := strings.Join(parts[:i], "/")
			if links[prefix] {
				return nil, fmt.Errorf("%q would be written through the symbolic link %q", name, prefix)
			}
			if !dirs[prefix] {
				return nil, fmt.Errorf("%q comes before its directory %q", name, prefix)
			}
		}
		if entries++; entries > want.entries {
			return nil, fmt.Errorf("the tar holds more than the %d entries announced", want.entries)
		}
		if len(parts) == 1 {
			if int64(len(meta.roots)) >= want.roots {
				return nil, fmt.Errorf("the tar holds more than the %d top-level entries announced", want.roots)
			}
			meta.roots = append(meta.roots, name)
		}
		target := filepath.Join(stage, filepath.FromSlash(name))
		perm := fs.FileMode(h.Mode) & 0o777
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.Mkdir(target, 0o700); err != nil {
				return nil, err
			}
			dirs[name] = true
			meta.dirs = append(meta.dirs, dirMeta{rel: name, perm: perm, mod: h.ModTime})
		case tar.TypeReg, tar.TypeRegA:
			if size += h.Size; size > want.size {
				return nil, fmt.Errorf("the tar holds more than the %d bytes announced", want.size)
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY|unix.O_NOFOLLOW, 0o600)
			if err != nil {
				return nil, err
			}
			_, err = io.Copy(out, rd)
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				if errors.Is(err, io.ErrUnexpectedEOF) {
					return nil, fmt.Errorf("the tar was cut short in %q", name)
				}
				return nil, err
			}
			os.Chmod(target, perm)
			os.Chtimes(target, h.ModTime, h.ModTime)
		case tar.TypeSymlink:
			if h.Linkname == "" {
				return nil, fmt.Errorf("the symbolic link %q leads nowhere", name)
			}
			if err := os.Symlink(h.Linkname, target); err != nil {
				return nil, err
			}
			links[name] = true
		case tar.TypeLink:
			return nil, fmt.Errorf("the tar holds a hard link, %q", name)
		default:
			return nil, fmt.Errorf("the tar holds %q, which is not a file, directory or symbolic link", name)
		}
	}
	if len(meta.roots) == 0 {
		return nil, errors.New("the tar holds nothing")
	}
	// Directories' own permissions go on last, deepest first (a read-only
	// one would refuse what goes in it).
	sort.SliceStable(meta.dirs, func(i, j int) bool {
		return strings.Count(meta.dirs[i].rel, "/") > strings.Count(meta.dirs[j].rel, "/")
	})
	return meta, nil
}
