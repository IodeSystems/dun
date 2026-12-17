package acpgw

// TestModelSearchDuringSetup is the proof sp_1m9yy2pce76v3wrqgenk5x is
// judged by (DMC "Model search during desk setup"): a desk-driven model
// setup where the provider info is in, the search lists that provider's
// models matching the query, and one of them completes the setup — all
// over HTTP, no terminal on the host.
//
//   - the search: matching the query (case-insensitively), every model
//     with no query, an empty answer for a query nothing matches, and a
//     named why for a provider that does not answer (the absence case:
//     a build that swallowed the failure would answer empty with no why).
//   - the refusals: no url, no token, a non-POST method.
//   - the pick completes the setup: POST /setup-model with a searched
//     model configures the dun, and /agents then says configured with
//     that model and no setup flag.
//   - the key never appears in a gateway log line or the answer.
//   - after the setup, a search by provider name (the desk's model-config
//     edit, which has no key) runs with the saved URL and key; a provider
//     with a url, or one dun has not, is refused.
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
)

func TestModelSearchDuringSetup(t *testing.T) {
	const searchKey = "sk-search-secret-77-do-not-log"

	// A provider that lists four models, OpenAI-shaped.
	var authMu sync.Mutex
	var lastAuth string
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authMu.Lock()
		lastAuth = r.Header.Get("Authorization")
		authMu.Unlock()
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"id":"gpt-4o"},{"id":"gpt-4o-mini"},{"id":"claude-sonnet-4"},{"id":"text-embedding-3"}]}`)
	}))
	defer prov.Close()

	// A port nothing listens on: the provider that does not answer.
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	// dun's own config lives under DUN_HOME; the gateway lives elsewhere.
	dunHome := t.TempDir()
	t.Setenv("DUN_HOME", dunHome)
	gwHome := t.TempDir()

	acpDir := t.TempDir()
	agentsPath := filepath.Join(acpDir, "agents.json")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	agentsJSON := fmt.Sprintf(`{"agent_servers":{"fake":{"command":%q,"env":{%q:"1"}},"dun":{"command":"dun","args":["acp"]}}}`, exe, fakeAgentEnv)
	if err := os.WriteFile(agentsPath, []byte(agentsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var logLines []string
	logf := func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		logLines = append(logLines, fmt.Sprintf(f, a...))
	}
	cfg, err := LoadConfig(agentsPath)
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(cfg, "tok", logf)
	s.Home = gwHome
	hs := httptest.NewServer(s)
	defer func() { hs.Close(); s.Close() }()

	post := func(path, tok string, body any) (int, string) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, hs.URL+path, strings.NewReader(string(b)))
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}
	answer := func(code int, body string) modelSearchAnswer {
		t.Helper()
		if code != http.StatusOK {
			t.Fatalf("search: want 200, got %d (%s)", code, body)
		}
		var a modelSearchAnswer
		if err := json.Unmarshal([]byte(body), &a); err != nil {
			t.Fatalf("search answer: %v (%s)", err, body)
		}
		return a
	}

	// 1. The search matches the query, case-insensitively.
	code, body := post("/models", "tok", map[string]string{"url": prov.URL, "key": searchKey, "query": "gpt"})
	a := answer(code, body)
	if !a.OK || strings.Join(a.Models, ",") != "gpt-4o,gpt-4o-mini" {
		t.Fatalf("query gpt: want gpt-4o,gpt-4o-mini, got %+v", a)
	}
	code, body = post("/models", "tok", map[string]string{"url": prov.URL, "query": "GPT"})
	a = answer(code, body)
	if strings.Join(a.Models, ",") != "gpt-4o,gpt-4o-mini" {
		t.Fatalf("query GPT: want the same two, got %+v", a)
	}
	// No query: every model the provider lists.
	code, body = post("/models", "tok", map[string]string{"url": prov.URL})
	a = answer(code, body)
	if len(a.Models) != 4 || a.Models[0] != "gpt-4o" {
		t.Fatalf("no query: want all four, got %+v", a)
	}
	// A query nothing matches: empty, and no failure why.
	code, body = post("/models", "tok", map[string]string{"url": prov.URL, "query": "nomatch"})
	a = answer(code, body)
	if len(a.Models) != 0 || a.Why != "" {
		t.Fatalf("query nomatch: want empty with no why, got %+v", a)
	}
	// The absence case: a provider that does not answer says why.
	code, body = post("/models", "tok", map[string]string{"url": deadURL, "key": searchKey})
	a = answer(code, body)
	if len(a.Models) != 0 || a.Why == "" {
		t.Fatalf("dead provider: want empty with a why, got %+v", a)
	}
	// The answer and the log never carry the key.
	if strings.Contains(body, searchKey) {
		t.Fatal("the search answer echoed the key")
	}
	mu.Lock()
	joined := strings.Join(logLines, "\n")
	mu.Unlock()
	if strings.Contains(joined, searchKey) {
		t.Fatalf("gateway logged the key:\n%s", joined)
	}

	// 2. The refusals.
	code, _ = post("/models", "tok", map[string]string{"query": "gpt"})
	if code != http.StatusBadRequest {
		t.Fatalf("search with no url: want 400, got %d", code)
	}
	code, _ = post("/models", "", map[string]string{"url": prov.URL})
	if code != http.StatusUnauthorized {
		t.Fatalf("search with no token: want 401, got %d", code)
	}
	req, _ := http.NewRequest(http.MethodGet, hs.URL+"/models", nil)
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /models: want 405, got %d", resp.StatusCode)
	}

	// 3. The pick completes the setup: no terminal on the host.
	code, body = post("/setup-model", "tok", map[string]string{
		"url": prov.URL, "key": searchKey, "model": "gpt-4o-mini",
	})
	if code != http.StatusOK {
		t.Fatalf("setup with a searched model: want 200, got %d (%s)", code, body)
	}
	var set setupModelAnswer
	if err := json.Unmarshal([]byte(body), &set); err != nil || set.Provider == "" {
		t.Fatalf("setup answer: %v (%s)", err, body)
	}

	// 4. A search by the saved provider's name uses its saved URL and key.
	code, body = post("/models", "tok", map[string]string{"provider": set.Provider, "query": "mini"})
	a = answer(code, body)
	if strings.Join(a.Models, ",") != "gpt-4o-mini" {
		t.Fatalf("search by provider: want gpt-4o-mini, got %+v", a)
	}
	authMu.Lock()
	got := lastAuth
	authMu.Unlock()
	if got != "Bearer "+searchKey {
		t.Fatalf("search by provider: the provider got Authorization %q, want the saved key", got)
	}
	if strings.Contains(body, searchKey) {
		t.Fatal("the search-by-provider answer echoed the key")
	}
	code, _ = post("/models", "tok", map[string]string{"provider": set.Provider, "url": deadURL})
	if code != http.StatusBadRequest {
		t.Fatalf("search by provider with a url: want 400, got %d", code)
	}
	code, _ = post("/models", "tok", map[string]string{"provider": "nobody"})
	if code != http.StatusNotFound {
		t.Fatalf("search by an unknown provider: want 404, got %d", code)
	}
	req, _ = http.NewRequest(http.MethodGet, hs.URL+"/agents", nil)
	req.Header.Set("Authorization", "Bearer tok")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out agentsAnswer
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	for _, ag := range out.Agents {
		if ag.Name == "dun" {
			if ag.Dun == nil || !ag.Dun.Configured || ag.Dun.Model != "gpt-4o-mini" || ag.Dun.Setup {
				t.Fatalf("after the pick: want configured with gpt-4o-mini and no setup, got %+v", ag.Dun)
			}
			return
		}
	}
	t.Fatal("no dun agent in /agents")
}
