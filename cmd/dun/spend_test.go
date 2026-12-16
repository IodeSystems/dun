package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/spendmeter"
)

var spendNow = time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC)

// The snapshot → wire mapping keeps "not reported" absent.
func TestSpendProto(t *testing.T) {
	m := spendmeter.NewMeter()
	if p := spendProto(m.Snapshot(), spendNow); p.Session != nil || p.LastTurn != nil || p.Key != nil || p.Limits != nil || p.ModelSpend != nil {
		t.Errorf("empty meter = %+v", p)
	}
	m.Note(llm.Usage{
		Cost: llm.Cost{Amount: 0.5, Currency: "USD", Reported: true},
		Limits: llm.RateLimits{Reported: true,
			Requests: llm.RateWindow{Remaining: 0, HasRemaining: true, Reported: true}},
		KeyBudget: llm.KeyBudget{Spend: 3, Currency: "USD", Source: llm.BudgetSourceLiteLLMHeaders, Reported: true},
	})
	m.EndTurn()
	p := spendProto(m.Snapshot(), spendNow)
	if p.Session == nil || *p.Session != 0.5 || p.LastTurn == nil || *p.LastTurn != 0.5 {
		t.Errorf("costs = %+v", p)
	}
	if p.Key == nil || p.Key.Limit != nil || p.Key.Remaining != nil || p.Key.ResetAt != "" {
		t.Errorf("key = %+v", p.Key)
	}
	if len(p.Limits) != 1 || p.Limits[0].Limit != nil || p.Limits[0].Remaining == nil || *p.Limits[0].Remaining != 0 {
		t.Errorf("limits = %+v", p.Limits)
	}
}

// Per-model spend from the meter reaches the wire shape.
func TestSpendProto_PerModel(t *testing.T) {
	m := spendmeter.NewMeter()
	m.SetSession("s")
	m.NoteAs(spendmeter.Source{Provider: "p", Key: "k", Model: "big"})(llm.Usage{
		Cost: llm.Cost{Amount: 0.3, Currency: "USD", Reported: true},
	})
	p := spendProto(m.Snapshot(), spendNow)
	if len(p.ModelSpend) != 1 || p.ModelSpend["big"]["USD"] != 0.3 {
		t.Errorf("ModelSpend = %+v", p.ModelSpend)
	}
}

// Every client the per-model cache builds reports to the meter.
func TestClientCacheWiresOnUsage(t *testing.T) {
	var got int
	var model string
	get := clientCache(dunconfig.DunConfig{}, "http://127.0.0.1:1", "k", nil, func(_, _, m string) func(llm.Usage) { model = m; return func(llm.Usage) { got++ } })
	r, err := get("", "child-model")
	if err != nil {
		t.Fatal(err)
	}
	c, ok := r.Runner.(*llm.Client)
	if !ok || c.OnUsage == nil {
		t.Fatal("cached client has no OnUsage")
	}
	c.OnUsage(llm.Usage{})
	if got != 1 || model != "child-model" {
		t.Errorf("OnUsage is not the meter's (calls %d, model %q)", got, model)
	}
}

// A child on another logged-in provider gets that provider's endpoint and
// key, is billed to them, and shares one client with any other child on the
// same endpoint and model; a provider not logged in is an error naming the
// ones that are.
func TestClientCache_AnotherProvider(t *testing.T) {
	fc := dunconfig.DunConfig{Provider: "claude", Providers: []dunconfig.ProviderConfig{
		{Name: "claude", URL: "https://api.anthropic.com/v1", Key: "ck"},
		{Name: "local", URL: "http://127.0.0.1:2/v1", Key: "lk", Reasoning: llm.DialectLlamaCpp},
	}}
	var billed []string
	var tuned []string
	get := clientCache(fc, "https://api.anthropic.com/v1", "ck",
		func(_ *llm.Client, u string) { tuned = append(tuned, u) },
		func(u, k, m string) func(llm.Usage) {
			billed = append(billed, u+" "+k+" "+m)
			return func(llm.Usage) {}
		})
	cc, err := get("local", "qwen3-8b")
	if err != nil {
		t.Fatal(err)
	}
	want := harness.Endpoint{URL: "http://127.0.0.1:2/v1", Key: "lk", Model: "qwen3-8b"}
	if cc.Endpoint != want {
		t.Errorf("endpoint %+v, want %+v", cc.Endpoint, want)
	}
	if len(billed) != 1 || billed[0] != "http://127.0.0.1:2/v1 lk qwen3-8b" {
		t.Errorf("billed %q", billed)
	}
	if len(tuned) != 1 || tuned[0] != "http://127.0.0.1:2/v1" {
		t.Errorf("tuned %q", tuned)
	}
	again, _ := get("local", "qwen3-8b")
	if again.Runner != cc.Runner {
		t.Error("a second child on the same endpoint and model got its own client")
	}
	own, _ := get("", "qwen3-8b")
	if own.Runner == cc.Runner || own.Endpoint.URL != "https://api.anthropic.com/v1" {
		t.Errorf("the session's provider shares the other's client: %+v", own.Endpoint)
	}
	if _, err := get("openrouter", "x"); err == nil || !strings.Contains(err.Error(), "claude, local") {
		t.Errorf("unknown provider: %v", err)
	}
}

