package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/undefinedopcode/zeropoint/desktop"
	"github.com/undefinedopcode/zeropoint/web"
)

// saveTrace asks where to save what a web pane's developer tools know of
// its page (a trace, or the requests alone as a HAR), and writes it there.
func (pj *jumper) saveTrace(z *web.Zero, har, secrets bool) {
	name, kind, pat := "page "+time.Now().Format("2006-01-02 1504"), "Traces", "*.zip"
	if har {
		name, kind, pat = name+".har", "HAR files", "*.har"
	} else {
		name += ".trace.zip"
	}
	go func() {
		path, err := desktop.SaveFile(context.Background(), desktop.FileDialog{
			Title: "Save Trace", AcceptLabel: "Save", Name: name,
			Filters: []desktop.FileFilter{{Name: kind, Patterns: []string{pat}}},
		})
		if err == nil {
			err = writeTrace(path, z, har, secrets)
		}
		if err != nil && !errors.Is(err, desktop.ErrCancelled) {
			pj.post(func() { pj.reportErr(err) })
		}
	}()
}

func writeTrace(path string, z *web.Zero, har, secrets bool) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // (it's the user's browsing)
	if err != nil {
		return err
	}
	if har {
		err = z.HAR(f, secrets)
	} else {
		err = z.SaveTrace(f, web.TraceOptions{Secrets: secrets, App: "Puddle Jumper"})
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
