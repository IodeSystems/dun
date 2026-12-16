package datapolicy

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/dunconfig"
)

func TestResolve_ZDRUnlessConfirmed(t *testing.T) {
	for flag, want := range map[string]llm.DataPolicy{"": llm.DataPolicyZDR, "zdr": llm.DataPolicyZDR, "off": llm.DataPolicyUnset, "no_train": llm.DataPolicyNoTrain} {
		if got, err := Resolve(flag); err != nil || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", flag, got, err, want)
		}
	}
	if _, err := Resolve("maybe"); err == nil {
		t.Error("a value that is no policy was taken")
	}
}

func withResolve(t *testing.T, m map[string][]string) {
	old := resolve
	resolve = func(_ context.Context, host string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, s := range m[host] {
			out = append(out, netip.MustParseAddr(s))
		}
		if len(out) == 0 {
			return nil, errors.New("no such host")
		}
		return out, nil
	}
	localMu.Lock()
	localCache = map[string]localAnswer{}
	localMu.Unlock()
	t.Cleanup(func() { resolve = old })
}

// withGateways answers gatewayAt from m (an address not in it is no
// gateway), with nothing kept from an earlier list.
// withSystem makes addrs the person's system's hosts (paired dunds'
// addresses), and nothing else.
func withSystem(t *testing.T, addrs ...string) {
	old := systemPeers
	systemPeers = func() []string { return addrs }
	forgetSystemHosts()
	t.Cleanup(func() { systemPeers = old; forgetSystemHosts() })
}

func withGateways(t *testing.T, m map[string]bool) {
	old, oldA := gatewayAt, gatewayAnswered
	gatewayAt = func(base, _ string) bool { return m[base] }
	gatewayAnswered = gatewayAt
	for u := range m {
		dunconfig.ForgetFacts(u)
	}
	t.Cleanup(func() { gatewayAt, gatewayAnswered = old, oldA })
}

// Honours: a plain model server on the person's own machines counts
// (loopback, the LAN, an overlay, a name resolving only there, a host of
// their system: LocalCounts, again), a ZDR gateway counts wherever it is,
// and a blessing is not honouring (Allowed is).
func TestHonours(t *testing.T) {
	withSystem(t, "hz.example.net:7600")
	withResolve(t, map[string][]string{"llm.home.example": {"192.168.1.160"}, "api.example.com": {"203.0.113.7"}, "mixed.example": {"10.0.0.2", "203.0.113.8"}})
	withGateways(t, map[string]bool{"http://192.168.1.161:8111/v1": true, "http://127.0.0.1:8112/v1": true})
	p := func(url string) dunconfig.ProviderConfig { return dunconfig.ProviderConfig{Name: "p", URL: url} }
	for _, c := range []struct {
		p    dunconfig.ProviderConfig
		want bool
	}{
		{p("https://openrouter.ai/api/v1"), true},
		{p("https://openrouter.ai.evil.example/v1"), false},
		{dunconfig.ProviderConfig{URL: "http://proxy:4000/v1", Reasoning: "openrouter"}, true},
		{p("https://api.anthropic.com/v1"), false},
		{dunconfig.ProviderConfig{URL: "https://api.anthropic.com/v1", AccountZDR: true}, false}, // blessed, not honouring
		{p("https://api.openai.com/v1"), false},
		{dunconfig.ProviderConfig{URL: "https://api.openai.com/v1", Blessed: true}, false},
		{dunconfig.ProviderConfig{Name: "desktop:corrallm", Kind: dunconfig.ProviderPeer, URL: "http://127.0.0.1:9/p/desktop/corrallm"}, true},
		{p("http://127.0.0.1:8111/v1"), true},
		{p("http://localhost:8111/v1"), true},
		{p("http://[::1]:8111/v1"), true},
		{p("http://127.0.0.1:8112/v1"), true},      // corrallm on loopback: a gateway
		{p("http://192.168.1.160:8111/v1"), true}, // a plain server on the LAN: local again
		{p("http://192.168.1.161:8111/v1"), true},  // corrallm on the LAN
		{p("http://100.101.1.2/v1"), true},         // an overlay's address
		{p("https://llm.home.example/v1"), true},   // a name resolving only to the LAN
		{p("https://hz.example.net/v1"), true},     // a host of the person's system
		{dunconfig.ProviderConfig{URL: "https://gw.example.com/v1", Gateway: "provider-fields"}, true},
		{dunconfig.ProviderConfig{URL: "http://203.0.113.9:8111/v1", AccountZDR: true}, false},
		{p("https://api.example.com/v1"), false},
		{p("https://mixed.example/v1"), false},
		{p("https://unknown.example/v1"), false},
	} {
		if got := Honours(c.p, llm.DataPolicyZDR); got != c.want {
			t.Errorf("Honours(%+v) = %v", c.p, got)
		}
		if !Honours(c.p, llm.DataPolicyUnset) {
			t.Errorf("%+v refused with no policy", c.p)
		}
	}
	if LocalNoRetention(p("http://127.0.0.1:8112/v1")) {
		t.Error("a gateway on loopback counted as a plain local server")
	}
	if got := Why(p("http://127.0.0.1:8112/v1")); got != GatewayNote {
		t.Errorf("a gateway says %q", got)
	}
	if !OwnHosts("http://192.168.1.160:8111/v1") || !OwnHosts("https://llm.home.example/v1") || OwnHosts("https://mixed.example/v1") {
		t.Error("OwnHosts (the price check's) changed")
	}
	if got := Why(p("http://127.0.0.1:8111/v1")); got != LocalNote {
		t.Errorf("a local provider says %q", got)
	}
	if got := Can(p("https://api.openai.com/v1")); got != nil {
		t.Errorf("openai can %v", got)
	}
	if got := Why(p("http://192.168.1.160:8111/v1")); got != LocalNote {
		t.Errorf("a plain server on the LAN says %q", got)
	}
	if got := Can(p("https://openrouter.ai/api/v1")); len(got) != 2 {
		t.Errorf("openrouter can %v", got)
	}
}

