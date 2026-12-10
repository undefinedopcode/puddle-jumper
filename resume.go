package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/undefinedopcode/atlantis/pkg/resume"
	zp "github.com/undefinedopcode/zeropoint"
)

// Program resume, as PuddleJumper's (OSC 7577): a program in a local pane
// tells the terminal how to start it again (Claude Code's hook does), and
// when the session is reopened its pane runs that again, in the same
// directory, once the shell is ready. Quit it and the shell is there.
//
// zeropoint checks each report's signature (the pane's OSC7577_TOKEN) and
// sends it as TerminalResume. Trust rules decide what may run, as Rex's
// resume.trust settings do (atlantis's pkg/resume): the built-in ones for
// Claude Code, Codex and OpenCode, changed by resume-rules.json. They're
// checked when the session is saved and again at the restore. The command
// that runs is the rule's, never the report's as it stands, and it runs
// through "puddle-jumper --resume-helper FILE", which replaces itself with
// the program, so no shell ever parses it. A saved program starts once:
// the session saved after the restore has only what it reports afresh.

// resumeRecord is one process's report: how to start it again.
type resumeRecord struct {
	argv  []string
	cwd   string // as reported, if it was
	order uint64 // newer is larger
}

// sessionResume is a pane's program to start again, as saved (and as
// PuddleJumper saves it).
type sessionResume struct {
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd,omitempty"`
}

// resumeRecheck is how often a pane's saved program is checked again (the
// session is saved whenever anything changes; the check reads /proc).
const resumeRecheck = time.Second

// resumeAllowed: the session is reopened, the setting is on, and this
// isn't root.
func (pj *jumper) resumeAllowed() bool {
	return os.Geteuid() != 0 && pj.settings.Reopen && pj.settings.ResumePrograms
}

// resumeRulesPath is the file that changes the built-in rules.
func resumeRulesPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "puddlejumper", "resume-rules.json")
}

// rulesCache is the rules as last read, and the file as it was then.
type rulesCache struct {
	rules *resume.Rules
	mod   time.Time
	size  int64
	there bool
}

// resumeRules are the rules in force: read again when the file changes.
func (pj *jumper) resumeRules(fresh bool) *resume.Rules {
	path := resumeRulesPath()
	st, err := os.Stat(path)
	there := err == nil
	c := &pj.rules
	if !fresh && c.rules != nil && there == c.there && (!there || st.ModTime().Equal(c.mod) && st.Size() == c.size) {
		return c.rules
	}
	*c = rulesCache{rules: loadResumeRules(path), there: there}
	if there {
		c.mod, c.size = st.ModTime(), st.Size()
	}
	return c.rules
}

// loadResumeRules reads resume-rules.json: a list of Rex's rex.set calls
// as [key, value] pairs, applied to the built-in rules in order. A
// mistake leaves its rule out, with a warning in the log; a file that
// isn't such a list trusts nothing.
func loadResumeRules(path string) *resume.Rules {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || path == "" {
		return resume.Builtins()
	}
	var list []any
	if err == nil {
		err = json.Unmarshal(b, &list)
	}
	if err != nil {
		log.Printf("puddle-jumper: %s: %v; trusting no program to resume", path, err)
		return resume.IncompleteRules()
	}
	var ops []resume.Op
	for i, item := range list {
		pair, _ := item.([]any)
		var key string
		if len(pair) == 2 {
			key, _ = pair[0].(string)
		}
		if key == "" {
			log.Printf("puddle-jumper: %s: entry %d: want [key, value]", path, i+1)
			continue
		}
		ops = append(ops, resume.Op{Key: key, Value: rexValue(pair[1]), Source: fmt.Sprintf("%s: entry %d", filepath.Base(path), i+1)})
	}
	rs := resume.Build(ops, resume.Home())
	for _, d := range rs.Diagnostics {
		log.Printf("puddle-jumper: %s: %s", d.Source, d.Message)
	}
	return rs
}

// rexValue turns JSON's stand-ins for rex.match values into Rex's:
// {"match": "uuid"} (or "id", "any") and {"under": dir}.
func rexValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		if m, ok := x["match"].(string); ok && len(x) == 1 {
			return map[string]any{"__rexmatch": m}
		}
		if d, ok := x["under"].(string); ok && len(x) == 1 {
			return map[string]any{"__rexmatch": "under", "dir": d}
		}
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = rexValue(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = rexValue(e)
		}
		return out
	}
	return v
}

// resumeReported keeps a local pane's checked report.
func (pj *jumper) resumeReported(e zp.TerminalResume) {
	_, _, p := pj.paneOf(e.ID)
	if p == nil || !p.local() {
		return
	}
	switch e.Verdict {
	case zp.ResumeSet:
		if p.resumes == nil {
			p.resumes = map[int]*resumeRecord{}
		}
		pj.resumeOrder++
		p.resumes[e.Pid] = &resumeRecord{argv: e.Argv, cwd: e.Cwd, order: pj.resumeOrder}
	case zp.ResumeClear, zp.ResumeReject:
		delete(p.resumes, e.Pid)
	default:
		return
	}
	p.resumeAt = time.Time{} // check again at the next save
}

// alive: the process exists.
func alive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) != syscall.ESRCH
}