// A provider's "reasoning" reaches a client on its address even when it is
// not the active one: a child there is asked to think in its dialect.
func TestReasoningDialect_SavedProviderAtURL(t *testing.T) {
	t.Setenv("DUN_REASONING", "")
	fc := dunconfig.DunConfig{Provider: "claude", URL: "https://api.anthropic.com/v1", Providers: []dunconfig.ProviderConfig{
		{Name: "claude", URL: "https://api.anthropic.com/v1", Reasoning: llm.DialectAnthropic},
		{Name: "local", URL: "http://127.0.0.1:2/v1", Reasoning: llm.DialectLlamaCpp},
	}}
	for u, want := range map[string]string{
		"https://api.anthropic.com/v1": llm.DialectAnthropic,
		"http://127.0.0.1:2/v1/":       llm.DialectLlamaCpp,
		"http://127.0.0.1:3/v1":        "",
	} {
		if d, err := reasoningDialect(fc, u); err != nil || d != want {
			t.Errorf("%s: %q, %v; want %q", u, d, err, want)
		}
	}
}

// Every client the cache builds carries its data policy, with AccountZDR
// when dun vouches for the provider (local here), and a shared provider's
// calls go on its owner's /p-zdr/ route.
func TestClientCachePolicy(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	fc := dunconfig.DunConfig{Providers: []dunconfig.ProviderConfig{
		{Name: "local", URL: "http://127.0.0.1:2/v1"},
		{Name: "desktop:corrallm", Kind: dunconfig.ProviderPeer, URL: srv.URL + "/p/desktop/corrallm"},
	}}
	get := clientCachePolicy(fc, "http://127.0.0.1:2/v1", "", nil, func(_, _, _ string) func(llm.Usage) { return func(llm.Usage) {} })
	zdr, err := get("local", "m", llm.DataPolicyZDR)
	if err != nil {
		t.Fatal(err)
	}
	c := zdr.Runner.(*llm.Client)
	if c.DataPolicy != llm.DataPolicyZDR || !c.AccountZDR {
		t.Errorf("policy %q, account %v", c.DataPolicy, c.AccountZDR)
	}
	off, _ := get("local", "m", llm.DataPolicyUnset)
	if off.Runner == zdr.Runner {
		t.Error("one client for two policies")
	}
	peer, err := get("desktop:corrallm", "m", llm.DataPolicyZDR)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Runner.(*llm.Client).Chat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil); err != nil {
		t.Fatal(err)
	}
	// Its model list is asked first (the owner's per-model marks); the
	// call itself goes on /p-zdr/.
	var chats []string
	for _, p := range paths {
		if strings.HasSuffix(p, "/chat/completions") {
			chats = append(chats, p)
		}
	}
	if len(chats) != 1 || !strings.HasPrefix(chats[0], "/p-zdr/desktop/corrallm/") {
		t.Errorf("a shared provider's calls went to %v", paths)
	}
	if peer.Endpoint.URL != srv.URL+"/p/desktop/corrallm" {
		t.Errorf("its endpoint is %s", peer.Endpoint.URL)
	}
}

// A blessed model that cannot honour ZDR: the harness's check lets it
// through unasked, and the cache builds its client without the policy (no
// field, no refusal); an unblessed model of the same provider keeps it.
func TestClientCacheBlessed(t *testing.T) {
	fc := dunconfig.DunConfig{Providers: []dunconfig.ProviderConfig{
		{Name: "cloud", URL: "https://api.example.invalid/v1", BlessedModels: []string{"b"}},
	}}
	get := clientCachePolicy(fc, "", "", nil, func(_, _, _ string) func(llm.Usage) { return func(llm.Usage) {} })
	ok := honoursData(fc, dunconfig.ProviderConfig{})
	if !ok("cloud", "b", llm.DataPolicyZDR) || ok("cloud", "u", llm.DataPolicyZDR) {
		t.Fatal("blessed b asked about, or unblessed u let through")
	}
	b, err := get("cloud", "b", llm.DataPolicyZDR)
	if err != nil {
		t.Fatal(err)
	}
	if c := b.Runner.(*llm.Client); c.DataPolicy != llm.DataPolicyUnset {
		t.Errorf("blessed b's client asks %q", c.DataPolicy)
	}
	u, _ := get("cloud", "u", llm.DataPolicyZDR)
	if c := u.Runner.(*llm.Client); c.DataPolicy != llm.DataPolicyZDR {
		t.Errorf("unblessed u's client asks %q", c.DataPolicy)
	}
}
