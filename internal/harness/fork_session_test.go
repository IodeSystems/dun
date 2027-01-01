package harness

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A fork is the parent's transcript at fork time, in a fresh session
// file, with a .fork.json sidecar naming the parent. The parent keeps
// growing afterwards and the fork does not; a fork made in the same
// second still gets its own id. A parent with no transcript yet is
// refused before anything is claimed.
func TestForkSession_CopiesTranscriptAndWritesSidecar(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	dir := RootDir(ws)
	parentID := "20261229-100000"
	parentPath := SessionFile(ws, parentID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := []byte("{\"Kind\":\"user\",\"Content\":\"first\"}\n{\"Kind\":\"assistant\",\"Content\":\"reply\"}\n{\"Kind\":\"user\",\"Content\":\"again\"}")
	if err := os.WriteFile(parentPath, transcript, 0o600); err != nil {
		t.Fatal(err)
	}

	jsonlCount := func() int {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".jsonl") {
				n++
			}
		}
		return n
	}

	path, id, err := ForkSession(ws, parentID)
	if err != nil {
		t.Fatal(err)
	}
	if id == "" || id == parentID {
		t.Fatalf("fork id %q, want a fresh id", id)
	}
	if path != SessionFile(ws, id) {
		t.Fatalf("fork path %q, want %q", path, SessionFile(ws, id))
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, transcript) {
		t.Fatalf("fork transcript %q, want byte-for-byte %q", got, transcript)
	}
	if parent, err := os.ReadFile(parentPath); err != nil || !bytes.Equal(parent, transcript) {
		t.Fatalf("parent changed by the fork: %q, %v", parent, err)
	}
	if !slices.Contains(SessionIDsIn(dir), id) {
		t.Fatalf("fork %q is not listed as a session", id)
	}

	// The sidecar names the parent and the fork time, on disk and via
	// the reader the picker uses.
	raw, err := os.ReadFile(ForkFile(ws, id))
	if err != nil {
		t.Fatal(err)
	}
	var link ForkLink
	if err := json.Unmarshal(raw, &link); err != nil {
		t.Fatalf("sidecar %q: %v", raw, err)
	}
	if link.ForkOf != parentID {
		t.Fatalf("sidecar fork_of %q, want %q", link.ForkOf, parentID)
	}
	if link.At.IsZero() || time.Since(link.At) < -time.Minute || time.Since(link.At) > time.Minute {
		t.Fatalf("sidecar at %v, want now", link.At)
	}
	if loaded := LoadForkLink(ws, id); loaded.ForkOf != link.ForkOf || !loaded.At.Equal(link.At) {
		t.Fatalf("LoadForkLink %v, want %v", loaded, link)
	}
	if loaded := LoadForkLink(ws, parentID); loaded != (ForkLink{}) {
		t.Fatalf("parent has a fork link %v", loaded)
	}

	// The fork is a copy, not a view: the parent grows, the fork stays.
	f, err := os.OpenFile(parentPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("\n{\"Kind\":\"user\",\"Content\":\"later\"}\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, transcript) {
		t.Fatalf("fork grew with the parent: %q, %v", got, err)
	}

	// A second fork, in the same second, still gets a distinct id and
	// the parent as it now stands.
	path2, id2, err := ForkSession(ws, parentID)
	if err != nil {
		t.Fatal(err)
	}
	if id2 == id || id2 == parentID {
		t.Fatalf("second fork id %q, want a fresh id", id2)
	}
	grown, err := os.ReadFile(parentPath)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path2); err != nil || !bytes.Equal(got, grown) {
		t.Fatalf("second fork %q, want the grown parent %q", got, grown)
	}
	if loaded := LoadForkLink(ws, id2); loaded.ForkOf != parentID {
		t.Fatalf("second fork link %v", loaded)
	}

	// Empty and missing parents are refused before anything is claimed:
	// no new session file, no sidecar.
	emptyID := "20261229-100001"
	if err := os.WriteFile(SessionFile(ws, emptyID), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, id string }{
		{"empty", emptyID},
		{"missing", "20261229-100002"},
		{"no id", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := jsonlCount()
			if _, _, err := ForkSession(ws, tc.id); err == nil {
				t.Fatal("fork of a session with no transcript succeeded")
			} else if !strings.Contains(err.Error(), "no transcript") && tc.id != "" {
				t.Fatalf("error %v, want one naming the missing transcript", err)
			}
			if after := jsonlCount(); after != before {
				t.Fatalf("refused fork claimed a session file: %d jsonl before, %d after", before, after)
			}
			if _, err := os.Stat(filepath.Join(dir, tc.id+".fork.json")); tc.id != "" && !os.IsNotExist(err) {
				t.Fatalf("refused fork left a sidecar: %v", err)
			}
		})
	}
}
