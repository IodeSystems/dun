package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// titleforuser_test.go: title_for_user in every tool's schema, out of the
// arguments before anything runs, on the call's record (titleforuser.go).

func def(name string, params any) llm.ToolDef {
	var d llm.ToolDef
	d.Type = "function"
	d.Function.Name = name
	d.Function.Parameters = params
	return d
}

func props(t *testing.T, d llm.ToolDef) map[string]any {
	t.Helper()
	m, ok := d.Function.Parameters.(map[string]any)
	if !ok {
		t.Fatalf("%s: parameters %T", d.Function.Name, d.Function.Parameters)
	}
	p, _ := m["properties"].(map[string]any)
	return p
}

// Every shape of schema takes the property as an optional one; a strict
// tool and one with its own title_for_user are left as they are; the input is
// not changed.
func TestTitleForUser_Inject(t *testing.T) {
	parallel(t)
	strict := true
	st := def("strict", map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}},
		"required": []any{"a"}, "additionalProperties": false})
	st.Function.Strict = &strict
	closed := map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}},
		"required": []string{"path"}, "additionalProperties": false}
	own := map[string]any{"type": "object", "properties": map[string]any{showField: map[string]any{"type": "boolean"}}}
	defs := []llm.ToolDef{
		def("closed", closed),
		def("none", nil),
		def("noprops", map[string]any{"type": "object"}),
		st,
		def("own", own),
		def("raw", json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)),
	}
	out, native := injectShow(defs)
	for _, n := range []int{0, 1, 2, 5} {
		p := props(t, out[n])
		sp, _ := p[showField].(map[string]any)
		if sp["type"] != "string" || sp["description"] != showDesc {
			t.Errorf("%s: title_for_user %v", out[n].Function.Name, p[showField])
		}
	}
	m := out[0].Function.Parameters.(map[string]any)
	if m["additionalProperties"] != false || len(m["required"].([]any)) != 1 || m["required"].([]any)[0] != "path" {
		t.Errorf("closed: required/additionalProperties changed: %v", m)
	}
	if _, ok := closed["properties"].(map[string]any)[showField]; ok {
		t.Error("the input schema was changed")
	}
	if _, ok := props(t, out[3])[showField]; ok {
		t.Error("a strict tool got title_for_user")
	}
	if p := props(t, out[4]); p[showField].(map[string]any)["type"] != "boolean" {
		t.Errorf("a tool's own title_for_user was replaced: %v", p[showField])
	}
	if !native["own"] || len(native) != 1 {
		t.Errorf("native: %v", native)
	}
	if got := stripShowDefs(out, native); len(props(t, got[0])) != 1 || props(t, got[4])[showField] == nil {
		t.Errorf("strip: %v / %v", props(t, got[0]), props(t, got[4]))
	}
}

func TestTitleForUser_Split(t *testing.T) {
	parallel(t)
	for _, c := range []struct{ in, args, show string }{
		{`{"command":"ls"}`, `{"command":"ls"}`, ""},
		{`{"command":"ls","title_for_user":"Listing the files"}`, `{"command":"ls"}`, "Listing the files"},
		{`{"n":12345678901234567890,"title_for_user":"  # Counting\n  more"}`, `{"n":12345678901234567890}`, "Counting"},
		{`{"title_for_user":"**Bold**"}`, `{}`, "Bold"},
		{`{"title_for_user":7,"a":"x"}`, `{"a":"x"}`, ""},
		{`not json title_for_user`, `not json title_for_user`, ""},
	} {
		args, show := splitShow(c.in)
		if args != c.args || show != c.show {
			t.Errorf("splitShow(%s) = %s, %q; want %s, %q", c.in, args, show, c.args, c.show)
		}
	}
}

// watched is a harness a person watches (not --non-interactive).
func watched(c *Config) { c.NonInteractive = false }

