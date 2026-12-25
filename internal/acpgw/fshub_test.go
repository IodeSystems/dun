package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A write that truncates before its content lands must not be reported
// as the file's new (empty) content: recheck waits for the read to be
// stable across a settle before telling the desks.
func TestFsHubRecheckWaitsForStableRead(t *testing.T) {
	real := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(real, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newFileHub(func() []string { return nil }, func(string, ...any) {})
	c := newConn(nil, func(string, ...any) {})
	h.files[real] = &openFile{real: real, paths: map[*conn]string{c: real}, dirty: map[*conn]int64{}, version: version([]byte("one\n"))}

	// The truncating write lands first; its content lands inside
	// recheck's first settle, between its two reads.
	if err := os.WriteFile(real, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}
	waits := 0
	h.settleWait = func() {
		waits++
		if waits == 1 {
			if err := os.WriteFile(real, []byte("from outside\n"), 0o644); err != nil {
				t.Error(err)
			}
		}
	}
	h.recheck(real)
	if waits < 2 {
		t.Fatalf("recheck settled %d time(s), want a second settle after the reads disagreed", waits)
	}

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

// A gateway write that lands after recheck's reads agree, and before it
// tells, must not have the old content told as an outside change: the
// desk, which holds the old version, would get a "changed" by disk to what
// it already has, ahead of the write's own (TestFsProxy and TestRelayFiles
// under load).
func TestFsHubRecheckTellsNothingAWriteOvertook(t *testing.T) {
	real := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(real, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newFileHub(func() []string { return nil }, func(string, ...any) {})
	h.settleWait = func() {}
	c := newConn(nil, func(string, ...any) {})
	// The desk opened it at another version (a disk event is pending).
	h.files[real] = &openFile{real: real, paths: map[*conn]string{c: real}, dirty: map[*conn]int64{}, version: "v0"}

	// The agent's write, as fsagent does it, lands in recheck's window.
	h.stable = func() {
		h.writeMu.Lock()
		defer h.writeMu.Unlock()
		v := version([]byte("by the agent\n"))
		h.expect(real, v)
		if err := os.WriteFile(real, []byte("by the agent\n"), 0o644); err != nil {
			t.Error(err)
		}
		h.changed(real, "by the agent\n", v, changeBy{By: "agent"})
	}
	h.recheck(real)

	msgs := c.take()
	if len(msgs) != 1 {
		t.Fatalf("changed notifications = %d (%q), want only the agent's", len(msgs), msgs)
	}
	var m struct {
		Params struct {
			Content string `json:"content"`
			By      string `json:"by"`
		} `json:"params"`
	}
	if err := json.Unmarshal(msgs[0], &m); err != nil {
		t.Fatal(err)
	}
	if m.Params.By != "agent" || m.Params.Content != "by the agent\n" {
		t.Fatalf("changed = %+v, want the agent's write", m.Params)
	}
}
