// Package handtest is the shared skeleton the hand-test checklists run on.
//
// Two pieces, per docs/notes/hand-test-tooling.md §6:
//
//   - Require / Missing: the skip-with-name probe. A check that needs a
//     driving tool (tmux, vhs, asciinema, adb…) calls Require, and on a host
//     without the tool it skips NAMING it, so `go test ./...` stays green
//     everywhere and the skip says what to install.
//   - Start / Session: the tmux TUI driver. It runs a program in a detached
//     tmux session at a fixed size, sends keys with send-keys, reads the pane
//     with capture-pane, and waits on a timer between steps — the vocabulary
//     of tools/ttydrive (send / type / key / wait / waitfor / resize / dump)
//     and of the bin/ux walks (settle_ms, actions with timeout_ms), over tmux
//     because the D10 TUI spec names the mechanism. In-repo precedent for the
//     tmux calls: the /repaint capture (internal/tui/repaint.go).
//
// The checklists themselves live beside the drivers, as tests in the packages
// that own the feature; this package is only the skeleton they reuse.
package handtest

import (
	"os/exec"
)

// Missing returns the first of tools that is not on PATH, or "" when every
// one is. It is the decision Require makes; it is exported so a check can
// report on the tool set without skipping.
func Missing(tools ...string) string {
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			return tool
		}
	}
	return ""
}

// Tester is the slice of *testing.T Require uses, so the skip path can be
// tested with a recorder instead of a real test run.
type Tester interface {
	Helper()
	Skipf(format string, args ...any)
}

// Require skips the test unless every named tool is on PATH. The skip names
// the first missing tool, so the suite stays green on a host without it and
// the reason says what to install (D10: "each check that needs it skips with
// the missing tool named").
func Require(t Tester, tools ...string) {
	t.Helper()
	if m := Missing(tools...); m != "" {
		t.Skipf("hand-test: %s is not on PATH", m)
	}
}
