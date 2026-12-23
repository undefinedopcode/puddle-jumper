package main

import (
	"bytes"
	"context"
	"image"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/highlight"
	"github.com/undefinedopcode/zeropoint/markdown"

	"github.com/undefinedopcode/puddle-jumper/rex"
)

// Markdown in Quick View: a README shows rendered, as on the web, with
// Source beside Rendered to see it as text (remembered). Its relative
// images are loaded with it (a server's copied too); a link to another
// file shows that in Quick View, with Back; a web link opens the
// browser.

// isMarkdown says whether a file's name says it's Markdown.
func isMarkdown(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

// qvImageMax and qvImageCount bound the images loaded for a document.
const (
	qvImageMax   = 8 << 20
	qvImageCount = 24
)

var (
	mdImage  = regexp.MustCompile(`!\[[^\]]*\]\(\s*(?:<([^>]+)>|([^)\s]+))(?:\s+"[^"]*")?\s*\)`)
	htmlImg  = regexp.MustCompile(`(?is)<img\b[^>]*?\bsrc\s*=\s*["']([^"']+)["']`)
	refImage = regexp.MustCompile(`(?m)^\s{0,3}\[[^\]]+\]:\s*<?(\S+?)>?(?:\s|$)`)
)

// imageRefs are the relative image sources a document names (and its
// link references', which may be images), each once.
func imageRefs(doc string) []string {
	var out []string
	seen := map[string]bool{}
	for _, re := range []*regexp.Regexp{mdImage, htmlImg, refImage} {
		for _, m := range re.FindAllStringSubmatch(doc, -1) {
			src := m[1]
			if src == "" && len(m) > 2 {
				src = m[2] // <...>'s other form
			}
			if seen[src] || !relative(src) || !looksImage(src) {
				continue
			}
			seen[src] = true
			out = append(out, src)
		}
	}
	if len(out) > qvImageCount {
		out = out[:qvImageCount]
	}
	return out
}

// relative says whether a link is a path beside the document (not a web
// address, an anchor, or data).
func relative(link string) bool {
	if link == "" || strings.HasPrefix(link, "#") {
		return false
	}
	u, err := url.Parse(link)
	return err == nil && u.Scheme == "" && u.Host == ""
}

func looksImage(src string) bool {
	switch strings.ToLower(path.Ext(strings.SplitN(src, "?", 2)[0])) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

// unescape is a link's path: its %-escapes undone, its #fragment and
// ?query left off.
func unescape(link string) string {
	p, _, _ := strings.Cut(link, "#")
	p, _, _ = strings.Cut(p, "?")
	if s, err := url.PathUnescape(p); err == nil {
		p = s
	}
	return p
}

// decodeImage is an image file's picture, or nil.
func decodeImage(file string) *zp.ImageData {
	st, err := os.Stat(file)
	if err != nil || st.Size() > qvImageMax {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return zp.NewImage(img)
}

// localImages loads a document's relative images from dir, where it is.
func localImages(dir, doc string) map[string]*zp.ImageData {
	out := map[string]*zp.ImageData{}
	for _, src := range imageRefs(doc) {
		p := unescape(src)
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, filepath.FromSlash(p))
		}
		if img := decodeImage(p); img != nil {
			out[src] = img
		}
	}
	return out
}

// remoteImages copies a server's document's relative images (from its
// folder there, docDir, relative to the pane's dir) into into, and loads
// them.
func remoteImages(ctx context.Context, c *rex.Conn, session, dir, docDir, doc, into string) map[string]*zp.ImageData {
	out := map[string]*zp.ImageData{}
	for _, src := range imageRefs(doc) {
		if ctx.Err() != nil {
			break
		}
		to, err := os.MkdirTemp(into, "img-")
		if err != nil {
			break
		}
		p := unescape(src)
		if !path.IsAbs(p) {
			p = path.Join(docDir, p)
		}
		placed, err := rex.Download(ctx, c, session, dir, []string{p}, to, func(done, total int64) {})
		if err == nil && len(placed) == 1 {
			if img := decodeImage(placed[0]); img != nil {
				out[src] = img
			}
		}
	}
	return out
}

// qvLink follows a link in a document Quick View shows: a web address
// in the browser; a file beside it in Quick View (Back returns).
func (pj *jumper) qvLink(link string) {
	q := &pj.qv
	if u, err := url.Parse(link); err == nil && (u.Scheme != "" || u.Host != "") {
		open := pj.browser
		if open == nil {
			open = openBrowser
		}
		pj.reportErr(open(link))
		return
	}
	p := unescape(link)
	if p == "" || len(q.items) == 0 {
		return // an anchor the document doesn't have
	}
	if !path.IsAbs(p) {
		p = path.Join(path.Dir(q.items[q.at].path), p)
	}
	q.back = append(q.back, qvPlace{items: q.items, at: q.at})
	q.items, q.at = []qvItem{{path: p}}, 0
	pj.loadQuickView()
}

// qvBack returns to where Quick View was before a link was followed.
func (pj *jumper) qvBack() {
	q := &pj.qv
	if len(q.back) == 0 {
		return
	}
	b := q.back[len(q.back)-1]
	q.back = q.back[:len(q.back)-1]
	q.items, q.at = b.items, b.at
	pj.loadQuickView()
}

// qvRendered says whether Quick View shows its Markdown (or web page)
// rendered.
func (pj *jumper) qvRendered() bool {
	return pj.qv.pdf || (pj.qv.markdown || pj.qv.html) && !pj.settings.QuickViewSource
}

// qvMarkdown is the document rendered, scrolling.
func (pj *jumper) qvMarkdown() *zp.El {
	t := pj.theme
	q := &pj.qv
	doc := markdown.View(t, "qv.md", q.text, markdown.Options{
		Syntax: highlight.For,
		Image:  func(src string) *zp.ImageData { return q.images[src] },
	})
	return zp.Scroll(zp.Col(doc).Padding(4, 20, 20, 8)).Grow(1).MinH(zp.Px(0)).ID("qv.doc")
}

// qvModeSwitch is Rendered / Source, for a Markdown file.
func (pj *jumper) qvModeSwitch() *zp.El {
	mode := "rendered"
	if pj.settings.QuickViewSource {
		mode = "source"
	}
	return zp.Segmented(pj.theme, "qv.mode", []zp.Option{{Value: "rendered", Label: "Rendered"}, {Value: "source", Label: "Source"}}, mode)
}
