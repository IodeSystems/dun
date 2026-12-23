package harness

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

// The legacy tools an old session's history names; the default profile
// declares none of them.
var legacyToolNames = []string{"file_edit", "plan_add", "plan_update", "eval", "ask_user", "memory"}

// legacyWireHistory is a conversation whose assistant turns call the
// legacy tools, each answered by its tool message.
func legacyWireHistory() []llm.Message {
	msgs := []llm.Message{{Role: "system", Content: "s"}, {Role: "user", Content: "go"}}
	for i, name := range legacyToolNames {
		id := "call_" + name
		tc := llm.ToolCall{ID: id, Type: "function"}
		tc.Function.Name = name
		tc.Function.Arguments = `{"n":` + string(rune('0'+i)) + `}`
		msgs = append(msgs,
			llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{tc}},
			llm.Message{Role: "tool", ToolCallID: id, Content: name + " ok"})
	}
	return append(msgs, llm.Message{Role: "user", Content: "continue"})
}

// wireTools are the default profile's tools: bash, read, write.
func wireTools() []llm.ToolDef {
	var out []llm.ToolDef
	for _, n := range []string{"bash", "read", "write"} {
		var d llm.ToolDef
		d.Type = "function"
		d.Function.Name = n
		d.Function.Description = n
		d.Function.Parameters = map[string]any{"type": "object", "properties": map[string]any{}}
		out = append(out, d)
	}
	return out
}

const anthropicOKStream = "event: message_start\ndata: " +
	`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","content":[],"model":"claude-x","usage":{"input_tokens":1,"output_tokens":1}}}` +
	"\n\nevent: content_block_start\ndata: " + `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}` +
	"\n\nevent: content_block_delta\ndata: " + `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}` +
	"\n\nevent: content_block_stop\ndata: " + `{"type":"content_block_stop","index":0}` +
	"\n\nevent: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}` +
	"\n\nevent: message_stop\ndata: " + `{"type":"message_stop"}` + "\n\n"

// bodyServer answers one chat request (OpenAI SSE, or the Messages API's
// when messages) and keeps its body and path.
func bodyServer(t *testing.T, messages bool) (*httptest.Server, func() (string, map[string]any)) {
	t.Helper()
	var mu sync.Mutex
	var path string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		path, body = r.URL.Path, nil
		_ = json.Unmarshal(b, &body)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if messages {
			io.WriteString(w, anthropicOKStream)
			return
		}
		io.WriteString(w, okReply)
	}))
	t.Cleanup(srv.Close)
	return srv, func() (string, map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		return path, body
	}
}

// N1(a), docs/sessions.md "Resuming an old session": agentkit sends a history
// whose tool calls name tools the request does not declare unchanged, in
// every dialect, and the body stays valid by the dialect's own rules (each
// call answered by its result, by id; the tools list non-empty). So an old
// session whose calls name tools gone since needs no rewrite of its
// history for any of them.
func TestLegacyHistory_WireEveryDialect(t *testing.T) {
	parallel(t)
	for _, tc := range []struct {
		name     string
		dialect  string
		messages bool
		model    string
	}{
		{"llamacpp", llm.DialectLlamaCpp, false, "m"},
		{"openai", llm.DialectOpenAI, false, "m"},
		{"openrouter", llm.DialectOpenRouter, false, "m"},
		{"anthropic-compat", llm.DialectAnthropic, false, "claude-x"},
		{"anthropic-messages", "", true, "claude-x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, sent := bodyServer(t, tc.messages)
			c := llm.NewClient(srv.URL+"/v1", "k", tc.model)
			c.MessagesAPI = tc.messages
			if tc.dialect != "" {
				c.SetReasoningDialect(tc.dialect)
			}
			c.RetryBudget = time.Millisecond
			text, errMsg, _, err := collectText(context.Background(), c, legacyWireHistory(), wireTools(), &llm.ChatOpts{})
			if err != nil || errMsg != "" || text == "" {
				t.Fatalf("request: %q %q %v", text, errMsg, err)
			}
			path, body := sent()
			if tc.messages {
				if path != "/v1/messages" {
					t.Fatalf("path %s", path)
				}
				checkMessagesBody(t, body)
				return
			}
			if path != "/v1/chat/completions" {
				t.Fatalf("path %s", path)
			}
			checkChatBody(t, body)
		})
	}
}

// checkChatBody: every legacy call is in the body under its own name, each
// assistant tool call has a tool message with its id after it, and the
// tools are bash, read, write (this test's own wireTools, not the
// harness's list).
func checkChatBody(t *testing.T, body map[string]any) {
	t.Helper()
	if got := wireToolNames(body, func(tl map[string]any) string { return wireStr(tl["function"], "name") }); got != "bash,read,write" {
		t.Errorf("tools %s", got)
	}
	msgs, _ := body["messages"].([]any)
	var called []string
	answered := map[string]bool{}
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		if id, _ := mm["tool_call_id"].(string); mm["role"] == "tool" && id != "" {
			answered[id] = true
		}
	}
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		calls, _ := mm["tool_calls"].([]any)
		for _, c := range calls {
			cm, _ := c.(map[string]any)
			called = append(called, wireStr(cm["function"], "name"))
			if id, _ := cm["id"].(string); !answered[id] {
				t.Errorf("call %s has no tool message", id)
			}
		}
	}
	if got, want := strings.Join(called, ","), strings.Join(legacyToolNames, ","); got != want {
		t.Errorf("calls sent %s, want %s", got, want)
	}
}

// checkMessagesBody is checkChatBody for the Messages API: tool_use blocks
// by name, each with a tool_result in the next user message.
func checkMessagesBody(t *testing.T, body map[string]any) {
	t.Helper()
	if got := wireToolNames(body, func(tl map[string]any) string { s, _ := tl["name"].(string); return s }); got != "bash,read,write" {
		t.Errorf("tools %s", got)
	}
	msgs, _ := body["messages"].([]any)
	var used []string
	for i, m := range msgs {
		mm, _ := m.(map[string]any)
		blocks, _ := mm["content"].([]any)
		for _, b := range blocks {
			bm, _ := b.(map[string]any)
			if bm["type"] != "tool_use" {
				continue
			}
			used = append(used, bm["name"].(string))
			found := false
			if i+1 < len(msgs) {
				next, _ := msgs[i+1].(map[string]any)
				nb, _ := next["content"].([]any)
				for _, x := range nb {
					xm, _ := x.(map[string]any)
					found = found || (next["role"] == "user" && xm["type"] == "tool_result" && xm["tool_use_id"] == bm["id"])
				}
			}
			if !found {
				t.Errorf("tool_use %v has no tool_result after it", bm["id"])
			}
		}
	}
	if got, want := strings.Join(used, ","), strings.Join(legacyToolNames, ","); got != want {
		t.Errorf("tool_use sent %s, want %s", got, want)
	}
}

func wireToolNames(body map[string]any, name func(map[string]any) string) string {
	tools, _ := body["tools"].([]any)
	var out []string
	for _, tl := range tools {
		m, _ := tl.(map[string]any)
		out = append(out, name(m))
	}
	return strings.Join(out, ",")
}

func wireStr(v any, k string) string {
	m, _ := v.(map[string]any)
	s, _ := m[k].(string)
	return s
}
