package dund

import (
	"os"
	"path/filepath"
	"sync"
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
	// The gate's clock, moved by the test: past the TTL without sleeping it.
	var mu sync.Mutex
	clock := time.Now()
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	advance := func(d time.Duration) { mu.Lock(); clock = clock.Add(d); mu.Unlock() }
	gate := sourceGate(nil, h, now)
	if gate("alpha", "docs") {
		t.Fatal("no directory known and the user file silent: on")
	}
	h.NoteRoot("alpha", proj)
	if gate("alpha", "docs") {
		t.Fatal("the first answer was not kept for its TTL")
	}
	advance(sourceGateTTL + 50*time.Millisecond) // the first answer was kept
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
	advance(sourceGateTTL + 50*time.Millisecond)
	if !gate("beta", "sessions") || !gate("alpha", "sessions") {
		t.Error("global sessions off")
	}
}
