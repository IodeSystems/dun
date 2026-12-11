package acp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// legacyHistory is the legacy session fixture (harness testdata) as the
// engine replays it: harness.SessionHistory, in the event's shape.
func legacyHistory(t *testing.T) []proto.HistoryItem {
	t.Helper()
	items := harness.SessionHistory(filepath.Join("..", "harness", "testdata", "legacy-session", "20261101-120000.jsonl"))
	if len(items) == 0 {
		t.Fatal("fixture: no history")
	}
	b, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	var out []proto.HistoryItem
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// session/load of a legacy session (docs/sessions.md "Resuming an old
// session"): each legacy call by its kind (the N3 mapping), and the old
// file_edit's diff from its arguments.
func TestLoadLegacySession(t *testing.T) {
	r := newRig(t)
	r.d.items = legacyHistory(t)
	if _, err := r.cc.LoadSession(context.Background(), sdk.LoadSessionRequest{SessionId: "s1", Cwd: r.cwd, McpServers: []sdk.McpServer{}}); err != nil {
		t.Fatal(err)
	}
	load := callsSeen(r.ed.take())
	for id, kind := range map[string]sdk.ToolKind{
		"c1": sdk.ToolKindThink, "c2": sdk.ToolKindThink, "c8": sdk.ToolKindThink, // plan_add, plan_update
		"c4": sdk.ToolKindEdit,                                                    // file_edit
		"c5": sdk.ToolKindExecute,                                                 // eval
		"c3": sdk.ToolKindOther, "c6": sdk.ToolKindOther, "c7": sdk.ToolKindOther, // agent, ask_user, memory
	} {
		got := load.calls[id]
		if got == "" || sdk.ToolKind(got[:len(kind)]) != kind || got[len(kind)] != '|' {
			t.Errorf("%s: %q, want kind %s", id, got, kind)
		}
	}
	if d := load.diffs["c4"]; len(d) != 1 || d[0].NewText != "x := 2" || d[0].OldText == nil || *d[0].OldText != "x := 1" {
		t.Errorf("file_edit replay diff %+v", d)
	}
}
