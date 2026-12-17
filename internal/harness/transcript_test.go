package harness

import (
	"os"
	"path/filepath"
	"testing"
)

// A session's sub-agents are its <stem>.subN files, by N; its recap
// archives and another session's sub-agents are not.
func TestSubSessionFiles(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"s.jsonl", "s.sub10.jsonl", "s.sub2.jsonl", "s.recap1.jsonl", "s.sub2.recap1.jsonl", "sx.sub1.jsonl"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := SubSessionFiles(filepath.Join(dir, "s.jsonl"))
	want := []string{filepath.Join(dir, "s.sub2.jsonl"), filepath.Join(dir, "s.sub10.jsonl")}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("%v, want %v", got, want)
	}
	if _, err := ReadTranscript(filepath.Join(dir, "none.jsonl")); err == nil {
		t.Error("a missing transcript read")
	}
}
