package handtest

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Options names what Start runs and where.
type Options struct {
	Name string   // tmux session name; defaults to a sanitised t.Name()
	Cols int      // pane width (0 → 80)
	Rows int      // pane height (0 → 24)
	Dir  string   // working directory ("" → the tmux server's default)
	Argv []string // the program to run: the TUI under test
	Env  []string // extra environment, KEY=VAL, prefixed with env(1)
}

// Session is a detached tmux session driving a TUI: keys go in with
// send-keys, the pane is read with capture-pane, and the steps between are
// separated by a timer (Wait). The vocabulary mirrors tools/ttydrive
// (send / type / key / wait / waitfor / resize / dump) and the bin/ux walks
// (settle_ms, actions with timeout_ms), over tmux because the D10 TUI spec
// names the mechanism.
type Session struct {
	t    *testing.T
	name string
	cols int
	rows int
}

// runTmux runs tmux; a variable so a test can stand in for it, the way the
// /repaint capture does (internal/tui/repaint.go).
var runTmux = func(args ...string) (string, error) {
	out, err := exec.Command("tmux", args...).CombinedOutput()
	return string(out), err
}

// Start creates the session running o.Argv at o.Cols×o.Rows in o.Dir and
// registers its kill for the test's cleanup. Callers Require(t, "tmux")
// first, so a host without it skips with the name rather than failing here.
// It fails the test when tmux refuses (a name already taken, a command that
// will not start).
func Start(t *testing.T, o Options) *Session {
	t.Helper()
	name := o.Name
	if name == "" {
		name = sanitise(t.Name())
	}
	cols, rows := o.Cols, o.Rows
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	argv := o.Argv
	if len(o.Env) > 0 {
		argv = append(append([]string{"env"}, o.Env...), argv...)
	}
	args := []string{"new-session", "-d", "-s", name, "-x", fmt.Sprint(cols), "-y", fmt.Sprint(rows)}
	if o.Dir != "" {
		args = append(args, "-c", o.Dir)
	}
	args = append(args, "--")
	args = append(args, argv...)
	s := &Session{t: t, name: name, cols: cols, rows: rows}
	if out, err := runTmux(args...); err != nil {
		t.Fatalf("handtest: tmux %v: %v\n%s", args, err, out)
	}
	t.Cleanup(s.Kill)
	return s
}

// Name is the tmux session name.
func (s *Session) Name() string { return s.name }

// Send writes text into the pane literally: tmux send-keys -l. Escapes and
// key names are not interpreted; use Key for those.
func (s *Session) Send(text string) {
	s.t.Helper()
	s.tmux("send-keys", "-t", s.name, "-l", "--", text)
}

// Key sends one named key. The names are tools/ttydrive's: enter tab esc
// space up down left right backspace delete home end pgup pgdn ctrl-<x>;
// they are mapped to tmux's key names here.
func (s *Session) Key(name string) {
	s.t.Helper()
	s.tmux("send-keys", "-t", s.name, tmuxKey(name))
}

// Wait sleeps d: the timer between steps (D10: "it waits on a timer between
// steps"). The bin/ux walks call this settle_ms.
func (s *Session) Wait(d time.Duration) {
	s.t.Helper()
	time.Sleep(d)
}

// Pane reads the visible pane: tmux capture-pane -p, trailing spaces and
// blank lines trimmed per line the way ttydrive's dump trims its screen.
func (s *Session) Pane() string {
	s.t.Helper()
	out := s.tmux("capture-pane", "-p", "-t", s.name)
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	end := len(lines)
	for end > 0 && lines[end-1] == "" {
		end--
	}
	return strings.Join(lines[:end], "\n")
}

// WaitFor polls Pane until text appears in it, up to timeout; the test fails
// with the last pane when it does not. It is ttydrive's waitfor.
func (s *Session) WaitFor(text string, timeout time.Duration) string {
	s.t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		last = s.Pane()
		if strings.Contains(last, text) {
			return last
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.t.Fatalf("handtest: %q did not appear on the pane within %s; last pane:\n%s", text, timeout, last)
	return ""
}

// WaitGone is WaitFor's opposite: it fails when text is still on the pane
// after timeout (the bin/ux walks' wait_gone).
func (s *Session) WaitGone(text string, timeout time.Duration) {
	s.t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for time.Now().Before(deadline) {
		last = s.Pane()
		if !strings.Contains(last, text) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.t.Fatalf("handtest: %q was still on the pane after %s; last pane:\n%s", text, timeout, last)
}

// Resize changes the pane size (ttydrive's resize); the TUI sees it as a
// SIGWINCH.
func (s *Session) Resize(cols, rows int) {
	s.t.Helper()
	s.tmux("resize-window", "-t", s.name, "-x", fmt.Sprint(cols), "-y", fmt.Sprint(rows))
	s.cols, s.rows = cols, rows
}

// Size is the pane's current width and height.
func (s *Session) Size() (int, int) { return s.cols, s.rows }

// Kill ends the session now; Start's cleanup already does this at the end of
// the test.
func (s *Session) Kill() {
	s.t.Helper()
	_, _ = runTmux("kill-session", "-t", s.name)
}

func (s *Session) tmux(args ...string) string {
	s.t.Helper()
	out, err := runTmux(args...)
	if err != nil {
		s.t.Fatalf("handtest: tmux %v: %v\n%s", args, err, out)
	}
	return out
}

// sanitise makes a test name usable as a tmux session name: tmux refuses
// dots and colons, and a name shared by two servers' sessions collides.
func sanitise(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// tmuxKey maps a tools/ttydrive key name to tmux's.
func tmuxKey(name string) string {
	switch strings.ToLower(name) {
	case "enter", "return":
		return "Enter"
	case "tab":
		return "Tab"
	case "esc", "escape":
		return "Escape"
	case "space":
		return "Space"
	case "up":
		return "Up"
	case "down":
		return "Down"
	case "left":
		return "Left"
	case "right":
		return "Right"
	case "backspace", "bs":
		return "BSpace"
	case "delete", "del":
		return "DC"
	case "home":
		return "Home"
	case "end":
		return "End"
	case "pgup", "pageup":
		return "PPage"
	case "pgdn", "pagedown":
		return "NPage"
	}
	if rest, ok := strings.CutPrefix(strings.ToLower(name), "ctrl-"); ok && len(rest) == 1 {
		return "C-" + rest
	}
	return name
}
