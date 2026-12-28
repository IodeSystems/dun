package harness

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/std/testwait"
)

// Excerpts of real chat templates (2026-12-07), the parts that decide.
const (
	// Qwen3 / Qwen4: reasoning for assistant messages after the last user query.
	qwenTemplate = `{%- for message in messages[::-1] %}{%- set index = (messages|length - 1) - loop.index0 %}
{%- if ns.multi_step_tool and message.role == "user" %}{%- set ns.last_query_index = index %}{%- endif %}{%- endfor %}
{%- elif message.role == "assistant" %}{%- set reasoning_content = '' %}
{%- if message.reasoning_content is string %}{%- set reasoning_content = message.reasoning_content %}{%- endif %}
{%- if loop.index0 > ns.last_query_index %}{{- '<|im_start|>' + message.role + '\n<think>\n' + reasoning_content.strip('\n') + '\n</think>\n\n' + content }}`
	// GLM 4.5: m.reasoning_content after the last user message.
	glmTemplate = `{%- elif m.role == 'assistant' -%}{%- set reasoning_content = '' %}
{%- if m.reasoning_content is string %}{%- set reasoning_content = m.reasoning_content %}{%- endif -%}
{%- if loop.index0 > ns.last_user_index and reasoning_content -%}{{ '\n<think>' + reasoning_content.strip() + '</think>'}}`
	// DeepSeek R1 (llama.cpp GGUF): the thinking is cut out of the content.
	r1Template = `{% if message['role'] == 'assistant' %}{% set content = message['content'] %}
{% if '</think>' in content %}{% set content = content.split('</think>')[-1] %}{% endif %}{{'<｜Assistant｜>' + content + '<｜end▁of▁sentence｜>'}}{% endif %}`
)

func TestReplayDeclared_Families(t *testing.T) {
	parallel(t)
	for _, tc := range []struct {
		model        string
		wants, known bool
	}{
		{"claude-opus-4-5", true, true},
		{"anthropic/claude-sonnet-4.5", true, true},
		{"deepseek-r1", false, true},
		{"deepseek-chat", true, true},
		{"deepseek-reasoner", true, true},
		{"deepseek/deepseek-v3.2", true, true},
		{"deepseek-v4-pro", true, true},
		{"DeepSeek-R1-Distill-Qwen-32B", false, true}, // R1 before Qwen
		{"Qwen3-6-27B-MPT", true, true},
		{"Qwen4-35B-A3B-UD-Q4_K_XL", true, true},
		{"qwen/qwen3.5-122b", true, true},
		{"moonshotai/Kimi-K2-Thinking", true, true},
		{"kimi-k2-instruct", false, false},
		{"MiniMax-M2", true, true},
		{"zai-org/GLM-4.5-Air", true, true},
		{"glm-4.6", true, true},
		{"GLM-5.3", true, true},
		{"glm-4-9b", false, false},
		{"qwen2.5-coder-32b", false, false},
		{"gpt-4o", false, false},
		{"basalt", false, false},
	} {
		mode, known, why := declaredReplay(tc.model)
		wants := mode != agent.ReplayNone
		if wants != tc.wants || known != tc.known {
			t.Errorf("%s: wants %v known %v, want %v %v", tc.model, wants, known, tc.wants, tc.known)
		}
		if known && why == "" {
			t.Errorf("%s: a row with no reason", tc.model)
		}
	}
}

func TestTemplateRendersReasoning(t *testing.T) {
	parallel(t)
	for name, tc := range map[string]struct {
		tmpl string
		want bool
	}{
		"qwen":    {qwenTemplate, true},
		"glm":     {glmTemplate, true},
		"bracket": {`{% if message["reasoning_content"] %}<think>{{ message["reasoning_content"] }}</think>{% endif %}`, true},
		"r1":      {r1Template, false},
		"plain":   {`{% for message in messages %}{{ message.role }}: {{ message.content }}{% endfor %}`, false},
	} {
		if got := templateRendersReasoning(tc.tmpl); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// propsServer is a fake llama-server or corrallm: props answers the paths it
// knows; every other path gets an HTML page, as corrallm's UI answers.
func propsServer(t *testing.T, props map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Path
		if r.URL.RawQuery != "" {
			key += "?" + r.URL.RawQuery
		}
		if body, ok := props[key]; ok {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, body)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<!doctype html><html><body>corrallm</body></html>")
	}))
	t.Cleanup(srv.Close)
	return srv
}

