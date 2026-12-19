package dund

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// What `dun dund wake` starts dund for: a record a stop left to deliver,
// a transcript a crash cut mid-turn, or an engine left running to adopt;
// not an idle session, and not a dead engine's socket.
func TestRecordedWork(t *testing.T) {
	dir := t.TempDir()
	old := crashedMidTurn
	t.Cleanup(func() { crashedMidTurn = old })
	crashedMidTurn = func(_, id string) bool { return id == "crashed" }
	if s, e, err := RecordedWork(dir); err != nil || s != 0 || e != 0 {
		t.Fatalf("an empty home: %d %d %v", s, e, err)
	}
	recs := []record{
		{ID: "idle"},
		{ID: "continued", Continued: true},
		{ID: "cut", Resume: "[automatic] go on"},
		{ID: "quiet", Resume: "[automatic] go on", ResumeQuiet: true},
		{ID: "asked", Ask: &proto.Ask{}},
		{ID: "agents", Agents: []int{2}},
		{ID: "queued", Queued: []string{"m"}},
		{ID: "adoptable", Fallback: &fallbackRec{Resume: "r"}},
		{ID: "crashed", Workspace: "/w"},
	}
	b, _ := json.Marshal(recs)
	if err := os.WriteFile(filepath.Join(dir, "sessions.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	eng := filepath.Join(dir, "engines")
	if err := os.MkdirAll(eng, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{strconv.Itoa(os.Getpid()) + ".sock", strconv.Itoa(os.Getpid()) + ".log", "4194303.sock", "x.sock"} {
		if err := os.WriteFile(filepath.Join(eng, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if s, e, err := RecordedWork(dir); err != nil || s != 7 || e != 1 {
		t.Fatalf("got %d sessions %d engines (%v), want 7 and 1", s, e, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sessions.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RecordedWork(dir); err == nil {
		t.Fatal("a broken registry is not an error")
	}
}
