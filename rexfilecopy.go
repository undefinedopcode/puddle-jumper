package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/desktop"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Copying files to and from a Rex server, as PuddleJumper does
// (rexfilecopy.cpp, MainWindow::copyToRex/copyFromRex):
//
//   - Servers › Copy Files to Server…, Copy Folder to Server… and Copy
//     from Server…; relative paths there start at the pane's directory.
//   - Files dropped on a pane of a server that isn't this computer's are
//     copied to its directory (on this computer's, the path is typed, as
//     for any terminal).
//   - client.file.upload asks here for the files (what leaves this
//     computer is always picked here); client.file.download copies into
//     Downloads, or a folder asked for. client.url.open of a file:// on a
//     remote server copies it to Downloads, then opens it.
//
// A copy's progress shows (after a moment) in a box with Cancel; its end
// in the status bar, or a message if it failed.

// fileCopy is a copy under way.
type fileCopy struct {
	id          int
	what        string
	done, total int64
	cancel      context.CancelFunc
	shown       bool // past its first moment
}

// copyFailed is a copy's failure, shown until dismissed.
type copyFailed struct{ what, err string }

// rexOfPane is the session a Rex pane is from.
func (pj *jumper) rexOfPane(p *pane) *rexSession {
	if p == nil || !p.inRex {
		return nil
	}
	for _, s := range pj.rex {
		if p.rexBlock != "" && s.panes[p.rexBlock] == p {
			return s
		}
	}
	return nil
}

// dropsUpload reports whether files dropped on a pane are copied to its
// server: a Rex pane of a server that isn't this computer's.
func (pj *jumper) dropsUpload(p *pane) bool {
	s := pj.rexOfPane(p)
	return s != nil && !s.isLocal()
}

// paneDir asks the server for a pane's directory ("" if it doesn't say).
func (s *rexSession) paneDir(p *pane, done func(dir string)) {
	c := s.conn
	if c == nil || p == nil || p.rexBlock == "" {
		done("")
		return
	}
	block, session := p.rexBlock, s.id
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r, err := c.Call(ctx, "com.superlogical.terminal.pwd", rex.Object{"session_id": session, "block_id": block, "args": rex.Object{}})
		dir := ""
		if err == nil {
			dir, _ = r["pwd"].(string)
			if strings.HasPrefix(dir, "file:") { // OSC 7's URL
				if u, err := url.Parse(dir); err == nil {
					dir = u.Path
				} else {
					dir = ""
				}
			}
		}
		s.pj.post(func() { done(dir) })
	}()
}

func itemsText(n int) string {
	if n == 1 {
		return "1 item"
	}
	return strconv.Itoa(n) + " items"
}

// copyToRex copies local paths to the session's server: to dest (relative
// to the pane's directory), else the pane's directory; ask asks for the
// folder first.
func (pj *jumper) copyToRex(s *rexSession, p *pane, paths []string, ask bool, dest string) {
	s.paneDir(p, func(dir string) {
		host := rexDisplay(s.addr)
		start := func(dest string) {
			what := "Copying " + itemsText(len(paths)) + " to " + host + "…"
			if len(paths) == 1 {
				what = "Copying " + filepath.Base(paths[0]) + " to " + host + "…"
			}
			pj.startCopy(s, what, func(ctx context.Context, c *rex.Conn, progress rex.Progress) (string, error) {
				where, err := rex.Upload(ctx, c, s.id, dir, dest, paths, progress)
				return "Copied " + itemsText(len(paths)) + " to " + host + ":" + where, err
			})
		}
		if !ask {
			start(dest)
			return
		}
		value, from := "~/", "the home folder"
		if dir != "" {
			value, from = strings.TrimSuffix(dir, "/")+"/", dir
		}
		pj.askText(fmt.Sprintf("Copy %s to this folder on %s (relative paths start at %s)", itemsText(len(paths)), host, from),
			value, "Copy Here", func(text string) { start(strings.TrimSpace(text)) })
	})
}