func propsJSON(tmpl string) string {
	b, _ := json.Marshal(map[string]any{"chat_template": tmpl,
		"default_generation_settings": map[string]any{"n_ctx": 131072}})
	return string(b)
}

func TestPropsTemplate_WhereItIs(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	// A direct llama-server: the bare /props.
	srv := propsServer(t, map[string]string{"/props": propsJSON(qwenTemplate)})
	if tmpl, from, _, ok := propsTemplate(ctx, Endpoint{URL: srv.URL + "/v1", Model: "q"}); !ok || !templateRendersReasoning(tmpl) || !strings.HasSuffix(from, "/props") {
		t.Errorf("llama-server: %v %q", ok, from)
	}
	// corrallm's passthrough: /props?model=<id>; its bare /props is HTML.
	srv = propsServer(t, map[string]string{"/props?model=Qwen%2FQwen4": propsJSON(qwenTemplate)})
	if _, from, _, ok := propsTemplate(ctx, Endpoint{URL: srv.URL, Model: "Qwen/Qwen4"}); !ok || !strings.Contains(from, "?model=") {
		t.Errorf("corrallm passthrough: %v %q", ok, from)
	}
	// No passthrough yet: HTML everywhere is no template, not an error.
	srv = propsServer(t, nil)
	if _, _, _, ok := propsTemplate(ctx, Endpoint{URL: srv.URL + "/v1", Model: "q"}); ok {
		t.Error("an HTML page read as props")
	}
	// No server at all.
	if _, _, _, ok := propsTemplate(ctx, Endpoint{URL: "http://127.0.0.1:1", Model: "q"}); ok {
		t.Error("a closed port read as props")
	}
}

// A server that renders prompts in code (basalt) has no Jinja template; its
// chat_template_caps.supports_preserve_reasoning says it instead, and
// outranks a template where both are present (corrallm, 2026-12-07).
func TestPropsTemplate_PreserveCaps(t *testing.T) {
	parallel(t)
	ctx := context.Background()
	caps := func(tmpl string, preserve bool) string {
		b, _ := json.Marshal(map[string]any{"chat_template": tmpl,
			"chat_template_caps": map[string]any{"supports_tool_calls": true, "supports_preserve_reasoning": preserve}})
		return string(b)
	}
	srv := propsServer(t, map[string]string{"/props?model=local-qwen4-35b-a3b": caps("qwen4 encoder (serve/models/qwen4_encoding.py)", true)})
	tmpl, _, pr, ok := propsTemplate(ctx, Endpoint{URL: srv.URL + "/v1", Model: "local-qwen4-35b-a3b"})
	if !ok || pr == nil || !*pr || templateRendersReasoning(tmpl) {
		t.Fatalf("basalt caps: ok %v preserve %v", ok, pr)
	}
	srv = propsServer(t, map[string]string{"/props": caps(qwenTemplate, false)})
	if _, _, pr, ok := propsTemplate(ctx, Endpoint{URL: srv.URL + "/v1", Model: "q"}); !ok || pr == nil || *pr {
		t.Fatalf("caps false beside a template: ok %v preserve %v", ok, pr)
	}
	// No caps key: nil, the template decides.
	srv = propsServer(t, map[string]string{"/props": propsJSON(qwenTemplate)})
	if _, _, pr, _ := propsTemplate(ctx, Endpoint{URL: srv.URL + "/v1", Model: "q"}); pr != nil {
		t.Fatalf("no caps read as %v", *pr)
	}
}

// The template's answer is recorded (declared, the endpoint's claim), stored,
// and decides for a model the family table does not know.
func TestResolveReplay_TemplateRecordedAndStored(t *testing.T) {
	capsHome(t)
	t.Setenv(replayEnv, "")
	srv := propsServer(t, map[string]string{"/props": propsJSON(qwenTemplate)})
	c := llm.NewClient(srv.URL+"/v1", "", "basalt")
	TrackCaps(c, "")
	got := resolveReplay(context.Background(), Endpoint{URL: srv.URL + "/v1", Model: "basalt"}, c)
	if got.mode != agent.ReplayTurn || got.source != "template" {
		t.Fatalf("got %s, want turn from the template", got)
	}
	snap := c.Capabilities()
	f := LoadCaps(snap.Endpoint, snap.Model).Facts[llm.CapReasoningReplay]
	if f.Value != replayWanted || f.Source != llm.SourceDeclared || !strings.Contains(f.Evidence, "chat_template") {
		t.Errorf("stored %+v, want wanted/declared from the chat_template", f)
	}
}

