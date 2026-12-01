package main

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"

	zp "github.com/undefinedopcode/zeropoint"
)

// Suggestions for the fields that take a folder or an ssh host: folders
// under what's typed so far, and the hosts in ~/.ssh/config and the saved
// servers. Each is worked out again only when the text changes.

// mostSuggestions is how many a field shows.
const mostSuggestions = 12

// suggester remembers the last suggestions, for the text they were for.
type suggester struct {
	text  string
	items []zp.Option
}

func (s *suggester) get(text string, make func(string) []zp.Option) []zp.Option {
	if s.items == nil || s.text != text {
		s.text, s.items = text, make(text)
		if s.items == nil {
			s.items = []zp.Option{}
		}
	}
	return s.items
}

// dirSuggestions are the folders that complete text: those in its
// folder whose names start with its last part (hidden ones only when
// that starts with a dot), as text writes them (~ kept), each ending in
// /. Nothing for empty text.
func dirSuggestions(text string) []zp.Option {
	if text == "" {
		return nil
	}
	home, _ := os.UserHomeDir()
	dir, prefix := text, ""
	if i := strings.LastIndex(text, "/"); i >= 0 {
		dir, prefix = text[:i+1], text[i+1:]
	} else if text != "~" {
		return nil // a bare word: nowhere to look
	}
	path := dir
	switch {
	case dir == "~":
		dir, path = "~/", home
	case strings.HasPrefix(dir, "~/"):
		path = filepath.Join(home, dir[2:])
	}
	ents, err := os.ReadDir(path)
	if err != nil {
		return nil
	}
	slices.SortFunc(ents, func(a, b os.DirEntry) int { // as people read them, not by byte
		return strings.Compare(strings.ToLower(a.Name()), strings.ToLower(b.Name()))
	})
	var out []zp.Option
	lp := strings.ToLower(prefix)
	for _, e := range ents {
		name := e.Name()
		if !entryIsDir(path, e) || (strings.HasPrefix(name, ".") && !strings.HasPrefix(prefix, ".")) ||
			!strings.HasPrefix(strings.ToLower(name), lp) {
			continue
		}
		out = append(out, zp.Option{Value: dir + name + "/", Label: name + "/", Icon: zp.IconFolder})
		if len(out) == mostSuggestions {
			break
		}
	}
	return out
}

// entryIsDir reports whether e is a folder, or a link to one.
func entryIsDir(dir string, e os.DirEntry) bool {
	if e.IsDir() {
		return true
	}
	if e.Type()&os.ModeSymlink != 0 {
		fi, err := os.Stat(filepath.Join(dir, e.Name()))
		return err == nil && fi.IsDir()
	}
	return false
}

// sshConfigHosts are the Host names in ~/.ssh/config (and the files it
// Includes from ~/.ssh), wildcards left out.
func sshConfigHosts() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	var hosts []string
	seen := map[string]bool{}
	var read func(path string, depth int)
	read = func(path string, depth int) {
		f, err := os.Open(path)
		if err != nil || depth > 4 {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 2 {
				continue
			}
			switch strings.ToLower(fields[0]) {
			case "host":
				for _, h := range fields[1:] {
					if !strings.ContainsAny(h, "*?!") && !seen[h] {
						seen[h] = true
						hosts = append(hosts, h)
					}
				}
			case "include":
				for _, pat := range fields[1:] {
					if strings.HasPrefix(pat, "~/") {
						pat = filepath.Join(home, pat[2:])
					} else if !filepath.IsAbs(pat) {
						pat = filepath.Join(home, ".ssh", pat)
					}
					matches, _ := filepath.Glob(pat)
					for _, m := range matches {
						read(m, depth+1)
					}
				}
			}
		}
	}
	read(filepath.Join(home, ".ssh", "config"), 0)
	return hosts
}

// hostSuggestions are the hosts containing text: the saved tmux
// servers' first, then ~/.ssh/config's. All of them for empty text.
func (pj *jumper) hostSuggestions(text string) []zp.Option {
	var hosts []string
	detail := map[string]string{}
	for _, sv := range pj.settings.Servers {
		if sv.Kind == "tmux" && sv.Address != "" && !slices.Contains(hosts, sv.Address) {
			hosts = append(hosts, sv.Address)
			detail[sv.Address] = "saved"
		}
	}
	for _, h := range sshConfigHosts() {
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
			detail[h] = "ssh config"
		}
	}
	var out []zp.Option
	q := strings.ToLower(strings.TrimSpace(text))
	for _, h := range hosts {
		if h == text || !strings.Contains(strings.ToLower(h), q) {
			continue
		}
		out = append(out, zp.Option{Value: h, Detail: detail[h]})
		if len(out) == mostSuggestions {
			break
		}
	}
	return out
}
