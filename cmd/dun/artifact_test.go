package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// /artifact from a non-TUI client reaches artifactCmd through the same
// control dispatch the TUI uses: routeSlash -> control -> runControlCmd
// -> artifactCmd -> StartArtifactChat. Without the runControlCmd case
// this answers "unknown control target".
func TestArtifactSlashDispatchesToArtifactCmd(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	h, err := harness.Start(context.Background(), harness.Config{
		Workspace: ws, SessionFile: filepath.Join(t.TempDir(), "s.jsonl"),
		Servers: []mcpserver.Server{}, Exec: &harness.HostShell{Dir: ws},
		Client: okRunner{}, NonInteractive: true, NoPlanAdvance: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	if err := os.WriteFile(filepath.Join(ws, "linked.md"), []byte("# Linked\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var reply string
	routeSlash("/artifact chat linked.md What does this say?", slashRoutes{
		control: func(id, action string) {
			if id != "artifact" || action != "chat linked.md What does this say?" {
				t.Errorf("control %q %q, want artifact chat linked.md ...", id, action)
			}
			reply = runControlCmd(context.Background(), h, id, action)
		},
		reply:  func(m string) { t.Errorf("reply %q", m) },
		server: func(string, string) { t.Error("server") },
	})
	if strings.Contains(reply, "unknown control target") {
		t.Fatalf("dispatch missing: %q", reply)
	}
	// An artifact chat is a session dund spawns (6e): with no dund, the
	// one spawn request is not there, and the answer says so.
	if !strings.Contains(reply, "an artifact chat is a session dund starts") {
		t.Errorf("reply %q, want the refusal with no dund", reply)
	}
}
