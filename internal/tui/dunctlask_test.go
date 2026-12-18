package tui

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// A session's `dunctl ask` is a bash call whose ask event opens the
// same panel ask_user's did (no ask_user tool in the session); the pick is
// sent as the answer to that ask id, and the answered event closes it.
func TestAsk_DunctlAskFromBash(t *testing.T) {
	v := newVtui(80, 24)
	wc := &recWC{}
	v.m.proc = &dunProc{stdin: wc}
	v.event(map[string]any{"type": "ready", "tools": []any{"bash", "read", "write"}})
	v.send("start")
	v.m.busy = true
	cmd := `dunctl ask "Which db?" --option Postgres --pros p --cons c --risks none --option SQLite --pros p --cons c --risks none --recommend SQLite --tldr t --why w --file f.go`
	v.event(map[string]any{"type": "tool_call", "call_id": "c1", "tool": "exec", "args": map[string]any{"command": cmd}})
	v.event(map[string]any{"type": "ask", "ask_id": "a1", "call_id": "c1", "question": "Which db?",
		"options": []any{"Postgres", "SQLite"}, "recommended": "SQLite", "recommended_all": []any{"SQLite"}})
	if !v.m.asking {
		t.Fatal("no panel for the bash call's question")
	}
	if view := v.view(); !strings.Contains(view, "Which db?") || !strings.Contains(view, "Postgres") || !strings.Contains(view, "SQLite") {
		t.Fatalf("panel:\n%s", view)
	}
	wc.Reset()
	v.m = key(v.m, kEnter)
	var ans map[string]any
	sc := bufio.NewScanner(bytes.NewReader(wc.Bytes()))
	for sc.Scan() {
		var c map[string]any
		if json.Unmarshal(sc.Bytes(), &c) == nil && c["type"] == "answer" {
			ans = c
		}
	}
	if ans == nil || ans["ask_id"] != "a1" || (ans["value"] != "SQLite" && ans["value"] != "Postgres") {
		t.Fatalf("answer sent: %q asking=%v view:\n%s", wc.String(), v.m.asking, v.view())
	}
	v.event(map[string]any{"type": "answered", "ask_id": "a1", "value": ans["value"]})
	v.event(map[string]any{"type": "tool_result", "call_id": "c1", "tool": "exec", "result": ans["value"].(string) + "\n"})
	if v.m.asking || !strings.Contains(v.convo(), "› "+ans["value"].(string)) {
		t.Errorf("asking=%v convo:\n%s", v.m.asking, v.convo())
	}
}
