package main

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/cmdstats"
	"github.com/iodesystems/dun/internal/enginecmd"
	"github.com/iodesystems/dun/internal/harness"
)

// The engine counts a routed line by the command's name, only when it is one
// it lists, and never the arguments.
func TestRecordSlash(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	known := enginecmd.CommandList(nil, "").Items
	recordSlashIn("/Retry attempts 3", known)
	recordSlashIn("/suggest auto", known)
	recordSlashIn("/notacommand", known)
	recordSlashIn("", known)
	b, _ := os.ReadFile(cmdstats.Path())
	got := string(b)
	if strings.Count(got, "\n") != 2 || !strings.Contains(got, `"cmd":"/retry"`) || strings.Count(got, `"cmd":"/suggest"`) != 1 ||
		!strings.Contains(got, `"surface":"engine"`) || strings.Contains(got, "attempts") {
		t.Errorf("counter: %q", got)
	}
}

// Counting a routed line asks for no server state: Servers() can wait on
// dund (an OAuth status), and a Harness that was never started would panic
// in it.
func TestRecordSlash_NoServers(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	recordSlash(&harness.Harness{}, "/retry attempts 3")
	b, _ := os.ReadFile(cmdstats.Path())
	if !strings.Contains(string(b), `"cmd":"/retry"`) {
		t.Errorf("counter: %q", b)
	}
}
