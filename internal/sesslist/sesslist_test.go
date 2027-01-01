package sesslist

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// Collect surfaces the fork link from the <id>.fork.json sidecar on the
// forked row only: the parent and a row whose sidecar is unreadable stay
// present and unmarked.
func TestCollect_ShowsForkLink(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	dir := harness.RootDir(ws)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ask := func(id, text string) {
		if err := os.WriteFile(harness.SessionFile(ws, id), []byte("{\"Kind\":\"user\",\"Content\":\""+text+"\"}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	parent, fork, plain := "20261229-100000", "20261229-100001", "20261229-100002"
	ask(parent, "parent ask")
	ask(fork, "fork ask")
	ask(plain, "plain ask")
	at := time.Date(2026, 12, 29, 10, 5, 0, 0, time.UTC)
	if err := os.WriteFile(harness.ForkFile(ws, fork), []byte(`{"fork_of":"`+parent+`","at":"`+at.Format(time.RFC3339)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// A corrupt sidecar must not hide the row or mark it.
	if err := os.WriteFile(harness.ForkFile(ws, plain), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	rows, total, dundUp := Collect(Opts{
		WS:   ws,
		Dund: func() ([]proto.SessionSummary, error) { return nil, errors.New("dund down") },
	})
	if dundUp || total != 3 || len(rows) != 3 {
		t.Fatalf("Collect rows=%d total=%d dundUp=%v, want 3 rows, total 3, dund down", len(rows), total, dundUp)
	}
	byID := map[string]Row{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if got := byID[fork]; got.ForkOf != parent || !got.ForkAt.Equal(at) {
		t.Errorf("fork row ForkOf=%q ForkAt=%v, want %q at %v", got.ForkOf, got.ForkAt, parent, at)
	}
	if got := byID[parent]; got.ForkOf != "" || !got.ForkAt.IsZero() {
		t.Errorf("parent row marked as a fork: %+v", got)
	}
	if got := byID[plain]; got.ForkOf != "" || !got.ForkAt.IsZero() {
		t.Errorf("row with corrupt sidecar marked as a fork: %+v", got)
	}
}