func TestRouteURL_SharedProviderAsksTheOwner(t *testing.T) {
	peer := dunconfig.ProviderConfig{Name: "desktop:corrallm", Kind: dunconfig.ProviderPeer}
	u := "http://127.0.0.1:7600/p/desktop/corrallm"
	if got := RouteURL(peer, u, llm.DataPolicyZDR); got != "http://127.0.0.1:7600/p-zdr/desktop/corrallm" {
		t.Errorf("zdr: %s", got)
	}
	if got := RouteURL(peer, u, llm.DataPolicyUnset); got != u {
		t.Errorf("off: %s", got)
	}
	if got := RouteURL(dunconfig.ProviderConfig{}, "https://openrouter.ai/p/x", llm.DataPolicyZDR); got != "https://openrouter.ai/p/x" {
		t.Errorf("not shared: %s", got)
	}
}

func TestRefusal(t *testing.T) {
	if got := Refusal(llm.DataPolicyZDR, "gpt-x"); got != "no ZDR route for gpt-x" {
		t.Errorf("%q", got)
	}
	e := &Error{Policy: llm.DataPolicyZDR, Model: "m", Err: llm.ErrDataPolicyUnsupported}
	if e.Error() != "no ZDR route for m" || !errors.Is(e, llm.ErrDataPolicyUnsupported) || !IsRefusal(e) {
		t.Errorf("%v", e)
	}
	if IsRefusal(errors.New("llm: status 500")) || IsRefusal(nil) {
		t.Error("not a refusal")
	}
}

// Client: a request under zero retention goes to a local endpoint (dun
// vouches for it) with store:false, and is refused before a byte is sent
// to a cloud endpoint whose account has no ZDR.
func TestClient_PolicyOnTheRequest(t *testing.T) {
	var bodies int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodies++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	local := dunconfig.ProviderConfig{Name: "local", URL: srv.URL}
	withGateways(t, map[string]bool{srv.URL: false})
	c := llm.NewClient(srv.URL, "", "m")
	Client(c, local, llm.DataPolicyZDR)
	if c.DataPolicy != llm.DataPolicyZDR || !c.AccountZDR {
		t.Fatalf("policy %q, account %v", c.DataPolicy, c.AccountZDR)
	}
	if _, err := c.Chat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil); err != nil {
		t.Fatalf("local: %v", err)
	}
	cloud := dunconfig.ProviderConfig{Name: "cloud", URL: "https://api.example.invalid/v1"}
	withResolve(t, nil)
	cc := llm.NewClient(cloud.URL, "", "m")
	Client(cc, cloud, llm.DataPolicyZDR)
	_, err := cc.Chat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil)
	if !errors.Is(err, llm.ErrDataPolicyUnsupported) {
		t.Errorf("cloud without ZDR: %v", err)
	}
	if bodies != 1 {
		t.Errorf("%d requests reached a server", bodies)
	}
}