// copyFromRex copies a path on the session's server (asked for if "") into
// localDir (asked for if ""); then, if set, is told the paths made.
func (pj *jumper) copyFromRex(s *rexSession, p *pane, given, localDir string, then func(placed []string)) {
	s.paneDir(p, func(dir string) {
		host := rexDisplay(s.addr)
		start := func(remote, local string) {
			pj.startCopy(s, "Copying "+remote+" from "+host+"…", func(ctx context.Context, c *rex.Conn, progress rex.Progress) (string, error) {
				placed, err := rex.Download(ctx, c, s.id, dir, []string{remote}, local, progress)
				if err != nil {
					return "", err
				}
				if then != nil {
					pj.post(func() { then(placed) })
				}
				if len(placed) == 1 {
					return "Copied to " + placed[0], nil
				}
				return "Copied " + itemsText(len(placed)) + " into " + local, nil
			})
		}
		into := func(remote string) {
			if localDir != "" {
				start(remote, localDir)
				return
			}
			go func() {
				ps, err := desktop.OpenFiles(context.Background(), desktop.FileDialog{Title: "Copy into Folder",
					AcceptLabel: "Copy Here", Directory: true, Folder: downloadsDir()})
				if err == nil && len(ps) == 1 {
					pj.post(func() { start(remote, ps[0]) })
				}
			}()
		}
		if given != "" {
			into(given)
			return
		}
		from := "the home folder"
		if dir != "" {
			from = dir
		}
		pj.askText(fmt.Sprintf("A file or folder on %s to copy here; * and ? match names, and relative paths start at %s", host, from),
			"", "Copy", func(text string) {
				if text = strings.TrimSpace(text); text != "" {
					into(text)
				}
			})
	})
}

// startCopy runs a copy, its progress shown, its end said.
func (pj *jumper) startCopy(s *rexSession, what string, run func(context.Context, *rex.Conn, rex.Progress) (string, error)) {
	c := s.conn
	if c == nil || s.ended {
		pj.copyErr = &copyFailed{what: what, err: "not connected to the server"}
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	pj.copyGen++
	fc := &fileCopy{id: pj.copyGen, what: what, cancel: cancel}
	pj.copies = append(pj.copies, fc)
	pj.showStatus(what, 0)
	// The box shows only if it takes a while.
	time.AfterFunc(800*time.Millisecond, func() { pj.post(func() { fc.shown = true }) })
	var told time.Time
	progress := func(done, total int64) {
		if time.Since(told) < 100*time.Millisecond && done < total {
			return
		}
		told = time.Now()
		pj.post(func() { fc.done, fc.total = done, total })
	}
	go func() {
		said, err := run(ctx, c, progress)
		pj.post(func() {
			cancel()
			for i, x := range pj.copies {
				if x == fc {
					pj.copies = append(pj.copies[:i], pj.copies[i+1:]...)
					break
				}
			}
			switch {
			case err == nil:
				pj.showStatus(said, 8*time.Second)
			case errors.Is(err, rex.ErrCancelled):
				pj.showStatus("Copy cancelled", 4*time.Second)
			default:
				pj.showStatus("", 0)
				pj.copyErr = &copyFailed{what: what, err: err.Error()}
			}
		})
	}()
}

// askText asks a line of text, as a prompt; done gets it unless cancelled.
func (pj *jumper) askText(title, value, confirm string, done func(string)) {
	if pj.prompt != nil {
		pj.showStatus("Answer the open question first", 4*time.Second)
		return
	}
	pj.prompt = &rexPrompt{title: title, query: value, confirm: confirm, local: func(a rex.Object) {
		if t, ok := a["text"].(string); ok {
			done(t)
		}
	}}
}

// copiesView is the copies' progress, at the bottom right, and a failure's
// message.
func (pj *jumper) copiesView() []*zp.El {
	t := pj.theme
	var boxes []*zp.El
	for _, fc := range pj.copies {
		if !fc.shown {
			continue
		}
		frac := 0.0
		if fc.total > 0 {
			frac = float64(fc.done) / float64(fc.total)
		}
		boxes = append(boxes, zp.Col(
			zp.Text(fc.what).Ellipsis().MinW(zp.Px(0)),
			zp.Row(zp.ProgressBar(t, frac).Grow(1),
				zp.Button(t, "copy."+strconv.Itoa(fc.id)+".cancel", "Cancel")).Gap(10).Align(zp.Center),
		).Gap(8).Padding(12).W(zp.Px(360)).Bg(t.Surface).Radius(10).Border(1, t.Border).
			Shadow(zp.Shadow{Y: 4, Blur: 16, Color: zp.Hex("#000000").WithAlpha(0.35)}))
	}
	layers := []*zp.El{}
	if len(boxes) > 0 {
		layers = append(layers, zp.Col(boxes...).Gap(8).Place(zp.End, zp.End).Margin(0, 16, 40, 0))
	}
	m := zp.Message{Title: "Copy Failed", Buttons: []zp.MessageButton{{ID: "copyfail.ok", Label: "OK", Kind: zp.ButtonPrimary, Default: true}}}
	if f := pj.copyErr; f != nil {
		m.Text = strings.TrimSuffix(f.what, "…")
		m.Detail = f.err
	}
	return append(layers, zp.MessageBox(t, "copyfail", pj.copyErr != nil, m))
}

// copyEvent handles the copies' buttons, and files dropped on a remote
// server's pane.
func (pj *jumper) copyEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.Click:
		if e.ID == "copyfail" || e.ID == "copyfail.ok" {
			pj.copyErr = nil
			pj.refocus()
			return true
		}
		if rest, ok := strings.CutPrefix(e.ID, "copy."); ok && strings.HasSuffix(rest, ".cancel") {
			id, _ := strconv.Atoi(strings.TrimSuffix(rest, ".cancel"))
			for _, fc := range pj.copies {
				if fc.id == id {
					fc.cancel()
				}
			}
			return true
		}
	case zp.Dropped:
		_, _, p := pj.paneOf(e.ID)
		if p == nil || !pj.dropsUpload(p) {
			return false
		}
		var paths []string
		for _, f := range e.Files {
			if filepath.IsAbs(f) {
				paths = append(paths, f)
			}
		}
		if len(paths) > 0 {
			pj.copyToRex(pj.rexOfPane(p), p, paths, false, "")
		}
		return true
	}
	return false
}

