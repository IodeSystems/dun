package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// legacyGolden is the web client's copy of the legacy fixture's history
// event (mobile/test/legacyhistory.test.ts reads it). DUN_UPDATE_GOLDEN=1
// rewrites it.
const legacyGolden = "../../mobile/test/fixtures/legacy-history.json"

// The history event a client gets for the legacy session fixture
// (internal/harness/testdata/legacy-session): every legacy call by its own
// name with its arguments decoded and its result paired by call id; the
// web client's golden is this event.
func TestHistoryEvent_LegacySession(t *testing.T) {
	items := historyProto(harness.SessionHistory(filepath.Join("..", "..", "internal", "harness", "testdata", "legacy-session", "20261101-120000.jsonl")))
	calls := map[string]proto.HistoryItem{}
	var order []string
	for _, it := range items {
		switch it.Kind {
		case "tool_call":
			if it.Args == nil || it.CallID == "" {
				t.Errorf("call %s: args %v id %q", it.Tool, it.Args, it.CallID)
			}
			calls[it.CallID] = it
			order = append(order, it.Tool)
		case "tool_result":
			if c, ok := calls[it.CallID]; !ok || c.Tool != it.Tool {
				t.Errorf("result %s %s: no call", it.Tool, it.CallID)
			}
		}
	}
	want := []string{"plan_add", "plan_add", "agent", "file_edit", "eval", "ask_user", "memory", "plan_update"}
	if len(order) != len(want) {
		t.Fatalf("calls %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("calls %v, want %v", order, want)
		}
	}
	b, err := json.MarshalIndent(&proto.History{Items: items}, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if os.Getenv("DUN_UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(legacyGolden, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(legacyGolden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(b) {
		t.Errorf("%s is not the event (DUN_UPDATE_GOLDEN=1 rewrites it):\n%s", legacyGolden, b)
	}
}
