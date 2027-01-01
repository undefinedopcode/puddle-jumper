package main

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Block owners and clipboard writes, as PuddleJumper has them.
//
// When several clients show a block, it takes its owner's size: a pane
// whose block another client owns shows that size ("Following another
// client · W×H"), cut off or with room to spare, until typing in it (or
// moving to it) takes it over (session.own_block, take). Attaching asks
// for every block no one owns, and a place in line for the rest
// (request).
//
// A program's clipboard write (OSC 52, which the server decodes:
// clipboard_written) goes on this computer's clipboard only while the app
// is in use: a client left attached on a computer nobody's at leaves that
// one's alone. A large write is read in chunks (clipboard_read).

// following reports whether another client owns a block (and sizes it).
func (s *rexSession) following(block string) bool {
	o := s.owners[block]
	return o != "" && s.clientID != "" && o != s.clientID
}

// ownersFrom reads the blocks' owners, and whether they're available, from
// a view's window.
func (s *rexSession) ownersFrom(w map[string]any) {
	ls, _ := w["layers"].([]any)
	for _, l := range ls {
		lo, _ := l.(map[string]any)
		bs, _ := lo["blocks"].([]any)
		for _, b := range bs {
			bo, _ := b.(map[string]any)
			id, _ := bo["block_id"].(string)
			owner, _ := bo["owner"].(string)
			if id != "" {
				s.setOwner(id, owner)
				s.setAvailability(id, obj(bo["availability"]))
			}
		}
	}
}

// setOwner records a block's owner.
func (s *rexSession) setOwner(block, owner string) {
	if s.owners == nil {
		s.owners = map[string]string{}
	}
	if owner == "" {
		delete(s.owners, block)
	} else {
		s.owners[block] = owner
	}
}

// requestBlocks claims every block no one owns, and joins the line for
// the rest.
func (s *rexSession) requestBlocks() {
	s.ownBlocks(rex.Object{"mode": "request"})
}

// takeBlock makes this client the block's owner: it takes this pane's
// size. Typing in a pane another client sizes does it.
func (s *rexSession) takeBlock(block string) {
	if !s.following(block) || s.taking[block] || !s.attached {
		return
	}
	if s.taking == nil {
		s.taking = map[string]bool{}
	}
	s.taking[block] = true
	s.ownBlocks(rex.Object{"mode": "take", "block_ids": []any{block}}, block)
}

func (s *rexSession) ownBlocks(args rex.Object, taking ...string) {
	c := s.conn
	if c == nil {
		return
	}
	args["session_id"] = s.id
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r, err := c.Call(ctx, "session.own_block", args)
		s.pj.post(func() {
			for _, b := range taking {
				delete(s.taking, b)
			}
			if err != nil {
				log.Printf("puddle-jumper: Rex %s: own_block (%v): %v", s.label, args["mode"], err)
				return
			}
			bs, _ := r["blocks"].([]any)
			for _, b := range bs {
				bo, _ := b.(map[string]any)
				id, _ := bo["block_id"].(string)
				owner, _ := bo["owner"].(string)
				if id != "" {
					s.setOwner(id, owner)
				}
			}
		})
	}()
}

// followNote is what a followed pane's header says.
func (s *rexSession) followNote(p *pane) string {
	if p.rexScreen[0] > 0 {
		return "Following another client · " + strconv.Itoa(p.rexScreen[0]) + "×" + strconv.Itoa(p.rexScreen[1])
	}
	return "Following another client"
}

// ------------------------------------------------------------ clipboard --

// clipboardWritten takes a program's clipboard write, while the app's in
// use.
func (s *rexSession) clipboardWritten(block string, ev map[string]any) {
	if s.panes[block] == nil || !s.pj.winFocused {
		return
	}
	if text, ok := ev["text"].(string); ok {
		s.pj.setClipboard(text)
		return
	}
	// An empty write stores nothing (and has no bytes).
	if n, _ := ev["bytes"].(float64); n > 0 {
		id, _ := ev["id"].(float64)
		s.readClipboard(block, int64(id))
	}
}

// readClipboard reads a large write in chunks, then puts it on the
// clipboard.
func (s *rexSession) readClipboard(block string, id int64) {
	c, session := s.conn, s.id
	if c == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var text []byte
		offset := 0
		for {
			// The server keeps a write for a minute, 16 MiB at most.
			r, err := c.CallBlock(ctx, session, block, "clipboard_read",
				rex.Object{"id": id, "offset": offset, "max_bytes": 0xf0000})
			if err != nil {
				log.Printf("puddle-jumper: Rex clipboard_read: %v", err)
				return
			}
			data, _ := r["data"].(string)
			text = append(text, data...)
			offset += len(data)
			if eof, _ := r["eof"].(bool); eof || data == "" {
				break
			}
		}
		s.pj.post(func() {
			if s.panes[block] != nil {
				s.pj.setClipboard(string(text))
			}
		})
	}()
}

// setClipboard puts text on the clipboard (copyTo instead, in tests).
func (pj *jumper) setClipboard(text string) {
	switch {
	case text == "":
	case pj.copyTo != nil:
		pj.copyTo(text)
	case pj.app != nil:
		pj.app.SetClipboard(text)
	}
}
