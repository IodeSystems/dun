package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A write that truncates before its content lands must not be reported
// as the file's new (empty) content: recheck waits for the read to be
// stable across a settle before telling the desks.
func TestFsHubRecheckWaitsForStableRead(t *testing.T) {
	old := settle
	settle = 50 * time.Millisecond
	t.Cleanup(func() { settle = old })

	real := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(real, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newFileHub(func() []string { return nil }, func(string, ...any) {})
	c := newConn(nil, func(string, ...any) {})
	h.files[real] = &openFile{real: real, paths: map[*conn]string{c: real}, dirty: map[*conn]int64{}, version: version([]byte("one\n"))}

	// The truncating write lands first; its content follows shortly.
	if err := os.WriteFile(real, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = os.WriteFile(real, []byte("from outside\n"), 0o644)
	}()
	h.recheck(real)

	msgs := c.take()
	if len(msgs) != 1 {
		t.Fatalf("changed notifications = %d (%q), want 1", len(msgs), msgs)
	}
	var m struct {
		Method string `json:"method"`
		Params struct {
			Path    string `json:"path"`
			Version string `json:"version"`
			Content string `json:"content"`
			By      string `json:"by"`
		} `json:"params"`
	}
	if err := json.Unmarshal(msgs[0], &m); err != nil {
		t.Fatal(err)
	}
	if m.Method != "changed" || m.Params.Content != "from outside\n" || m.Params.Version != version([]byte("from outside\n")) || m.Params.By != "disk" {
		t.Fatalf("changed = %+v, want the landed content, not the truncated read", m)
	}
}
