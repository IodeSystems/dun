package handtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ── the skip-with-name probe (D10: sp_1m9ccm3hj8q5h7xraw3h9h) ──────────

// A tool that is not on PATH is named; one that is, is not.
func TestMissingNamesTheFirstAbsentTool(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if got := Missing("no-such-tool-xyz"); got != "no-such-tool-xyz" {
		t.Errorf("Missing of an absent tool = %q, want it named", got)
	}
	fake := filepath.Join(dir, "fake-tool")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Missing("fake-tool"); got != "" {
		t.Errorf("Missing of a present tool = %q, want \"\"", got)
	}
	if got := Missing("fake-tool", "no-such-tool-xyz"); got != "no-such-tool-xyz" {
		t.Errorf("Missing names the first absent of several = %q", got)
	}
	if got := Missing(); got != "" {
		t.Errorf("Missing of no tools = %q, want \"\"", got)
	}
}

// recorder stands in for *testing.T and records the skip Require makes.
type recorder struct {
	skipped string
}

func (r *recorder) Helper() {}
func (r *recorder) Skipf(format string, args ...any) {
	r.skipped = fmt.Sprintf(format, args...)
}

// Require skips with the missing tool named, and does not skip when every
// tool is present. The suite stays green because a skip is not a failure.
func TestRequireSkipsWithTheMissingToolNamed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)

	r := &recorder{}
	Require(r, "no-such-tool-xyz")
	if !strings.Contains(r.skipped, "no-such-tool-xyz") {
		t.Errorf("skip = %q, want the missing tool named", r.skipped)
	}

	r2 := &recorder{}
	Require(r2, "fake-tool-absent") // nothing on this PATH
	if !strings.Contains(r2.skipped, "fake-tool-absent") {
		t.Errorf("skip = %q, want the missing tool named", r2.skipped)
	}

	fake := filepath.Join(dir, "here")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r3 := &recorder{}
	Require(r3, "here")
	if r3.skipped != "" {
		t.Errorf("Require skipped (%q) with the tool present", r3.skipped)
	}
}

// ── the tmux driver (D10: sp_1m9ccm3hj2mmv546gjktns) ───────────────────

// fakeTmux stands in for tmux and records the commands the driver sends, the
// way internal/tui/repaint_test.go stands in for the /repaint capture.
func fakeTmux(t *testing.T, screen string) *[]string {
	t.Helper()
	var calls []string
	old := runTmux
	runTmux = func(args ...string) (string, error) {
		calls = append(calls, strings.Join(args, " "))
		if args[0] == "capture-pane" {
			return screen, nil
		}
		return "", nil
	}
	t.Cleanup(func() { runTmux = old })
	return &calls
}

// The driving sends keys with send-keys, reads the pane with capture-pane,
// resizes, and kills — the command shapes the D10 spec names — without a
// tmux server, so this runs on any host.
func TestTmuxDriverCommandShapes(t *testing.T) {
	calls := fakeTmux(t, "hello there\n")
	s := Start(t, Options{Name: "shape", Cols: 48, Rows: 24, Argv: []string{"dun"}})
	s.Send("hello")
	s.Key("enter")
	s.Key("ctrl-c")
	got := s.Pane()
	s.Resize(100, 30)
	if c, r := s.Size(); c != 100 || r != 30 {
		t.Errorf("Size = %dx%d, want 100x30", c, r)
	}
	s.Kill()

	joined := strings.Join(*calls, "\n")
	for _, want := range []string{
		"new-session -d -s shape -x 48 -y 24 -- dun",
		"send-keys -t shape -l -- hello",
		"send-keys -t shape Enter",
		"send-keys -t shape C-c",
		"capture-pane -p -t shape",
		"resize-window -t shape -x 100 -y 30",
		"kill-session -t shape",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("tmux calls missing %q:\n%s", want, joined)
		}
	}
	if got != "hello there" {
		t.Errorf("Pane = %q, want the captured screen trimmed", got)
	}
}

// Wait is a timer between steps: it really sleeps.
func TestTmuxWaitIsATimer(t *testing.T) {
	calls := fakeTmux(t, "")
	s := Start(t, Options{Name: "timer", Argv: []string{"dun"}})
	start := time.Now()
	s.Wait(60 * time.Millisecond)
	if elapsed := time.Since(start); elapsed < 60*time.Millisecond {
		t.Errorf("Wait(60ms) returned after %s, want at least 60ms", elapsed)
	}
	if len(*calls) == 0 {
		t.Error("no tmux calls recorded")
	}
}

// The key names are tools/ttydrive's, mapped to tmux's.
func TestTmuxKeyMapping(t *testing.T) {
	for tty, tmux := range map[string]string{
		"enter": "Enter", "tab": "Tab", "esc": "Escape", "space": "Space",
		"up": "Up", "down": "Down", "left": "Left", "right": "Right",
		"backspace": "BSpace", "delete": "DC", "home": "Home", "end": "End",
		"pgup": "PPage", "pgdn": "NPage", "ctrl-c": "C-c", "ctrl-l": "C-l",
	} {
		if got := tmuxKey(tty); got != tmux {
			t.Errorf("tmuxKey(%q) = %q, want %q", tty, got, tmux)
		}
	}
}

// ── the driver over a real tmux ────────────────────────────────────────

// On a host with tmux the suite really drives a TUI over it: keys go in with
// send-keys, the pane is read back with capture-pane, and a timer separates
// the steps. Without tmux this skips, naming it — the suite stays green.
func TestTmuxDrivesAProgramOverRealTmux(t *testing.T) {
	Require(t, "tmux")
	// A stand-in TUI: echo each line it reads back, prefixed.
	s := Start(t, Options{
		Name: "handtest-echo",
		Cols: 48, Rows: 24,
		Argv: []string{"sh", "-c", "while read -r l; do printf 'got: %s\\n' \"$l\"; done"},
	})
	s.Send("hello")
	s.Key("enter")
	s.Wait(150 * time.Millisecond) // the timer between steps
	pane := s.WaitFor("got: hello", 5*time.Second)
	if !strings.Contains(pane, "got: hello") {
		t.Errorf("pane = %q, want the echoed line", pane)
	}
	s.Send("again")
	s.Key("enter")
	s.WaitFor("got: again", 5*time.Second)
}