// On by default for a watched session: every tool has it, the prompt asks
// for it; the switch off, neither; --non-interactive and --worker, neither
// (nor the thinking-heading sentence).
func TestTitleForUser_OnOffAndModes(t *testing.T) {
	parallel(t)
	has := func(h *Harness) (all, none bool) {
		all, none = true, true
		for _, d := range h.Session.Tools {
			if _, ok := props(t, d)[showField]; ok {
				none = false
			} else {
				all = false
			}
		}
		return
	}
	h, _ := harness(t, watched)
	if all, _ := has(h); !all || len(h.Session.Tools) == 0 {
		t.Errorf("on: not every tool has title_for_user")
	}
	if s := h.Session.System; !strings.Contains(s, systemThinkHeads) || !strings.Contains(s, systemTitleForUser) {
		t.Errorf("on: the prompt's lines are missing:\n%s", s)
	}
	off, _ := harness(t, watched, func(c *Config) { c.NoTitleForUser = true })
	if _, none := has(off); !none {
		t.Error("off: a tool has title_for_user")
	}
	if s := off.Session.System; !strings.Contains(s, systemThinkHeads) || strings.Contains(s, showField) {
		t.Errorf("off: want the thinking line, not title_for_user's:\n%s", s)
	}
	for name, o := range map[string]func(*Config){"non-interactive": func(*Config) {}, "worker": func(c *Config) { c.NonInteractive, c.Worker = false, true }} {
		h, _ := harness(t, o)
		if _, none := has(h); !none {
			t.Errorf("%s: a tool has title_for_user", name)
		}
		if s := h.Session.System; strings.Contains(s, systemThinkHeads) || strings.Contains(s, showField) {
			t.Errorf("%s: the watch lines are in the prompt", name)
		}
	}
}

// A call's title_for_user never reaches the tool: not the chain under it
// (ToolStart's args are what every wrapper sees), not an MCP server (the
// fake logs the arguments it got). It rides ToolStart.
func TestTitleForUser_StrippedBeforeExecAndMCP(t *testing.T) {
	parallel(t)
	var mu sync.Mutex
	starts := map[string]ToolStart{}
	h, logPath := mcpxHarness(t, watched, func(c *Config) {
		c.OnToolStart = func(s ToolStart) { mu.Lock(); starts[s.CallID] = s; mu.Unlock() }
	})
	if _, err := h.SetServerVia(context.Background(), "fake", mcpserver.ScopeSession, mcpserver.ViaDirect); err != nil {
		t.Fatal(err)
	}
	h.control.announcing.Wait()
	h.notes()
	var echo *llm.ToolDef
	for i, d := range h.Session.Tools {
		if d.Function.Name == "fake__echo" {
			echo = &h.Session.Tools[i]
		}
	}
	if echo == nil {
		t.Fatal("no fake__echo")
	}
	if _, ok := props(t, *echo)[showField]; !ok {
		t.Error("an MCP tool has no title_for_user in its schema")
	}
	if out := dispatchCall(t, h, "m1", "fake__echo", map[string]any{"x": 2, showField: "Echoing two back"}); out != "x=2 s=<nil>" {
		t.Errorf("fake__echo: %q", out)
	}
	if out := dispatchCall(t, h, "b1", "bash", map[string]any{"command": "echo hi", showField: "Saying hi"}); !strings.Contains(out, "hi") {
		t.Errorf("bash: %q", out)
	}
	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "call echo") {
		t.Fatalf("the server got no call:\n%s", b)
	}
	if strings.Contains(string(b), showField) {
		t.Errorf("the MCP server got title_for_user:\n%s", b)
	}
	mu.Lock()
	defer mu.Unlock()
	for id, want := range map[string]string{"m1": "Echoing two back", "b1": "Saying hi"} {
		s := starts[id]
		if s.TitleForUser != want {
			t.Errorf("%s: TitleForUser %q, want %q", id, s.TitleForUser, want)
		}
		if _, ok := s.Args[showField]; ok {
			t.Errorf("%s: the args the chain saw have title_for_user: %v", id, s.Args)
		}
	}
}

// History's tool_call item has it out of the args and on its own field, as
// the live event; a tool that declares its own keeps it as an argument.
func TestTitleForUser_History(t *testing.T) {
	parallel(t)
	entries := []agent.Entry{
		{Kind: agent.KindToolCall, ToolName: "bash", ToolCallID: "c1", Content: `{"command":"ls","title_for_user":"Listing the files"}`},
		{Kind: agent.KindToolCall, ToolName: "own", ToolCallID: "c2", Content: `{"title_for_user":true}`},
	}
	names := newClientNames("")
	names.native = map[string]bool{"own": true}
	items := historyItems(entries, names)
	if len(items) != 2 {
		t.Fatalf("items: %+v", items)
	}
	if it := items[0]; it.TitleForUser != "Listing the files" || it.Args[showField] != nil || it.Args["command"] != "ls" {
		t.Errorf("bash item: %+v", it)
	}
	if it := items[1]; it.TitleForUser != "" || it.Args[showField] != true {
		t.Errorf("own item: %+v", it)
	}
}

