package tui

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// historyItems is the engine's history event items for harness items.
func historyItems(items []harness.HistoryItem) []proto.HistoryItem {
	b, _ := json.Marshal(items)
	var out []proto.HistoryItem
	_ = json.Unmarshal(b, &out)
	return out
}

// A legacy session (the harness fixture) resumed: the history event the
// engine sends draws every legacy call with its renderer (file_edit's diff
// from its edits), and the profile line is one dim line.
func TestTUI_LegacySessionResumed(t *testing.T) {
	items := harness.SessionHistory(filepath.Join("..", "harness", "testdata", "legacy-session", "20261101-120000.jsonl"))
	raw, err := json.Marshal(proto.History{Items: historyItems(items)})
	if err != nil {
		t.Fatal(err)
	}
	var ev evMsg
	_ = json.Unmarshal(raw, &ev)
	ev["type"] = "history"

	m := resized(newTUIModel(&dunProc{}, "/ws"), 100, 40)
	m = m.feed(ev)
	m = m.feed(evMsg{"type": "notification", "kind": "profile",
		"text": "this session continued under the default profile (it started under legacy)"})
	var tools []string
	edit := ""
	for _, e := range m.convo {
		if e.run == nil {
			continue
		}
		for _, it := range e.run.items {
			tools = append(tools, it.tool)
			if h := callText(it.tool, it.args, 80); h == "" {
				t.Errorf("%s: no head", it.tool)
			}
			rows := plainRows(stepRows(it.tool, it.args, it.result, it.diff, it.output, it.failed, 100))
			if it.tool == "file_edit" {
				edit = rows
			}
		}
	}
	// ask_user is drawn as its question and answer, not a step.
	if got := strings.Join(tools, ","); got != "plan_add,plan_add,agent,file_edit,eval,memory,plan_update" {
		t.Errorf("calls drawn %s", got)
	}
	if got := convoText(m); !strings.Contains(got, "Keep the old API?") {
		t.Errorf("ask_user not drawn:\n%s", got)
	}
	if !strings.Contains(edit, "x := 2") {
		t.Errorf("file_edit body:\n%s", edit)
	}
	if got := convoText(m); !strings.Contains(got, "↻ this session continued under the default profile") {
		t.Errorf("profile line missing:\n%s", got)
	}
}
