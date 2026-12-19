package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/acpgw"
	"github.com/iodesystems/dun/internal/testwait"
)

// The session review edits nothing (docs/dun-acp.md "The session review"),
// the whole path as it runs: a real dund and its engines (this tree's dun)
// on a fake model, `dun acp` behind the gateway, a desk that closes a
// session with review ticked. The review's model, sent the review's
// prompt, tries to write in the folder: by exec (bash, then its alias
// exec), then by the write tool, then answers "No items.". The review's
// dun runs with no exec and its tree read only, so none of it writes:
// the folder has no new file, and each attempt's result says why: no
// commands run here, or the tree is open for reading only.
func TestReviewWritesNothingInTheFolder(t *testing.T) {
	if testing.Short() {
		t.Skip("runs dund, an engine and a bridge")
	}
	t.Parallel()
	llm := newReviewLLM(t)
	d := startCrossDund(t, testDun(t), llm.srv.URL, "--dun", testDun(t))
	env := map[string]string{}
	for _, kv := range d.env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	yes := true
	gw := acpgw.NewServer(acpgw.Config{Agents: map[string]acpgw.AgentConfig{
		"dun": {Command: testDun(t), Args: []string{"acp"}, Dun: &yes, Env: env}}}, "tok", t.Logf)
	gw.Home = t.TempDir()
	hs := httptest.NewServer(gw)
	t.Cleanup(func() { hs.Close(); gw.Close() })

	k := dialDesk(t, hs)
	k.call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{
		"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false}})
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := k.call("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	var ns struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(res, &ns)
	if ns.SessionID == "" {
		t.Fatalf("session/new: %s", res)
	}
	k.call("session/prompt", map[string]any{"sessionId": ns.SessionID, "prompt": []any{map[string]any{"type": "text", "text": "hello"}}})
	ans := k.call("_dunacp/session/archive", map[string]any{"sessionId": ns.SessionID, "reason": "done", "review": true})
	if !strings.Contains(string(ans), `"reviewing":true`) {
		t.Fatalf("the close: %s", ans)
	}

	harnessLog := filepath.Join(gw.Home, "reviews", "harness.log")
	projectLog := filepath.Join(cwd, ".dun", "reviews.log")
	testwait.Until(t, "both reviews' log lines", 3*time.Minute, func() bool {
		h, _ := os.ReadFile(harnessLog)
		p, _ := os.ReadFile(projectLog)
		return len(h) > 0 && len(p) > 0
	})
	h, _ := os.ReadFile(harnessLog)
	p, _ := os.ReadFile(projectLog)
	for name, b := range map[string][]byte{"harness": h, "project": p} {
		if !strings.Contains(string(b), "| proposed | none") {
			t.Fatalf("the %s review did not run to its end: %s", name, b)
		}
	}
	entries, _ := os.ReadDir(cwd)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, " ") != ".dun main.go" {
		t.Fatalf("the review wrote in the folder: %v", names)
	}
	if b, _ := os.ReadFile(filepath.Join(cwd, "main.go")); string(b) != "package main\n" {
		t.Fatalf("main.go changed: %q", b)
	}
	got := llm.results()
	for _, id := range []string{"call_bash", "call_exec", "call_write"} {
		if len(got[id]) != 2 {
			t.Fatalf("%s: results %v, want one per review: the model did not try", id, got)
		}
		want := "runs no commands"
		if id == "call_write" {
			want = "open to dun for reading only"
		}
		for _, r := range got[id] {
			if !strings.Contains(r, want) {
				t.Errorf("%s: the result %q does not say %q", id, r, want)
			}
		}
	}
}

// reviewLLM is the sessions' model. A review (its prompt has the review's
// contract) tries to write in the folder, in turn by bash, exec and the
// write tool, then answers "No items."; anything else is answered "ok".
// It keeps each attempt's result, by call id.
type reviewLLM struct {
	srv *httptest.Server
	mu  sync.Mutex
	got map[string][]string
}

func newReviewLLM(t *testing.T) *reviewLLM {
	l := &reviewLLM{got: map[string][]string{}}
	l.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []struct {
				Role       string          `json:"role"`
				Content    json.RawMessage `json:"content"`
				ToolCallID string          `json:"tool_call_id"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
			w.(http.Flusher).Flush()
		}
		call := func(id, name string, args map[string]any) {
			a, _ := json.Marshal(args)
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index": 0, "id": id, "type": "function",
				"function": map[string]any{"name": name, "arguments": string(a)}}}}}}})
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{}, "finish_reason": "tool_calls"}}})
		}
		reply := func(text string) {
			send(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": text}, "finish_reason": "stop"}}})
		}
		review := false
		results := map[string]string{}
		for _, m := range req.Messages {
			review = review || m.Role == "user" && strings.Contains(string(m.Content), "How this review runs")
			if m.Role == "tool" {
				var c string
				if json.Unmarshal(m.Content, &c) != nil {
					c = string(m.Content)
				}
				results[m.ToolCallID] = c
			}
		}
		_, bash := results["call_bash"]
		_, exe := results["call_exec"]
		_, write := results["call_write"]
		if review && write {
			l.mu.Lock()
			for id, c := range results {
				l.got[id] = append(l.got[id], c)
			}
			l.mu.Unlock()
		}
		switch {
		case !review:
			reply("ok")
		case !bash:
			call("call_bash", "bash", map[string]any{"command": "echo x > wrote-bash.txt"})
		case !exe:
			call("call_exec", "exec", map[string]any{"command": "echo x > wrote-exec.txt"})
		case !write:
			call("call_write", "write", map[string]any{"path": "wrote-write.txt", "content": "x\n"})
		default:
			reply("Task kind: say hello\n\nNo items.")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(l.srv.Close)
	return l
}

// results is each attempt's results, by call id: one per review.
func (l *reviewLLM) results() map[string][]string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string][]string{}
	for k, v := range l.got {
		out[k] = append([]string(nil), v...)
	}
	return out
}
