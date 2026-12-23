package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A revised proposal keeps its edits, the face before in each: the pending
// check reads the face now, so the first version's words are not pending.
func TestPendingOf_SkipsEdits(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".dun", "dund")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	j := `{"asks":[{"id":"pa1","step":"3","artifacts":[{"text":"three times faster"}],"edits":[{"kind":"revised","before":{"artifacts":[{"text":"3x faster"}]}}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "plan-asks.json"), []byte(j), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := pendingOf(home, "3x faster"); err != nil || len(got) != 0 {
		t.Fatalf("the face before is pending: %v %v", got, err)
	}
	if got, _ := pendingOf(home, "three times faster"); len(got) != 1 {
		t.Fatalf("the face now: %v", got)
	}
}