// copyMenu are Servers' copy items, for the current Rex session.
func (pj *jumper) copyMenu(s *rexSession, item func(id, label string, run func()) zp.MenuBarItem) []zp.MenuBarItem {
	pick := func(title string, dir bool) {
		p := pj.focused()
		go func() {
			ps, err := desktop.OpenFiles(context.Background(), desktop.FileDialog{Title: title, AcceptLabel: "Copy",
				Multiple: !dir, Directory: dir})
			if err == nil && len(ps) > 0 {
				pj.post(func() { pj.copyToRex(s, p, ps, true, "") })
			}
		}()
	}
	return []zp.MenuBarItem{
		item("srv.copyto", "Copy &Files to Server…", func() { pick("Copy Files to Server", false) }),
		item("srv.copydir", "Copy F&older to Server…", func() { pick("Copy Folder to Server", true) }),
		item("srv.copyfrom", "Copy from Ser&ver…", func() { pj.copyFromRex(s, pj.focused(), "", "", nil) }),
	}
}

// fileAction is client.file.upload and client.file.download.
func (pj *jumper) fileAction(name string, args map[string]any, p *pane, from *rexSession) error {
	if from == nil {
		return fmt.Errorf("%s needs a Rex session to copy with", name)
	}
	str := func(k string) string { s, _ := args[k].(string); return strings.TrimSpace(s) }
	if name == "client.file.download" {
		path := str("path")
		if path == "" {
			return errors.New("client.file.download needs a path")
		}
		local := ""
		if ask, _ := args["ask"].(bool); !ask {
			local = downloadsDir()
		}
		// After answering: the folder may be asked for.
		pj.post(func() { pj.copyFromRex(from, p, path, local, nil) })
		return nil
	}
	to, where := str("to"), pj.source(p, from)
	host := rexDisplay(from.addr)
	if to != "" {
		host += ":" + to
	}
	go func() {
		ps, err := desktop.OpenFiles(context.Background(), desktop.FileDialog{
			Title: where + " asks for files to copy to " + host, AcceptLabel: "Copy", Multiple: true})
		if err == nil && len(ps) > 0 {
			pj.post(func() { pj.copyToRex(from, p, ps, false, to) })
		}
	}()
	return nil
}

// downloadAndOpen copies a file on the server into Downloads and opens
// it.
func (pj *jumper) downloadAndOpen(from *rexSession, path string) error {
	pj.post(func() {
		pj.copyFromRex(from, nil, path, downloadsDir(), func(placed []string) {
			if len(placed) != 1 {
				return
			}
			open := pj.browser
			if open == nil {
				open = openBrowser
			}
			if open((&url.URL{Scheme: "file", Path: placed[0]}).String()) != nil {
				pj.showStatus("Copied to "+placed[0]+", but this computer has no app to open it", 8*time.Second)
			}
		})
	})
	return nil
}

// downloadsDir is the Downloads folder (made if need be), else home.
func downloadsDir() string {
	home, _ := os.UserHomeDir()
	dir := os.Getenv("XDG_DOWNLOAD_DIR")
	if dir == "" {
		dir = filepath.Join(home, "Downloads")
	}
	if os.MkdirAll(dir, 0o755) != nil {
		return home
	}
	return dir
}
