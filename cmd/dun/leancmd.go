package main

import (
	"os"
	"path/filepath"
	"strings"

	ctlpkg "github.com/iodesystems/dun/internal/ctl"
)

// leanCmd is dunctl: `dunctl plan …`, `dunctl agent …`, `dunctl bash …`,
// `dunctl ask` and `dunctl recap`, lean mode's commands, run through bash,
// over the session's control socket (internal/ctl, docs/lean.md). stdin is
// a step's body when it is a file or a pipe, not a terminal or /dev/null.
func leanCmd(args []string) int {
	data := false
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice == 0 {
		data = true
	}
	return ctlpkg.Run(args, os.Getenv, os.Stdin, data, os.Stdout, os.Stderr)
}

// isCtlName: argv0 names dunctl (dunctl, dunctl.exe), the binary's
// model-facing name.
func isCtlName(argv0 string) bool {
	base := strings.TrimSuffix(filepath.Base(argv0), ".exe")
	return base == ctlpkg.Cmd
}
