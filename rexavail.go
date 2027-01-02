package main

import (
	"log"
	"strings"
	"time"
	"unicode/utf8"

	zp "github.com/undefinedopcode/zeropoint"
)

// A Rex block can be unavailable for a while: a plugin draws it, and the
// plugin has crashed, failed to load, or gone from the server's
// configuration. The server keeps the block but clears its screen, and
// leaves saying why to its clients: the pane shows a note until the block
// is back. Its stream waits meanwhile (rex.Stream).

// blockDown is why a block is unavailable.
type blockDown struct {
	state, reason, message string
	retry                  bool // the server has set a time to try it again
	since                  time.Time
}

// downNoteAfter is how long a block is unavailable before its pane says so:
// a reload restarts a plugin sooner.
const downNoteAfter = 700 * time.Millisecond

// setAvailability takes a block's availability, from a view or an event;
// nil: it's available.
func (s *rexSession) setAvailability(block string, a map[string]any) {
	was := s.down[block]
	if a == nil {
		if was == nil {
			return
		}
		delete(s.down, block)
		if st := s.streams[block]; st != nil {
			st.Retry()
		}
		return
	}
	d := &blockDown{since: time.Now()}
	d.state, _ = a["state"].(string)
	d.reason, _ = a["reason"].(string)
	d.message, _ = a["message"].(string)
	d.retry = a["retry_at"] != nil
	if s.down == nil {
		s.down = map[string]*blockDown{}
	}
	s.down[block] = d
	if was == nil || was.reason != d.reason {
		log.Printf("puddle-jumper: Rex %s: block %s is unavailable: %s (%s)", s.label, block, firstLine(d.message), d.reason)
	}
	if was != nil {
		d.since = was.since
		return
	}
	time.AfterFunc(downNoteAfter, func() { s.pj.post(func() {}) }) // drawn again, with the note
}

// downNow is why a pane's block is unavailable, once it has been for long
// enough to say.
func (s *rexSession) downNow(block string) *blockDown {
	if d := s.down[block]; d != nil && time.Since(d.since) >= downNoteAfter {
		return d
	}
	return nil
}

// text is what a pane says of it: what's wrong, and what happens next.
func (d *blockDown) text() (title, detail string) {
	title = firstLine(d.message)
	if title == "" {
		title = "this block is unavailable"
	}
	_, n := utf8.DecodeRuneInString(title)
	title = strings.ToUpper(title[:n]) + title[n:]
	switch {
	case d.retry:
		detail = "The server will try it again shortly."
	case d.reason == "plugin_failed":
		detail = "The server's log says why. It's tried again when the server's configuration is reloaded."
	case d.reason == "plugin_removed" || d.reason == "creator_missing":
		detail = "The block is kept, and comes back if its plugin does."
	}
	return title, detail
}

// starting reports whether the block is on its way back.
func (d *blockDown) starting() bool {
	return d.state == "starting" || d.reason == "plugin_restarting" || d.reason == "restoring"
}

// downNote is the note over an unavailable block's pane.
func (pj *jumper) downNote(t *zp.Theme, d *blockDown) *zp.El {
	text, detail := d.text()
	title := zp.Text(text).Bold().Wrap()
	if d.starting() {
		title = zp.Row(zp.Spinner(t, 16, ""), title).Gap(10).Align(zp.Center)
	}
	box := zp.Col(title).Gap(6).Padding(14).MaxW(zp.Px(360)).Bg(t.Surface).Radius(10).Border(1, t.Border)
	if detail != "" {
		box.Kids(zp.Text(detail).Size(t.FontSize - 1).Fg(t.TextDim).Wrap())
	}
	return box.Place(zp.Center, zp.Center)
}
