package acpgw

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"
)

// A write that truncates, then writes in a second step, must not have its
// empty middle told as the outside change, however long the writer stalls
// between the steps (TestFsProxy under load, i_1mb1qmyygd7ev2gs89a92v).
// The gate: the hub's two reads agree on the empty middle before the
// content is written, every run.
func TestFsHubTruncateThenWriteTellsTheContent(t *testing.T) {
	t.Parallel()
	real := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(real, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newFileHub(func() []string { return nil }, func(string, ...any) {})
	t.Cleanup(h.close)
	h.settleWait = func() {}
	h.emptyWait = time.Hour // only the write's event ends the hold
	agreed := make(chan struct{}, 1)
	var once sync.Once
	h.stable = func() {
		// The open's own look may agree first, on the old content.
		if b, err := os.ReadFile(real); err == nil && len(b) == 0 {
			once.Do(func() { agreed <- struct{}{} })
		}
	}
	c := newConn(nil, func(string, ...any) {})
	h.open(c, real, real, version([]byte("one\n")))

	w, err := os.OpenFile(real, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	testwait.Recv(t, "the hub's reads to agree on the empty middle", 0, agreed)
	if _, err := w.Write([]byte("from outside\n")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	testwait.Recv(t, "a changed notification", 0, c.wake)
	msgs := c.take()
	var m struct {
		Params struct {
			Content string `json:"content"`
			By      string `json:"by"`
		} `json:"params"`
	}
	if err := json.Unmarshal(msgs[0], &m); err != nil {
		t.Fatal(err)
	}
	if m.Params.Content != "from outside\n" || m.Params.By != "disk" {
		t.Fatalf("first changed = %+v, want the written content, not the empty middle", m.Params)
	}
}

// A write that truncates before its content lands must not be reported
// as the file's new (empty) content: recheck waits for the read to be
// stable across a settle before telling the desks.
func TestFsHubRecheckWaitsForStableRead(t *testing.T) {
	t.Parallel()
	real := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(real, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newFileHub(func() []string { return nil }, func(string, ...any) {})
	c := newConn(nil, func(string, ...any) {})
	h.files[real] = &openFile{real: real, paths: map[*conn]string{c: real}, dirty: map[*conn]int64{}, version: version([]byte("one\n")), event: make(chan struct{})}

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
	t.Parallel()
	real := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(real, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := newFileHub(func() []string { return nil }, func(string, ...any) {})
	h.settleWait = func() {}
	c := newConn(nil, func(string, ...any) {})
	// The desk opened it at another version (a disk event is pending).
	h.files[real] = &openFile{real: real, paths: map[*conn]string{c: real}, dirty: map[*conn]int64{}, version: "v0", event: make(chan struct{})}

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