// savedResume is what p saves to start again: the newest report a rule
// trusts, from a process still in the pane, as the rule builds it.
func (pj *jumper) savedResume(p *pane) *sessionResume {
	if !p.local() || len(p.resumes) == 0 || p.term == nil || !pj.resumeAllowed() {
		return nil
	}
	if time.Since(p.resumeAt) < resumeRecheck {
		return p.resumeSaved
	}
	p.resumeAt, p.resumeSaved = time.Now(), nil
	rules := pj.resumeRules(false)
	leader := p.term.Pid()
	pids := make([]int, 0, len(p.resumes))
	for pid := range p.resumes {
		if !alive(pid) {
			delete(p.resumes, pid) // gone with its record
			continue
		}
		pids = append(pids, pid)
	}
	slices.SortFunc(pids, func(a, b int) int { return int(p.resumes[b].order) - int(p.resumes[a].order) })
	for _, pid := range pids {
		r := p.resumes[pid]
		cwd := r.cwd
		if cwd == "" {
			cwd, _ = os.Readlink(fmt.Sprintf("/proc/%d/cwd", pid))
		}
		v := rules.Check(r.argv, cwd, resume.Live(pid, leader))
		p.resumeWhy = string(v.Reason) // (why the last wasn't kept, for tests)
		if v.Trusted && conversationKept(v.Command) {
			p.resumeSaved = &sessionResume{Argv: v.Command, Cwd: cwd}
			break
		}
	}
	return p.resumeSaved
}

// conversationKept: a Claude Code command's conversation exists, as
// "claude --resume ID" needs. Claude Code's hook reports a session when it
// starts, but writes it only once there's a message, so a session quit
// before then would come back as "No conversation found". Other commands
// pass.
func conversationKept(argv []string) bool {
	if len(argv) == 0 || filepath.Base(argv[0]) != "claude" {
		return true
	}
	i := slices.Index(argv, "--resume")
	if i < 0 || i+1 >= len(argv) {
		return true
	}
	id := argv[i+1]
	if strings.ContainsAny(id, "/*?[\\") {
		return false
	}
	dir := os.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return true
		}
		dir = filepath.Join(home, ".claude")
	}
	found, _ := filepath.Glob(filepath.Join(dir, "projects", "*", id+".jsonl"))
	return len(found) > 0
}

// resumeDir holds the helper's files: one per program to start, read
// and removed by the helper.
func resumeDir() string {
	path, err := sessionPath()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(path), "resume")
}

// clearResumeFiles removes helper files left from before (a shell that
// never ran its line).
func clearResumeFiles() {
	dir := resumeDir()
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	for _, f := range files {
		os.Remove(f)
	}
}

// restoreResume starts p's saved program again, if the rules in force
// now trust it and its directory is still there.
func (pj *jumper) restoreResume(p *pane, r *sessionResume) {
	if r == nil || len(r.Argv) == 0 || !pj.resumeAllowed() {
		return
	}
	if v := pj.resumeRules(false).CheckSaved(r.Argv, r.Cwd); !v.Trusted {
		log.Printf("puddle-jumper: not resuming %s: no rule trusts it (%s)", r.Argv[0], v.Reason)
		return
	}
	if !conversationKept(r.Argv) {
		log.Printf("puddle-jumper: not resuming %s: its conversation was never saved", r.Argv[0])
		return
	}
	if r.Cwd != "" {
		if st, err := os.Stat(r.Cwd); err != nil || !st.IsDir() {
			log.Printf("puddle-jumper: not resuming %s: %s has gone", r.Argv[0], r.Cwd)
			return
		}
	}
	if err := pj.resumeProgram(p, r); err != nil {
		log.Printf("puddle-jumper: resuming %s: %v", r.Argv[0], err)
	}
}

// resumeProgram has p's shell run the helper for r once it's ready: a
// prompt drawn and gone quiet for 400ms, or 5s.
func (pj *jumper) resumeProgram(p *pane, r *sessionResume) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	dir := resumeDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	name := make([]byte, 6)
	rand.Read(name)
	file := filepath.Join(dir, hex.EncodeToString(name)+".json")
	b, _ := json.Marshal(r)
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(file)
		return err
	}
	// A leading space keeps it out of the history, in shells that do that.
	line := " " + strings.Join(shellQuote([]string{self, "--resume-helper", file}), " ")
	term := p.term
	go func() {
		const tick = 50 * time.Millisecond
		last, quiet := "", time.Duration(0)
		for waited := time.Duration(0); waited < 5*time.Second; waited += tick {
			time.Sleep(tick)
			text := term.Text()
			if text != last {
				last, quiet = text, 0
			} else if text != "" {
				if quiet += tick; quiet >= 400*time.Millisecond {
					break
				}
			}
		}
		pj.post(func() {
			term.Paste(line)
			enter := zp.TermKey{Key: zp.KeyEnter, Unshifted: zp.KeyEnter, Code: 28, Text: "\r"}
			term.Key(enter)
			enter.Action = zp.TermRelease
			term.Key(enter)
		})
	}()
	return nil
}

// runResumeHelper is "puddle-jumper --resume-helper FILE", run by a
// restored pane's shell: FILE holds {argv, cwd}. It's read and removed,
// then the program replaces this process, found on the shell's PATH, its
// arguments as they were. It returns only on failure.
func runResumeHelper(file string) int {
	b, err := os.ReadFile(file)
	os.Remove(file)
	var r sessionResume
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	if err == nil && len(r.Argv) == 0 {
		err = errors.New("no command")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "puddle-jumper: starting the program again: %v\n", err)
		return 1
	}
	if r.Cwd != "" {
		if err := os.Chdir(r.Cwd); err != nil {
			fmt.Fprintf(os.Stderr, "puddle-jumper: %v\n", err)
			return 1
		}
	}
	path, err := exec.LookPath(r.Argv[0])
	if err == nil {
		err = syscall.Exec(path, r.Argv, os.Environ())
	}
	fmt.Fprintf(os.Stderr, "puddle-jumper: starting %s again: %v\n", strings.Join(r.Argv, " "), err)
	return 1
}
