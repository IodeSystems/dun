package main

import (
	"os"

	ctlpkg "github.com/iodesystems/dun/internal/ctl"
)

// leanCmd is `dun plan …`, `dun agent …` and `dun ask`: lean mode's
// commands, run through bash, over the session's control socket
// (internal/ctl, docs/lean.md). stdin is a step's body when it is a file
// or a pipe, not a terminal or /dev/null.
func leanCmd(args []string) int {
	data := false
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice == 0 {
		data = true
	}
	return ctlpkg.Run(args, os.Getenv, os.Stdin, data, os.Stdout, os.Stderr)
}

// isLeanCmd: name is plan, agent or ask.
func isLeanCmd(name string) bool { return ctlpkg.IsCommand(name) }
