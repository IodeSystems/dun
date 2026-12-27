package harness

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/spendmeter"
)

// A gateway with no /props states the window in its model list: OpenRouter
// (context_length), vLLM (max_model_len), LiteLLM (/model/info
// max_input_tokens). USER 2026-10-26, critical: dun did not learn it.
func TestListedWindow(t *testing.T) {
	parallel(t)
	for name, tc := range map[string]struct {
		path, body string
		want       int
	}{
		"openrouter": {"/v1/models", `{"data":[{"id":"other","context_length":1},{"id":"deepseek/x","context_length":163840}]}`, 163840},
		"top":        {"/v1/models", `{"data":[{"id":"deepseek/x","top_provider":{"context_length":65536}}]}`, 65536},
		"vllm":       {"/v1/models", `{"data":[{"id":"deepseek/x","max_model_len":32768}]}`, 32768},
		"anthropic":  {"/v1/models", `{"data":[{"id":"deepseek/x","max_input_tokens":1000000,"max_tokens":128000}]}`, 1000000},
		"litellm":    {"/model/info", `{"data":[{"model_name":"deepseek/x","model_info":{"max_input_tokens":128000,"max_tokens":8192}}]}`, 128000},
		"none":       {"/v1/models", `{"data":[{"id":"deepseek/x"}]}`, 0},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != tc.path || r.Header.Get("Authorization") != "Bearer k" {
				http.NotFound(w, r)
				return
			}
			w.Write([]byte(tc.body))
		}))
		got := listedWindow(context.Background(), Endpoint{URL: srv.URL + "/v1", Key: "k", Model: "deepseek/x"})
		srv.Close()
		if got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}

