package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// A round of two calls through dund, the bridge and the gateway: both go
// pending at their write, each runs from its update to in_progress, so
// the second is pending while the first runs (docs/dun-acp.md "The
// incremental load", R5: a call's state).
func TestToolCall_PendingUntilItsDispatch(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dund, a bridge and a gateway")
	}
	t.Parallel()
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "text/event-stream")
		results := 0
		for _, m := range req.Messages {
			if m.Role == "tool" {
				results++
			}
		}
		if results > 0 {
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			return
		}
		calls := []any{}
		for i, c := range []string{"echo one", "echo two"} {
			args, _ := json.Marshal(map[string]string{"command": c})
			calls = append(calls, map[string]any{"index": i, "id": fmt.Sprintf("call_%d", i+1), "type": "function",
				"function": map[string]any{"name": "bash", "arguments": string(args)}})
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": calls}}}})
		fmt.Fprintf(w, "data: %s\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}]}\n\ndata: [DONE]\n\n", b)
	}))
	t.Cleanup(llm.Close)
	exe := testDun(t)
	home, err := os.MkdirTemp("", "dx") // short: socket paths
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	d := startCrossDundIn(t, home, exe, llm.URL, "--dun", exe)
	g := startGateway(t, d, exe, t.TempDir())
	sid := g.newSession(t.TempDir())
	g.prompt(sid, "run both")
	var steps []string
	if !testwait.Eventually(t, func() bool {
		steps = steps[:0]
		for _, l := range g.logLines(sid, true) {
			var m struct {
				Params struct {
					Update struct {
						Kind   string `json:"sessionUpdate"`
						ID     string `json:"toolCallId"`
						Status string `json:"status"`
					} `json:"update"`
				} `json:"params"`
			}
			_ = json.Unmarshal([]byte(l), &m)
			if u := m.Params.Update; u.ID != "" && u.Status != "" {
				steps = append(steps, strings.TrimPrefix(u.ID, "call_")+"="+u.Status)
			}
		}
		return len(steps) >= 6
	}) {
		t.Fatalf("the calls' states %v", steps)
	}
	if want := "[1=pending 2=pending 1=in_progress 1=completed 2=in_progress 2=completed]"; fmt.Sprint(steps) != want {
		t.Fatalf("the calls' states %v, want %s", steps, want)
	}
}