// A template read that no longer renders reasoning removes the stored claim
// from the template that did, and says none: the template does not read it.
func TestResolveReplay_TemplateWithoutReasoningRemovesStaleClaim(t *testing.T) {
	capsHome(t)
	t.Setenv(replayEnv, "")
	srv := propsServer(t, map[string]string{"/props": propsJSON(r1Template)})
	c := llm.NewClient(srv.URL+"/v1", "", "some-gguf")
	TrackCaps(c, "")
	c.SetCapabilities(llm.Capabilities{Facts: map[string]llm.Fact{llm.CapReasoningReplay: {
		Value: replayWanted, Source: llm.SourceDeclared, Evidence: "an older template", At: time.Now()}}})
	got := resolveReplay(context.Background(), Endpoint{URL: srv.URL + "/v1", Model: "some-gguf"}, c)
	if got.mode != agent.ReplayNone || got.source != "template" {
		t.Errorf("got %s, want none (template)", got)
	}
	if _, ok := c.Capabilities().Facts[llm.CapReasoningReplay]; ok {
		t.Error("the stale template claim was kept")
	}
}

func TestDecideReplay_Precedence(t *testing.T) {
	parallel(t)
	refused := llm.Fact{Value: replayRefused, Source: llm.SourceRefused, Evidence: "400 reasoning_content was unexpected"}
	wanted := llm.Fact{Value: replayWanted, Source: llm.SourceDeclared, Evidence: "GET /props"}
	for name, tc := range map[string]struct {
		fact     llm.Fact
		has      bool
		override string
		model    string
		mode     agent.ReasoningReplay
		source   string
	}{
		"learned beats override":   {refused, true, "turn", "qwen3", agent.ReplayNone, "learned"},
		"learned beats family":     {refused, true, "", "claude-x", agent.ReplayNone, "learned"},
		"override beats template":  {wanted, true, "none", "", agent.ReplayNone, "override"},
		"override turns it on":     {llm.Fact{}, false, "turn", "gpt-4o", agent.ReplayTurn, "override"},
		"template beats family":    {wanted, true, "", "deepseek-r1-gguf", agent.ReplayTurn, "template"},
		"family yes":               {llm.Fact{}, false, "", "Qwen4-35B-A3B", agent.ReplayTurn, "declared"},
		"family no":                {llm.Fact{}, false, "", "deepseek-r1", agent.ReplayNone, "declared"},
		"deepseek wants all":       {llm.Fact{}, false, "", "deepseek-chat", agent.ReplayAll, "declared"},
		"unknown sends the turn's": {llm.Fact{}, false, "", "gpt-4o", agent.ReplayTurn, "unknown"},
		"invalid override ignored": {llm.Fact{}, false, "all", "gpt-4o", agent.ReplayTurn, "unknown"},
		"glimmer from adapt":       {llm.Fact{}, false, "", "local-muse-glimmer-1.5-30b", agent.ReplayTurn, "declared"},
	} {
		got := decideReplay(tc.fact, tc.has, tc.override, tc.model)
		if got.mode != tc.mode || got.source != tc.source {
			t.Errorf("%s: got %s, want %q from %s", name, got, tc.mode, tc.source)
		}
		if got.mode == agent.ReplayAll && !strings.Contains(tc.model, "deepseek") {
			t.Errorf("%s: reasoning never goes back across user turns", name)
		}
	}
}