// refuser is a provider that refuses a request whose tools carry
// title_for_user, as agentkit's client does a 4xx, and records what each
// request's tools held.
type refuser struct {
	mu   sync.Mutex
	sent []bool // per request: a tool had title_for_user
}

func (r *refuser) ChatStream(_ context.Context, _ []llm.Message, tools []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	with := hasShow(tools, nil)
	r.mu.Lock()
	r.sent = append(r.sent, with)
	r.mu.Unlock()
	if with {
		return nil, errors.New(`llm: status 400: {"error":{"message":"Invalid schema for function 'bash': unknown property title_for_user","type":"invalid_request_error"}}`)
	}
	out := make(chan llm.StreamChunk, 2)
	out <- llm.StreamChunk{Content: "ok"}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	close(out)
	return out, nil
}

func drain(t *testing.T, ch <-chan llm.StreamChunk, err error) string {
	t.Helper()
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	var b strings.Builder
	for c := range ch {
		if c.Error != "" {
			t.Fatalf("chunk error: %s", c.Error)
		}
		b.WriteString(c.Content)
	}
	return b.String()
}

// A provider that refuses the schema: the request goes again without it,
// the session turns it off (one notice), the next request goes without it
// unasked, and the rebuilt tools and prompt leave it out.
func TestTitleForUser_AutoOffOnRefusal(t *testing.T) {
	parallel(t)
	{
		var mu sync.Mutex
		var notes []string
		h, _ := harness(t, watched, func(c *Config) {
			c.OnNotify = func(s string) { mu.Lock(); notes = append(notes, s); mu.Unlock() }
		})
		r := &refuser{}
		tools := h.Session.Tools
		if !hasShow(tools, nil) {
			t.Fatal("the tools have no title_for_user")
		}
		if ch, err := h.showSend(context.Background(), r, nil, tools, nil); drain(t, ch, err) != "ok" {
			t.Error("first: not ok")
		}
		if ch, err := h.showSend(context.Background(), r, nil, tools, nil); drain(t, ch, err) != "ok" {
			t.Error("second: not ok")
		}
		r.mu.Lock()
		if want := []bool{true, false, false}; len(r.sent) != 3 || r.sent[0] != want[0] || r.sent[1] || r.sent[2] {
			t.Errorf("requests carried title_for_user: %v, want %v", r.sent, want)
		}
		r.mu.Unlock()
		if !h.showOff.Load() {
			t.Error("not off after a refusal")
		}
		mu.Lock()
		n := 0
		for _, s := range notes {
			if strings.Contains(s, showField) {
				n++
			}
		}
		mu.Unlock()
		if n != 1 {
			t.Errorf("notices about it: %d, want 1 (%v)", n, notes)
		}
		// applyTools ran the rebuild (no turn held the lock).
		if hasShow(h.Session.Tools, nil) || strings.Contains(h.Session.System, systemTitleForUser) {
			t.Error("the rebuilt tools or prompt still carry title_for_user")
		}
	}
}

// Other provider errors are not a refusal of the schema.
func TestTitleForUser_SchemaRefusal(t *testing.T) {
	parallel(t)
	for msg, want := range map[string]bool{
		`llm: status 400: unknown property title_for_user`:                                                               true,
		`llm: status 400: {"error":{"message":"Invalid schema for function 'read': In context=('properties',), extra"}}`: true,
		`llm: status 422: tools[3].function.parameters: additionalProperties not allowed`:                                true,
		`llm: status 400: exceed_context_size_error parameters`:                                                          false,
		`llm: status 500: title_for_user`:                                                                                false,
		`llm: status 429: rate limit`:                                                                                    false,
		`llm: input too large for this endpoint (status 400, not retried)`:                                               false,
	} {
		if got := schemaRefusal(msg); got != want {
			t.Errorf("schemaRefusal(%q) = %v, want %v", msg, got, want)
		}
	}
}
