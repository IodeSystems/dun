// Package ctlmain is dunctl, the program: `dunctl plan …`, `dunctl agent …`,
// `dunctl bash …`, `dunctl ask`, `dunctl recap` and `dunctl mcp`, the
// session's commands, run through bash, over the session's control socket
// (internal/ctl, docs/sessions.md). dun is dunctl when it runs by that name
// (cmd/dun, a link named dunctl on bash's PATH); a test binary that runs
// bash is dunctl the same way (internal/harness's TestMain), so no test
// needs a dun built for it (docs/decisions.md "Tests need no prebuilt
// fixtures").
//
// It is apart from internal/ctl because `dunctl mcp` is internal/mcpx/cli,
// which imports internal/ctl.
package ctlmain

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/ctl"
	mcpcli "github.com/iodesystems/dun/internal/mcpx/cli"
)

// dunctl mcp … is the mcpx command line (internal/mcpx/cli).
func init() {
	ctl.MCP = func(args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
		return mcpcli.Run(ctl.Cmd+" mcp", args, mcpcli.IO{Getenv: getenv, Stdin: stdin, Stdout: stdout, Stderr: stderr})
	}
}

// Main runs dunctl with args (os.Args[1:]) on this process's stdio and
// environment and returns its exit code. stdin is a step's body when it is
// a file or a pipe, not a terminal or /dev/null. It needs nothing but what
// bash's environment carries: DUN_CTL, DUN_SESSION, DUN_SESSION_TOKEN
// (internal/ctl.FromEnv).
func Main(args []string) int {
	data := false
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice == 0 {
		data = true
	}
	return ctl.Run(args, os.Getenv, os.Stdin, data, os.Stdout, os.Stderr)
}

// IsCmdName: argv0 names dunctl (dunctl, dunctl.exe), the binary's
// model-facing name.
func IsCmdName(argv0 string) bool {
	return strings.TrimSuffix(filepath.Base(argv0), ".exe") == ctl.Cmd
}
