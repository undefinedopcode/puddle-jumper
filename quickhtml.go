package main

import (
	"context"
	"io"
	"net/url"
	"path/filepath"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/web"
)

// HTML in Quick View: a page shows rendered by zeropoint's own engine,
// with its style sheets and pictures, as a browser shows it; Source
// shows it as text (the same choice as Markdown's). Only files are
// fetched (a page's web addresses aren't: Quick View doesn't go online
// for a file in a terminal). A link to a file beside it shows that in
// Quick View, with Back; a web link opens the browser.

// isHTML says whether a file's name says it's a web page.
func isHTML(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm", ".xhtml":
		return true
	}
	return false
}

// isPDF says whether a file's name says it's a PDF. The engine shows them
// too: their pages, with text to select and find.
func isPDF(name string) bool { return strings.EqualFold(filepath.Ext(name), ".pdf") }

// fileURL is a local file's URL.
func fileURL(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

// localOnly fetches files, and refuses the rest.
var localOnly = web.FetcherFunc(func(ctx context.Context, r *web.Request) (*web.Response, error) {
	if r.URL.Scheme != "file" {
		return &web.Response{URL: r.URL, Status: 403, Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	return (&web.NetFetcher{}).Fetch(ctx, r)
})

// qvPage starts showing the page Quick View loaded.
func (q *quickView) qvPage() {
	q.webTheme = nil
	q.web = web.NewZero(web.ZeroOptions{
		Fetcher: localOnly,
		Follow:  func(string) bool { return false }, // links are Quick View's (anchors stay in the page)
	})
	q.web.Load(fileURL(q.local))
}

// stopPage stops the page shown, if any.
func (q *quickView) stopPage() {
	if q.web != nil {
		q.web.Close()
		q.web = nil
	}
}

// qvPageLink follows a link in the page: a file as a path beside the
// document (where it is on the pane's computer, not the copy here);
// anything else as written.
func (pj *jumper) qvPageLink(link string) {
	q := &pj.qv
	u, err := url.Parse(link)
	if err == nil && u.Scheme == "file" && q.local != "" {
		rel, err := filepath.Rel(filepath.Dir(q.local), filepath.FromSlash(u.Path))
		if err != nil {
			return
		}
		link = (&url.URL{Path: filepath.ToSlash(rel)}).String()
	}
	pj.qvLink(link)
}

// qvHTML is the page rendered.
func (pj *jumper) qvHTML() *zp.El {
	if q := &pj.qv; q.web != nil && q.webTheme != pj.theme {
		q.web.SetTheme(pj.theme)
		q.web.SetDark(pageDark(pj.theme))
		q.webTheme = pj.theme
	}
	return zp.WebView(pj.theme, "qv.web", pj.qv.web).W(zp.Pct(100)).Grow(1).H(zp.Px(0)).AutoFocus()
}