// Learned: an endpoint that 400s on the replayed field. agentkit records the
// refusal and resends without it; dun stores it, a template claim cannot
// replace it, and the session's policy turns replay off before the next build.
func TestReplay_RefusalLearnedStoredAndTurnedOff(t *testing.T) {
	capsHome(t)
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		if strings.Contains(string(b), `"reasoning_content"`) {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"Additional properties are not allowed ('reasoning_content' was unexpected)","code":400}}`)
			return
		}
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	c := llm.NewClient(srv.URL+"/v1", "", "strict")
	c.SetReasoningDialect(llm.DialectLlamaCpp)
	c.RetryBudget = time.Millisecond
	TrackCaps(c, "")
	msgs := []llm.Message{{Role: "user", Content: "fix it"},
		{Role: "assistant", Content: "", Reasoning: "read the file first", ToolCalls: []llm.ToolCall{{ID: "t1", Type: "function"}}},
		{Role: "tool", ToolCallID: "t1", Content: "file"}}
	if _, err := c.ChatWithOpts(context.Background(), msgs, nil, nil); err != nil {
		t.Fatalf("the refused request was not resent without the field: %v", err)
	}
	if len(bodies) != 2 || strings.Contains(bodies[1], "reasoning_content") {
		t.Fatalf("%d requests; the resend must drop reasoning_content", len(bodies))
	}
	fact, ok := replayFact(c)
	if !ok || fact.Value != replayRefused {
		t.Fatalf("refusal not learned: %+v", fact)
	}
	if recordTemplateReplay(c, true, "GET /props") {
		t.Error("a template claim replaced the learned refusal")
	}
	pol := agent.ShaperPolicy{ReplayReasoning: agent.ReplayTurn}
	replayLearnedOff(&pol, c)
	if pol.ReplayReasoning != agent.ReplayNone {
		t.Error("the session kept replaying after the refusal")
	}
	snap := c.Capabilities()
	testwait.Until(t, "the refusal stored", 0, func() bool {
		return LoadCaps(snap.Endpoint, snap.Model).Facts[llm.CapReasoningReplay].Value == replayRefused
	})
	// A new client is seeded with it, and the decision says learned.
	c2 := llm.NewClient(srv.URL+"/v1", "", "strict")
	TrackCaps(c2, "")
	f2, has := replayFact(c2)
	if got := decideReplay(f2, has, "", "strict"); got.source != "learned" {
		t.Errorf("a new client decided %s, want learned", got)
	}
}

// End to end through the harness: within a turn the tool loop's reasoning
// goes back; the next user turn carries none of it.
func TestHarness_ReplaysOnlyTheTurnsReasoning(t *testing.T) {
	t.Setenv(replayEnv, "turn")
	call := func(id string) roundFn {
		return func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
			out <- llm.StreamChunk{Reasoning: "plan " + id}
			tc := &llm.ToolCall{ID: id, Type: "function"}
			tc.Function.Name, tc.Function.Arguments = "nope", "{}"
			out <- llm.StreamChunk{ToolCall: tc}
			out <- llm.StreamChunk{Done: true, FinishReason: "tool_calls", Usage: &llm.Usage{}}
		}
	}
	answer := func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
		out <- llm.StreamChunk{Content: "done"}
		out <- llm.StreamChunk{Done: true, FinishReason: "stop", Usage: &llm.Usage{}}
	}
	r := &scriptRunner{rounds: []roundFn{call("a"), answer, call("b"), answer}}
	h := startScripted(t, r)
	h.awaitProbes(context.Background()) // the decision is adopted off Start's path
	if h.shaper.Policy.ReplayReasoning != agent.ReplayTurn {
		t.Fatalf("policy %q, want turn", h.shaper.Policy.ReplayReasoning)
	}
	if _, err := h.Ask(context.Background(), "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Ask(context.Background(), "second"); err != nil {
		t.Fatal(err)
	}
	reasoning := func(msgs []llm.Message) []string {
		var out []string
		for _, m := range msgs {
			if m.Role == "assistant" && m.Reasoning != "" {
				out = append(out, m.Reasoning)
			}
		}
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sent) != 4 {
		t.Fatalf("%d rounds, want 4", len(r.sent))
	}
	if got := reasoning(r.sent[1]); len(got) != 1 || got[0] != "plan a" {
		t.Errorf("round 2 (same turn) carried %q, want [plan a]", got)
	}
	if got := reasoning(r.sent[2]); len(got) != 0 {
		t.Errorf("the next user turn carried %q, want none", got)
	}
	if got := reasoning(r.sent[3]); len(got) != 1 || got[0] != "plan b" {
		t.Errorf("round 4 carried %q, want [plan b] only", got)
	}
}

// Unknown (no endpoint, no override): the best request, this turn's
// reasoning; a refusal is learned and resent without it.
func TestHarness_UnknownReplaysTheTurn(t *testing.T) {
	t.Setenv(replayEnv, "")
	r := &scriptRunner{}
	h := startScripted(t, r)
	h.awaitProbes(context.Background()) // the decision is adopted off Start's path
	if h.shaper.Policy.ReplayReasoning != agent.ReplayTurn {
		t.Errorf("policy %q, want turn", h.shaper.Policy.ReplayReasoning)
	}
}
