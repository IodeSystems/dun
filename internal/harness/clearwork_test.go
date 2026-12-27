package harness

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/testwait"
)

// ClearItems lists the open plan steps; closed ones are not listed.
// DropOpenWork drops each.
func TestClearItemsAndDrop(t *testing.T) {
	parallel(t)
	h, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true })
	addSteps(t, h, "write the docs", "done already")
	_ = planStore{h}.Update(context.Background(), func(g *taskgraph.Graph) error {
		for _, n := range g.Nodes {
			if n.Title == "done already" {
				return g.SetStatus(n.ID, taskgraph.Dropped, "test")
			}
		}
		return nil
	})
	var lines []string
	for _, it := range h.ClearItems() {
		lines = append(lines, ClearItemLine(it))
	}
	got := strings.Join(lines, "\n")
	if len(lines) != 1 || !strings.Contains(got, "write the docs") {
		t.Errorf("ClearItems, want the open step alone:\n%s", got)
	}
	h.DropOpenWork(ClearDroppedWhy)
	if items := h.ClearItems(); len(items) != 0 {
		t.Errorf("after the drop: %+v", items)
	}
}

// StopJobsForClear kills every running job and mutes it first, so no
// completion notice reaches the cleared conversation.
func TestStopJobsForClear(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	j := h.newJobStarted(HostExec{Dir: t.TempDir()}, "sleep 30")
	if n := h.StopJobsForClear("user"); n != 1 {
		t.Fatalf("stopped %d, want 1", n)
	}
	select {
	case <-j.doneCh:
	case <-testwait.After(t):
		t.Fatal("the job did not stop")
	}
	if info := j.info(); info.State != "killed" || !info.Muted {
		t.Errorf("job = %s muted %v, want killed and muted", info.State, info.Muted)
	}
	for _, n := range h.notes() {
		if strings.Contains(n, "sleep 30") {
			t.Errorf("a stopped job's notice was queued: %q", n)
		}
	}
}

// The note the new conversation reads: each kept job by number, command and
// start, each kept item; nothing kept, no note.
func TestClearKeptNote(t *testing.T) {
	parallel(t)
	if ClearKeptNote(nil, nil) != "" {
		t.Error("nothing kept must say nothing")
	}
	at := time.Date(2026, 11, 24, 14, 2, 0, 0, time.Local)
	got := ClearKeptNote([]JobInfo{{ID: 3, Command: "go test ./...", Started: at.Unix()}},
		[]ClearItem{{Kind: "ask", ID: "2", Title: "fix the flaky test"}, {Kind: "node", ID: "n4", Title: "write the docs"}})
	for _, want := range []string{"[clear] ", "#3 `go test ./...` (started 14:02)", "completion notice", "- ask 2 fix the flaky test", "- plan n4 write the docs"} {
		if !strings.Contains(got, want) {
			t.Errorf("note lacks %q:\n%s", want, got)
		}
	}
}
