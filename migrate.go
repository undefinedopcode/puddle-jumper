package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// puddleJumperConf is PuddleJumper's config file, if there is one.
func puddleJumperConf() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	p := filepath.Join(dir, "puddlejumper", "puddlejumper.conf")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// readQSettings reads a QSettings INI file into "section/key" values.
// Sub-keys (Qt writes them with a backslash) use / too. Values Qt stores
// as @Variant or @ByteArray are left out.
func readQSettings(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	section := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<22) // a session's state is one long line
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "" || line[0] == ';' || line[0] == '#':
			continue
		case line[0] == '[' && line[len(line)-1] == ']':
			section = line[1 : len(line)-1]
			if section == "General" {
				section = ""
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.ReplaceAll(strings.TrimSpace(k), `\`, "/")
		v = strings.TrimSpace(v)
		if strings.HasPrefix(v, "@") {
			continue
		}
		if section != "" {
			k = section + "/" + k
		}
		out[k] = v
	}
	return out, sc.Err()
}

// qList splits a QSettings list value ("a, b", items with commas quoted).
func qList(v string) []string {
	var out []string
	var cur strings.Builder
	quoted, any := false, false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '"':
			quoted, any = !quoted, true
		case c == '\\' && quoted && i+1 < len(v):
			i++
			cur.WriteByte(v[i])
		case c == ',' && !quoted:
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" || any || len(out) > 0 {
		out = append(out, s)
	}
	return out
}

// qString is a single QSettings string value, unquoted.
func qString(v string) string {
	if l := qList(v); len(l) > 0 {
		return strings.Join(l, ", ")
	}
	return ""
}

// migrate takes PuddleJumper's settings and profiles from its config.
// (Its workspaces and saved session come with sessions.)
func migrate(s *Settings, path string) error {
	q, err := readQSettings(path)
	if err != nil {
		return err
	}
	str := func(k string, set func(string)) {
		if v, ok := q[k]; ok && qString(v) != "" {
			set(qString(v))
		}
	}
	num := func(k string, set func(float64)) {
		if v, ok := q[k]; ok {
			if f, err := strconv.ParseFloat(qString(v), 64); err == nil {
				set(f)
			}
		}
	}
	flag := func(k string, set func(bool)) {
		if v, ok := q[k]; ok {
			set(qString(v) == "true")
		}
	}

	str("appearance/fontFamily", func(v string) { s.Font = v })
	num("appearance/fontSize", func(f float64) { s.FontSize = float32(f) })
	str("appearance/colorScheme", func(v string) { s.Scheme = v })
	// PuddleJumper's line spacing is extra pixels between lines.
	num("appearance/lineSpacing", func(f float64) { s.LineSpacing = 1 + float32(f)/(s.FontSize*1.3) })
	num("appearance/minimumContrast", func(f float64) { s.MinContrast = f })
	num("appearance/opacity", func(f float64) { s.Opacity = float32(f) })
	flag("appearance/boldIntense", func(b bool) { s.BoldBright = b })
	flag("appearance/blinkingCursor", func(b bool) {
		s.CursorBlink = map[bool]string{true: "on", false: "off"}[b]
	})
	num("appearance/paneGap", func(f float64) { s.PaneGap = float32(f) })
	num("appearance/terminalMargin", func(f float64) { s.Padding = float32(f) })
	flag("input/confirmMultilinePaste", func(b bool) { s.ConfirmPaste = b })
	flag("scrolling/confirmCloseWithRunningProcesses", func(b bool) { s.ConfirmClose = b })
	num("scrolling/scrollback", func(f float64) { s.Scrollback = int(f) })
	num("window/width", func(f float64) { s.Window.Width = float32(f) })
	num("window/height", func(f float64) { s.Window.Height = float32(f) })
	flag("window/maximized", func(b bool) { s.Window.Maximized = b })
	num("window/sidebarWidth", func(f float64) { s.SidebarWidth = float32(f) })
	flag("appearance/italic", func(b bool) { s.Italic = b })
	flag("appearance/paddingFollowsApp", func(b bool) { s.MarginFollows = b })
	flag("appearance/quietFocus", func(b bool) { s.QuietFocus = b })
	num("appearance/cursorShape", func(f float64) {
		s.CursorShape = map[int]string{0: "block", 1: "underline", 2: "bar"}[int(f)]
	})
	str("scrolling/scrollbarPosition", func(v string) { s.ScrollbarAt = v })
	flag("scrolling/notifyProgramStatus", func(b bool) { s.NotifyStatus = b })
	flag("scrolling/tintBlockedTabs", func(b bool) { s.TintBlocked = b })
	flag("scrolling/floatBlockedTabs", func(b bool) { s.FloatBlocked = b })
	flag("scrolling/monitorSilence", func(b bool) { s.WatchQuiet = b })
	num("scrolling/silenceTimeout", func(f float64) { s.QuietAfter = int(f) })
	str("appearance/tabLayout", func(v string) { s.TabLayout = v })
	flag("appearance/sidebarCompact", func(b bool) { s.Compact = b })
	str("appearance/sidebarGroupBy", func(v string) { s.GroupBy = v })

	// Profiles keep their IDs, which PuddleJumper's saved session uses.
	var ps []Profile
	for _, id := range qList(q["profiles/order"]) {
		if id == "" {
			continue
		}
		key := "profiles/" + id + "/"
		p := Profile{ID: id, Name: qString(q[key+"name"])}
		opt := func(k string) *string {
			if v, ok := q[key+k]; ok && qString(v) != "" {
				s := qString(v)
				return &s
			}
			return nil
		}
		p.Scheme, p.Font, p.Shell, p.Dir = opt("colorScheme"), opt("fontFamily"), opt("shellProgram"), opt("workingDirectory")
		if v := opt("fontSize"); v != nil {
			if f, err := strconv.ParseFloat(*v, 32); err == nil && f > 0 {
				size := float32(f)
				p.FontSize = &size
			}
		}
		if v, ok := q[key+"shellArgs"]; ok && p.Shell != nil {
			p.Args = qList(v)
		}
		ps = append(ps, p)
	}
	if len(ps) > 0 {
		s.Profiles = ps
		s.DefaultProfile = qString(q["profiles/default"])
	}
	str("rex/lastServer", func(v string) { s.LastRexServer = v })
	// The saved servers, a JSON list: the kinds this app opens.
	if v := qString(q["servers/list"]); v != "" {
		var list []SavedServer
		if err := json.Unmarshal([]byte(v), &list); err == nil {
			for _, sv := range list {
				if (sv.Kind == "rex" || sv.Kind == "tmux") && sv.Address != "" {
					if sv.ID == "" {
						sv.ID = newID()
					}
					s.Servers = append(s.Servers, sv)
				}
			}
		}
	}
	return nil
}