// A URL with no /v1 is the host (agentkit's chatURL adds it for chat): the
// list is at /v1/models, and /models may be a web page that answers 200.
// corrallm at https://llm.iodesystems.com did exactly that (2026-11-07).
func TestListedWindow_HostOnlyURL(t *testing.T) {
	parallel(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Write([]byte(`{"data":[{"id":"glm","context_length":1048576,"thinking_default":"on"}]}`))
		case "/models":
			w.Write([]byte("<!doctype html><html><title>corrallm</title></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	e := Endpoint{URL: srv.URL, Model: "glm"}
	if got := listedWindow(context.Background(), e); got != 1048576 {
		t.Errorf("window %d, want 1048576 from /v1/models", got)
	}
	if th, ok := listedThinking(context.Background(), e); !ok || th.Default != "on" {
		t.Errorf("thinking %+v %v, want the /v1/models entry", th, ok)
	}
}

// A window set for a model wins over the server and is kept for the next
// session of that model only; auto forgets it.
func TestSetWindow(t *testing.T) {
	testHome(t)
	t.Setenv("DUN_CONTEXT_TOKENS", "")
	e := Endpoint{URL: "https://litellm.corp/v1", Model: "deepseek-1017"}
	h := &Harness{cfg: Config{Endpoint: e, Client: nil}}
	msg, err := h.SetWindow(context.Background(), 131072)
	if err != nil || h.windowTokens() != 131072 || !strings.Contains(msg, "131,072") {
		t.Fatalf("set: %q %v %d", msg, err, h.windowTokens())
	}
	h2 := &Harness{cfg: Config{Endpoint: e}}
	if n, src := h2.askWindow(context.Background(), windowSayer{220160}); n != 131072 || !strings.Contains(src, "set for deepseek-1017") {
		t.Errorf("the next session: %d from %q", n, src)
	}
	other := &Harness{cfg: Config{Endpoint: Endpoint{URL: e.URL, Model: "other"}}}
	if n, _ := other.askWindow(context.Background(), windowSayer{220160}); n != 220160 {
		t.Errorf("another model took it: %d", n)
	}
	if _, err := h.SetWindow(context.Background(), 0); err != nil || savedWindow(e) != 0 {
		t.Errorf("auto: %v, saved %d", err, savedWindow(e))
	}
	for s, want := range map[string]int{"131072": 131072, "128k": 128000, "1m": 1000000, "200,000": 200000} {
		if n, err := ParseTokens(s); err != nil || n != want {
			t.Errorf("%s: %d %v", s, n, err)
		}
	}
	if _, err := ParseTokens("lots"); err == nil {
		t.Error("lots parsed")
	}
}

// --budget sets the model's spend budget, shown in the status, saved for
// the model, and put on the spend meter as the session budget's cost
// (sessionbudget.go: folded in 2026-12-17), whose reached state gates the
// run. It is in USD, so it is on the meter before any cost is reported.
func TestContextBudget_PerModelSpendBudget(t *testing.T) {
	// Serial: it sets ctxOverride, the process-wide context config.
	e := Endpoint{URL: "https://litellm.corp/v1", Model: "budget-model"}
	h := NewTestHarness(e)
	testHome(t)
	t.Cleanup(func() { applyContextConfig(ContextConfig{}) })

	m := spendmeter.NewMeter()
	h.cfg.Spend = m

	if _, err := h.ConfigureContext(context.Background(), map[string]float64{"budget": 20}); err != nil {
		t.Fatal(err)
	}
	if h.ModelBudget() != 20 {
		t.Errorf("ModelBudget = %v, want 20", h.ModelBudget())
	}
	if !strings.Contains(h.ContextStatus(), "budget 20") {
		t.Errorf("status = %q", h.ContextStatus())
	}
	if c := savedContext(e); c.Budget != 20 {
		t.Errorf("saved budget = %v", c.Budget)
	}
	if st, ok := m.SessionBudget(); !ok || st.Limit != 20 || st.Reached {
		t.Errorf("the session budget's cost: %+v %v", st, ok)
	}
	// The settings a client reads carry it too, and /budget names it.
	if _, _, _, _, _, _, _, budget := h.ContextSettings(); budget != 20 {
		t.Errorf("ContextSettings budget = %v", budget)
	}
	if h.Budget().Cost != 20 || !strings.Contains(h.budgetStatus(), "the model's") {
		t.Errorf("budget %+v: %q", h.Budget(), h.budgetStatus())
	}

	// Setting 0 clears it, everywhere.
	if _, err := h.ConfigureContext(context.Background(), map[string]float64{"budget": 0}); err != nil {
		t.Fatal(err)
	}
	if h.ModelBudget() != 0 {
		t.Errorf("ModelBudget after clear = %v", h.ModelBudget())
	}
	if !strings.Contains(h.ContextStatus(), "budget unset") {
		t.Errorf("status after clear = %q", h.ContextStatus())
	}
	if st, ok := m.SessionBudget(); ok {
		t.Errorf("cleared budget still gates: %+v", st)
	}

	// A negative budget is refused, and so is an unknown key.
	if _, err := h.ConfigureContext(context.Background(), map[string]float64{"budget": -1}); err == nil {
		t.Error("negative budget accepted")
	}
	if _, err := h.ConfigureContext(context.Background(), map[string]float64{"budgets": 1}); err == nil {
		t.Error("unknown key accepted")
	}
}

// The model's budget counts the session's spend, every model's: a cost
// past it reads reached at once (ApplyPendingModelBudget is a no-op then).
func TestContextBudget_PendingBudgetAppliesAtFirstCost(t *testing.T) {
	// Serial: it sets ctxOverride, the process-wide context config.
	e := Endpoint{URL: "https://litellm.corp/v1", Model: "pending-model"}
	h := NewTestHarness(e)
	testHome(t)
	t.Cleanup(func() { applyContextConfig(ContextConfig{}) })
	m := spendmeter.NewMeter()
	h.cfg.Spend = m
	if _, err := h.ConfigureContext(context.Background(), map[string]float64{"budget": 1}); err != nil {
		t.Fatal(err)
	}
	m.NoteAs(spendmeter.Source{Provider: "p", Key: "fp", Model: "another"})(llm.Usage{Cost: llm.Cost{Amount: 1.5, Currency: "USD", Reported: true}})
	h.ApplyPendingModelBudget()
	if st, ok := m.SessionBudget(); !ok || st.Limit != 1 || !st.Reached {
		t.Fatalf("the session budget after the first cost = %+v, want reached", st)
	}
}
