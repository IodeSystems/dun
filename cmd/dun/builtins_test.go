package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// /mcp on|off on a group of dun's own tools: only dun:core remains,
// always on. A legacy group id is an unknown server.
func TestMCPSwitch_BuiltinGroup(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	h, err := harness.Start(context.Background(), harness.Config{Workspace: t.TempDir(), SessionFile: filepath.Join(t.TempDir(), "s.jsonl"), Servers: []mcpserver.Server{}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	for _, action := range []string{"off --session", "off", "unset --session", "on --session"} {
		msg := runServerCmd(context.Background(), h, "dun:recap", action)
		if !strings.Contains(msg, "dun:recap") || !strings.Contains(msg, "no server") {
			t.Errorf("dun:recap %q: %s", action, msg)
		}
	}
	for _, action := range []string{"off --session", "off --global", "off --project", "unset --session", "unset --project"} {
		if msg := runServerCmd(context.Background(), h, "dun:core", action); !strings.Contains(msg, "always on") {
			t.Errorf("dun:core %q: %s", action, msg)
		}
	}
	if msg := runServerCmd(context.Background(), h, "dun:core", "on --session"); strings.Contains(msg, "no server") || strings.Contains(msg, "always on") {
		t.Errorf("dun:core on: %s", msg)
	}
}
