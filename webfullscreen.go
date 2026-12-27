package main

import (
	"time"

	zp "github.com/undefinedopcode/zeropoint"
)

// A page's element in fullscreen (requestFullscreen): its web pane fills
// the window, with no tabs, bars or other panes, and the window fills the
// screen. The page leaving fullscreen puts it all back; so does the
// window leaving fullscreen some other way (the compositor's key), which
// the page is told of.
type webFull struct {
	pane  *pane // the pane whose page is fullscreen (nil: none)
	setFS bool  // the window went fullscreen for it (and goes back)
	winFS bool  // the window is fullscreen, as last told
}

// webFullscreenEvent handles a page's fullscreen asks, and the window's
// state; it reports whether ev was one of the former.
func (pj *jumper) webFullscreenEvent(ev zp.Event) bool {
	switch e := ev.(type) {
	case zp.WebFullscreen:
		_, p, _ := pj.webPaneOf(e.ID)
		if p == nil {
			return false
		}
		if e.On {
			if pj.full.pane != nil && pj.full.pane != p {
				pj.full.pane.web.z.ExitFullscreen()
			}
			pj.full.pane = p
			if !pj.full.winFS && !pj.full.setFS {
				pj.full.setFS = true
				if pj.win != nil {
					pj.win.SetFullscreen(true)
				}
			}
			pj.focusTo = p.id
			return true
		}
		if pj.full.pane == p {
			pj.endWebFull(false)
		}
		return true
	case zp.WebPointerLock:
		if e.On {
			pj.addNote(noteToast{title: "Press Esc to show your pointer", timeout: 4 * time.Second})
		}
		return true
	case zp.WindowState:
		was := pj.full.winFS
		pj.full.winFS = e.Fullscreen
		if was && !e.Fullscreen && pj.full.pane != nil {
			// (left another way: the page leaves too)
			pj.full.setFS = false
			pj.endWebFull(true)
		}
	}
	return false
}

// endWebFull puts the window back from a page's fullscreen; tell: the
// page is told to leave it too.
func (pj *jumper) endWebFull(tell bool) {
	p := pj.full.pane
	pj.full.pane = nil
	if tell && p != nil && p.web != nil {
		p.web.z.ExitFullscreen()
	}
	if pj.full.setFS {
		pj.full.setFS = false
		if pj.win != nil {
			pj.win.SetFullscreen(false)
		}
	}
	if p != nil {
		pj.focusTo = p.id
	}
}

// webFullView is the layer over the window while a page is fullscreen
// (nil: none is, or its pane has gone); its pane shows nothing then.
func (pj *jumper) webFullView() *zp.El {
	p := pj.full.pane
	if p == nil {
		return nil
	}
	if _, _, q := pj.paneOf(p.id); q != p || p.web == nil {
		pj.endWebFull(false)
		return nil
	}
	view := zp.WebView(pj.theme, p.id, p.web.z).Grow(1).H(zp.Px(0))
	return zp.Col(view).Grow(1).Bg(zp.Color{A: 1})
}
