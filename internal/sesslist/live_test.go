package sesslist

import (
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// LiveText is the TUI's /sessions screen as text (dund's /sessions): the
// live sessions' rows under the header, each one's detail indented, the
// asking session marked, the rest counted.
func TestLiveText(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	list := []proto.SessionSummary{
		{ID: "1m9aaa", Workspace: "/src/dun", Running: true, State: "busy", LastEvent: "token", LastEventAt: at(2 * time.Second),
			Clients: []proto.ClientState{{Kind: "acp", Name: "Zed 0.170", Pending: 1, PendingSince: at(12 * time.Second)}, {Kind: "tui"}}},
		{ID: "1m9bbb", Workspace: "/src/aw4", Running: true, State: "idle", LastEvent: "turn_state", LastEventAt: at(3 * time.Minute)},
		{ID: "1m9ccc", Workspace: "/src/aw4"}, // stopped: counted
	}
	tails := map[string]harness.SessionTail{"1m9aaa": {Ask: "fix the\nflaky test", LLMAt: now.Add(-time.Minute), Edited: "/src/dun/a.go"}}
	got := LiveText(list, "1m9aaa", now, func(s proto.SessionSummary) harness.SessionTail { return tails[s.ID] })
	want := strings.Join([]string{
		"session           status   clients                 pending    last event",
		"1m9aaa•           busy     acp Zed 0.170, tui      1 (12s)    token 2s",
		"    /src/dun",
		"    llm: 1m ago · last edit: a.go",
		"    last request: fix the flaky test",
		"1m9bbb            idle     -                       -          turn_state 3m",
		"    /src/aw4",
		"1 other session stopped or saved: `dun sessions --all` lists them",
	}, "\n")
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	if got := LiveText(nil, "", now, nil); got != "No session has an engine or a client now." {
		t.Errorf("none: %q", got)
	}
}

// A sub-agent's row carries its parent (SpawnedBy), its number and its
// brief's first line, and "parent" for a dun-acp older than SpawnedBy on
// every row (OldParent).
func TestRowLiveParent(t *testing.T) {
	var r Row
	r.Live(proto.SessionSummary{ID: "1m9aaa.2", SpawnedBy: "1m9aaa", Agent: 2, Title: "Write the parser"}, time.Now())
	if r.SpawnedBy != "1m9aaa" || r.Agent != 2 || r.OldParent != "1m9aaa" || r.Title != "Write the parser" {
		t.Errorf("row: %+v", r)
	}
	r.Live(proto.SessionSummary{ID: "1m9ccc", SpawnedBy: "1m9aaa"}, time.Now())
	if r.SpawnedBy != "1m9aaa" || r.Agent != 0 || r.OldParent != "" {
		t.Errorf("a plan owner: %+v", r)
	}
	r.Live(proto.SessionSummary{ID: "1m9bbb"}, time.Now())
	if r.OldParent != "" || r.Title != "" || r.SpawnedBy != "" {
		t.Errorf("not a sub-agent: %+v", r)
	}
}
