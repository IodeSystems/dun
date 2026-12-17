package dunconfig

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	c := DunConfig{URL: "http://x:9", Model: "my-model", Key: "sk-abcd1234"}
	if err := SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig(); !reflect.DeepEqual(got, c) {
		t.Fatalf("round-trip mismatch: %+v != %+v", got, c)
	}
	// The key is secret → 0600.
	st, err := os.Stat(ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Errorf("config perms = %v, want 0600", perm)
	}
}

func TestLoadConfig_missingIsZero(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if got := LoadConfig(); !reflect.DeepEqual(got, DunConfig{}) {
		t.Fatalf("missing config should be zero, got %+v", got)
	}
}

func TestFirstNonEmpty(t *testing.T) {
	if got := FirstNonEmpty("", "", "c"); got != "c" {
		t.Fatalf("got %q", got)
	}
	if got := FirstNonEmpty("a", "b"); got != "a" {
		t.Fatalf("got %q", got)
	}
	if got := FirstNonEmpty("", ""); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestMaskKey(t *testing.T) {
	cases := map[string]string{"": "(none)", "abcd": "****", "sk-abcd1234": "****1234"}
	for in, want := range cases {
		if got := MaskKey(in); got != want {
			t.Errorf("maskKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// bless and unbless: the whole provider or one model; a login again keeps
// the blessings; unblessing the provider takes every blessing back.
func TestBlessOp(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if _, err := ApplyProviderOp(ProviderOp{Op: "login", Name: "oa", URL: "https://api.openai.com/v1", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	if msg, err := ApplyProviderOp(ProviderOp{Op: "bless", Name: "oa", Model: "gpt-x"}); err != nil || !strings.Contains(msg, "oa/gpt-x: blessed") {
		t.Fatalf("bless a model: %q %v", msg, err)
	}
	if p, _ := LoadConfig().Named("oa"); p.Blessed || !slices.Equal(p.BlessedModels, []string{"gpt-x"}) || !p.BlessedModel("gpt-x") || p.BlessedModel("gpt-y") {
		t.Fatalf("one model: %+v", p)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "bless", Name: "oa"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "login", Name: "oa", URL: "https://api.openai.com/v1"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadConfig().Named("oa"); !p.Blessed || !p.BlessedModel("gpt-y") || p.Key != "k" || len(p.BlessedModels) != 1 {
		t.Fatalf("whole, after a login again: %+v", p)
	}
	if msg, _ := ApplyProviderOp(ProviderOp{Op: "unbless", Name: "oa", Model: "gpt-x"}); !strings.Contains(msg, "blessed whole") {
		t.Errorf("unbless a model of a blessed provider: %q", msg)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "bless", Name: "oa", Model: "gpt-x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "unbless", Name: "oa"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadConfig().Named("oa"); p.Blessed || len(p.BlessedModels) != 0 || p.BlessedModel("gpt-x") {
		t.Fatalf("unblessed: %+v", p)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "bless", Name: "nope"}); err == nil {
		t.Fatal("a provider not logged in")
	}
}

// An ACP agent other than dun is blessed by its id, as a model is
// (blessed_agents); unbless takes it back.
func TestBlessAgentOp(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if msg, err := ApplyProviderOp(ProviderOp{Op: "bless", Agent: "claude-agent-acp.local-bin"}); err != nil || !strings.Contains(msg, "blessed") {
		t.Fatalf("bless an agent: %q %v", msg, err)
	}
	c := LoadConfig()
	if !c.AgentBlessed("claude-agent-acp.local-bin") || c.AgentBlessed("codex-acp.local-bin") || c.AgentBlessed("") {
		t.Fatalf("blessed agents: %+v", c.BlessedAgents)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "bless", Agent: "claude-agent-acp.local-bin"}); err != nil || len(LoadConfig().BlessedAgents) != 1 {
		t.Fatalf("blessing again keeps one: %v %+v", err, LoadConfig().BlessedAgents)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "unbless", Agent: "claude-agent-acp.local-bin"}); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); c.AgentBlessed("claude-agent-acp.local-bin") || c.BlessedAgents != nil {
		t.Fatalf("unblessed: %+v", c.BlessedAgents)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "bless", Agent: "a b"}); err == nil {
		t.Fatal("an agent id is one word")
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "bless", Name: "oa", Agent: "x"}); err == nil {
		t.Fatal("a provider and an agent at once")
	}
}

// gateway names a provider a gateway that takes the ZDR fields; a login
// again keeps it.
func TestGatewayOp(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	if _, err := ApplyProviderOp(ProviderOp{Op: "login", Name: "gw", URL: "https://gw.example.com/v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "gateway", Name: "gw", Gateway: "provider-fields"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "login", Name: "gw", URL: "https://gw.example.com/v1"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadConfig().Named("gw"); p.Gateway != GatewayProviderFields {
		t.Fatalf("not kept: %+v", p)
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "gateway", Name: "gw", Gateway: "none"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := LoadConfig().Named("gw"); p.Gateway != "" {
		t.Fatal("not turned off")
	}
	if _, err := ApplyProviderOp(ProviderOp{Op: "gateway", Name: "gw", Gateway: "litellm"}); err == nil {
		t.Fatal("a gateway that is none of them was taken")
	}
}

// TestGlobalConfigFallback is the composition test for the no-own-config
// fallback: a global model config set on the host governs a dun whose own
// config names no model; a dun with a model of its own never consults it;
// no global file changes nothing.
func TestGlobalConfigFallback(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())

	g := GlobalModel{URL: "https://gw.example.com/v1", Key: "sk-global", Model: "global-model"}
	if err := SaveGlobalModel(g); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(GlobalPath()); err != nil {
		t.Fatal(err)
	} else if perm := st.Mode().Perm(); perm != 0o600 {
		t.Errorf("global-model perms = %v, want 0600", perm)
	}

	// A dun with no config of its own runs under the global one.
	c := LoadConfig()
	if c.Model != g.Model || c.URL != g.URL || c.Key != g.Key {
		t.Fatalf("no-own-config dun did not adopt the global config: %+v", c)
	}
	if r := c.Resolve(FacetMain, nil, nil); !r.On() || r.Model != g.Model || r.URL != g.URL || r.Key != g.Key {
		t.Fatalf("main role not on the global provider: %+v", r)
	}

	// A dun with a model of its own never consults the global config.
	own := DunConfig{Model: "own-model", URL: "https://own.example.com/v1", Key: "sk-own"}
	if err := SaveConfig(own); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); c.Model != own.Model || c.URL != own.URL || c.Key != own.Key {
		t.Fatalf("own config consulted the global one: %+v", c)
	}

	// No global file changes nothing.
	if err := os.Remove(GlobalPath()); err != nil {
		t.Fatal(err)
	}
	if err := SaveConfig(DunConfig{}); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); !reflect.DeepEqual(c, DunConfig{}) {
		t.Fatalf("no global file changed the config: %+v", c)
	}

	// A corrupt global file is ignored, not fatal.
	if err := os.WriteFile(GlobalPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); !reflect.DeepEqual(c, DunConfig{}) {
		t.Fatalf("corrupt global file changed the config: %+v", c)
	}
}

// A sharing owner's model list carries its answer per model (dun_zdr,
// dun_blessed): kept as the list's facts, as a gateway's zdr is.
func TestOwnersModelListMarks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"data":[{"id":"small","dun_zdr":true},{"id":"big","dun_zdr":false,"dun_blessed":true},{"id":"free","dun_zdr":false}]}`)
	}))
	defer srv.Close()
	t.Cleanup(func() { ForgetFacts(srv.URL) })
	ids, why := ListModels(srv.URL, "")
	if len(ids) != 3 {
		t.Fatalf("%v %s", ids, why)
	}
	if got := NoZDRModels(srv.URL, ids); !slices.Equal(got, []string{"big", "free"}) {
		t.Errorf("no ZDR: %v", got)
	}
	if got := BlessedModels(srv.URL, ids); !slices.Equal(got, []string{"big"}) {
		t.Errorf("blessed: %v", got)
	}
}
