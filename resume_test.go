package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	zp "github.com/undefinedopcode/zeropoint"
	"github.com/undefinedopcode/zeropoint/audio"
	"github.com/undefinedopcode/zeropoint/web"
	"github.com/undefinedopcode/zeropoint/web/nowplaying"
)

// The helper runs this binary again: under go test, the test binary.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "--resume-helper" {
		os.Exit(runResumeHelper(os.Args[2]))
	}
	webAudio = func() *audio.Mixer { return nil }              // (never the speakers)
	webCapture = func() web.CaptureDevices { return nil }      // (never the camera or microphone)
	webMedia = func(*jumper) *nowplaying.Hub { return nil }    // (nor the desktop's player controls)
	webChoose = nil // (nor its dialogs)
	webGamepads = func() web.Gamepads { return nil }           // (nor the controllers)
	webSpeech = func() web.SpeechSynthesizer { return nil }    // (nor speaks)
	webRecognizer = func() web.SpeechRecognizer { return nil } // (nor listens)
	webCredentials = func() web.CredentialStore { return nil } // (nor touches the keyring)
	webFingerprint = func() web.Fingerprint { return nil }     // (nor the fingerprint reader)
	code := m.Run()
	if atlantisBin != "" { // the atlantis the Rex tests built
		os.RemoveAll(filepath.Dir(atlantisBin))
	}
	os.Exit(code)
}

// resume-rules.json's stand-ins for rex.match values become Rex's, and a
// file that isn't a list trusts nothing.
func TestResumeRulesFile(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "resume-rules.json")
	os.WriteFile(path, []byte(`[
  ["resume.trust.codex", false],
  ["resume.trust.nvim", {"command": ["nvim", "-S", {"under": "~/sessions"}]}],
  ["resume.trust.tool", {"command": ["tool", {"match": "id"}]}],
  "not a pair"
]`), 0o644)
	rs := loadResumeRules(path)
	if rs.Rule("codex") != nil || rs.Rule("claude") == nil {
		t.Fatal("codex still trusted, or claude not")
	}
	n := rs.Rule("nvim")
	if n == nil || len(n.Command) != 2 || n.Command[1].Match != "under" || n.Command[1].Dir != "~/sessions" {
		t.Fatalf("nvim %+v", n)
	}
	if r := rs.Rule("tool"); r == nil || r.Command[0].Match != "id" {
		t.Fatalf("tool %+v", r)
	}
	os.WriteFile(path, []byte(`{"not": "a list"}`), 0o644)
	if rs := loadResumeRules(path); rs.Rule("claude") != nil && !rs.Incomplete {
		t.Fatal("a broken file still trusts")
	}
}

// A program that reports how to start it again (signed with the pane's
// token) is saved as the rule builds it, and a restored pane's shell runs
// it again in its directory, through the helper.
func TestResumeProgram(t *testing.T) {
	d := home(t)
	t.Setenv("XDG_STATE_HOME", filepath.Join(d, "state"))
	bin, work := filepath.Join(d, "bin"), filepath.Join(d, "work")
	os.MkdirAll(bin, 0o755)
	os.MkdirAll(work, 0o755)
	out := filepath.Join(d, "ran")
	t.Setenv("MYTOOL_OUT", out)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	os.WriteFile(filepath.Join(bin, "mytool"), []byte(`#!/bin/sh
body="pid=$$:time=$(date +%s):argv=$(printf mytool | base64),$(printf "$1" | base64)"
mac=$(printf '%s' "$body:$OSC7577_TOKEN" | sha256sum | cut -c1-64)
printf '\033]7577;%s:mac=%s\033\\' "$body" "$mac"
echo "$PWD $*" >> "$MYTOOL_OUT"
sleep 30
`), 0o755)
	rules := resumeRulesPath()
	os.MkdirAll(filepath.Dir(rules), 0o755)
	os.WriteFile(rules, []byte(`[["resume.trust.mytool", {"command": ["mytool", {"match": "id"}]}]]`), 0o644)

	pj := testJumper(t)
	pj.cmd = []string{"sh", "-c", "cd " + work + " && mytool s_123"}
	pj.newSpace("A", "", "")
	if err := pj.newTab(""); err != nil {
		t.Fatal(err)
	}
	p := pj.current().focus
	var sc zp.TermScreen
	deadline := time.Now().Add(5 * time.Second)
	for len(p.resumes) == 0 && time.Now().Before(deadline) {
		p.term.Update(&sc)
		for _, e := range sc.Effects {
			if r, ok := e.(zp.TerminalResume); ok {
				r.ID = p.id
				pj.resumeReported(r)
			}
		}
		sc.Effects = sc.Effects[:0]
		time.Sleep(10 * time.Millisecond)
	}
	// Checked against the process as it runs: on a busy machine the
	// first look may come too soon, so look again (as each save does).
	var saved *sessionResume
	for time.Now().Before(deadline.Add(5 * time.Second)) {
		if saved = pj.saveNode(p).Resume; saved != nil {
			break
		}
		p.resumeAt = time.Time{}
		time.Sleep(20 * time.Millisecond)
	}
	if saved == nil || strings.Join(saved.Argv, " ") != "mytool s_123" || saved.Cwd != work {
		t.Fatalf("saved %+v (records %d, last verdict %q)", saved, len(p.resumes), p.resumeWhy)
	}
	// Turned off, nothing's saved.
	pj.settings.ResumePrograms = false
	p.resumeAt = time.Time{}
	if pj.saveNode(p).Resume != nil {
		t.Fatal("saved with resuming off")
	}

	// Restored: the shell runs it again, where it was.
	os.Remove(out)
	pj2 := testJumper(t)
	pj2.posts = make(chan func(), 16)
	pj2.cmd = []string{"sh"}
	p2 := pj2.restoreNode(sessionNode{Dir: d, Resume: saved})
	if p2 == nil {
		t.Fatal("no pane")
	}
	defer p2.term.Close()
	pump(t, pj2, "the program started again", func() bool {
		b, _ := os.ReadFile(out)
		return strings.TrimSpace(string(b)) == work+" s_123"
	})
	// The helper's file went.
	if files, _ := filepath.Glob(filepath.Join(resumeDir(), "*.json")); len(files) != 0 {
		t.Fatalf("files left %v", files)
	}
}

// A Claude Code session is resumed only once its conversation is saved:
// the hook reports it at the start, before there's one.
func TestConversationKept(t *testing.T) {
	d := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", d)
	id := "c6dc02fc-25a7-4b78-b559-5293978d7ff0"
	cmd := []string{"claude", "--resume", id, "--model", "opus"}
	if conversationKept(cmd) {
		t.Fatal("kept with no conversation")
	}
	os.MkdirAll(filepath.Join(d, "projects", "-home-x"), 0o755)
	os.WriteFile(filepath.Join(d, "projects", "-home-x", id+".jsonl"), []byte("{}\n"), 0o644)
	if !conversationKept(cmd) {
		t.Fatal("not kept with its conversation")
	}
	if !conversationKept([]string{"codex", "resume", id}) || conversationKept([]string{"claude", "--resume", "../*"}) {
		t.Fatal("other programs, or a pattern")
	}
}
