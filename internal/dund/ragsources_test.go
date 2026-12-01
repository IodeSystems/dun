package dund

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/ragd"
)

// The gate reads the rag.sources of the directory an Index call named for
// the project (else the user file), maps indexes to sources, and keeps an
// answer only a moment.
func TestSourceGate(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	h, err := ragd.Open(t.TempDir(), ragd.Roles{}, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close(time.Second) })
	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "dun.json"), []byte(`{"rag":{"sources":{"docs":false,"memory":false}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	gate := SourceGate(nil, h)
	if gate("alpha", "docs") {
		t.Fatal("no directory known and the user file silent: on")
	}
	h.NoteRoot("alpha", proj)
	time.Sleep(sourceGateTTL + 50*time.Millisecond) // the first answer was kept
	for ix, want := range map[string]bool{"docs": true, "memories": true, "strategies": true, "code": false, "sessions": false, "nope": false} {
		if got := gate("alpha", ix); got != want {
			t.Errorf("%s off = %v, want %v", ix, got, want)
		}
	}
	if gate("beta", "docs") {
		t.Error("another project is unaffected")
	}
	// The user file switches a source off for every project.
	if _, err := mcpserver.EditUserRag(func(c *mcpserver.RagConfig) { c.Sources = map[string]bool{"sessions": false} }); err != nil {
		t.Fatal(err)
	}
	time.Sleep(sourceGateTTL + 50*time.Millisecond)
	if !gate("beta", "sessions") || !gate("alpha", "sessions") {
		t.Error("global sessions off")
	}
}
