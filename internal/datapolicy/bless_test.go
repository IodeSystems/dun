package datapolicy

import (
	"errors"
	"slices"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// No test reads the person's own peers.json: a test that wants system
// hosts says so (withSystem).
func init() { systemPeers = func() []string { return nil } }

// A blessed provider, or one blessed model, that cannot honour zero
// retention runs without it and without the confirmation (Allowed; Under
// off), still marked; unblessed, the normal rules again.
func TestBlessProviderAndModel(t *testing.T) {
	withResolve(t, nil)
	cloud := dunconfig.ProviderConfig{Name: "cloud", URL: "https://api.example.invalid/v1"}
	if Allowed(cloud, "m", llm.DataPolicyZDR) || Under(cloud, "m", llm.DataPolicyZDR) != llm.DataPolicyZDR {
		t.Fatal("an unblessed cloud model passed, or went without ZDR")
	}
	whole := cloud
	whole.Blessed = true
	if !Allowed(whole, "m", llm.DataPolicyZDR) || Under(whole, "m", llm.DataPolicyZDR) != llm.DataPolicyUnset {
		t.Error("a blessed provider's model is asked about, or keeps the policy")
	}
	if Honours(whole, llm.DataPolicyZDR) || !ModelNoZDR(whole, "m") || Why(whole) != BlessedNote {
		t.Errorf("a blessed provider reads as honouring ZDR: %q", Why(whole))
	}
	one := cloud
	one.BlessedModels = []string{"m"}
	if !Allowed(one, "m", llm.DataPolicyZDR) || Under(one, "m", llm.DataPolicyZDR) != llm.DataPolicyUnset {
		t.Error("the blessed model is asked about")
	}
	if Allowed(one, "other", llm.DataPolicyZDR) || Under(one, "other", llm.DataPolicyZDR) != llm.DataPolicyZDR {
		t.Error("blessing one model blessed another")
	}
	old := cloud
	old.AccountZDR = true // the old account_zdr: blessed
	if !Allowed(old, "m", llm.DataPolicyZDR) {
		t.Error("account_zdr is not a blessing")
	}
	if mk := MarksOf(one, []string{"m", "other"}); !mk.NoZDR || mk.Blessed || !slices.Equal(mk.BlessedIDs, []string{"m"}) {
		t.Errorf("marks: %+v", mk)
	}
	// A blessed model that honours ZDR keeps it: OpenRouter.
	or := dunconfig.ProviderConfig{Name: "or", URL: "https://openrouter.ai/api/v1", Blessed: true}
	if Under(or, "x", llm.DataPolicyZDR) != llm.DataPolicyZDR || ModelNoZDR(or, "x") {
		t.Error("a blessed OpenRouter model went without ZDR")
	}
	// Blessed whole, the client vouches for the account (its non-chat
	// requests go); off, a chat goes with no policy at all.
	c := llm.NewClient(whole.URL, "", "m")
	Client(c, whole, Under(whole, "m", llm.DataPolicyZDR))
	if c.DataPolicy != llm.DataPolicyUnset || !c.AccountZDR {
		t.Errorf("blessed client: policy %q, account %v", c.DataPolicy, c.AccountZDR)
	}
	cc := llm.NewClient(cloud.URL, "", "m")
	Client(cc, cloud, Under(cloud, "m", llm.DataPolicyZDR))
	if err := chat(cc); !errors.Is(err, llm.ErrDataPolicyUnsupported) {
		t.Errorf("unblessed cloud: %v", err)
	}
}

// A gateway that reports per-model zdr: its model without ZDR is marked
// and asked about; blessed, it goes without the field (the gateway serves
// it), and its model with ZDR keeps the field even on a blessed provider.
func TestGatewayPerModelAndBlessing(t *testing.T) {
	gw := newFakeCorrallm(t, true)
	p := dunconfig.ProviderConfig{Name: "corrallm", URL: gw.URL}
	if !Gateway(p) || HowOf(p) != HowGateway {
		t.Fatal("not a gateway")
	}
	if !ModelNoZDR(p, "remote-x") || ModelNoZDR(p, "local-q") {
		t.Fatal("per-model marks not read")
	}
	if Allowed(p, "remote-x", llm.DataPolicyZDR) || !Allowed(p, "local-q", llm.DataPolicyZDR) {
		t.Error("unblessed: remote-x passed, or local-q did not")
	}
	if mk := MarksOf(p, []string{"local-q", "remote-x"}); mk.NoZDR || !slices.Equal(mk.NoZDRIDs, []string{"remote-x"}) {
		t.Errorf("marks: %+v", mk)
	}
	b := p
	b.Blessed = true
	if !Allowed(b, "remote-x", llm.DataPolicyZDR) {
		t.Fatal("blessed remote-x is asked about")
	}
	for _, model := range []string{"remote-x", "local-q"} {
		c := llm.NewClient(gw.URL, "", model)
		Client(c, b, Under(b, model, llm.DataPolicyZDR))
		if err := chat(c); err != nil {
			t.Fatalf("%s on the blessed gateway: %v", model, err)
		}
	}
	got := gw.sent()
	if len(got) != 2 || got[0] != nil {
		t.Fatalf("blessed remote-x carried a field: %v", got)
	}
	if got[1]["zdr"] != true {
		t.Errorf("local-q on a blessed gateway lost its field: %v", got[1])
	}
}

// A shared provider: its owner's list marks its models (dun_zdr) and its
// person's blessings (dun_blessed); a blessed one runs here unasked too.
func TestSharedProviderOwnersMarks(t *testing.T) {
	u := "http://127.0.0.1:9/p/desktop/corrallm"
	peer := dunconfig.ProviderConfig{Name: "desktop:corrallm", Kind: dunconfig.ProviderPeer, URL: u}
	dunconfig.RecordFacts(u, dunconfig.ModelFacts{Shared: true, NoZDR: map[string]bool{"big": true, "free": true}, Blessed: map[string]bool{"big": true}})
	t.Cleanup(func() { dunconfig.ForgetFacts(u) })
	if !ModelNoZDR(peer, "big") || ModelNoZDR(peer, "small") {
		t.Error("the owner's marks not read")
	}
	if !Allowed(peer, "big", llm.DataPolicyZDR) || Allowed(peer, "free", llm.DataPolicyZDR) || !Allowed(peer, "small", llm.DataPolicyZDR) {
		t.Error("allowed: big (blessed there), small (ZDR); not free")
	}
	if Under(peer, "big", llm.DataPolicyZDR) != llm.DataPolicyUnset || RouteURL(peer, u, Under(peer, "big", llm.DataPolicyZDR)) != u {
		t.Error("the owner's blessed model asks for ZDR")
	}
	if mk := MarksOf(peer, []string{"small", "big", "free"}); !slices.Equal(mk.NoZDRIDs, []string{"big", "free"}) || !slices.Equal(mk.BlessedIDs, []string{"big"}) {
		t.Errorf("marks: %+v", mk)
	}
	// Another endpoint's list may not bless: only an owner's word counts.
	other := dunconfig.ProviderConfig{Name: "x", URL: "https://api.example.invalid/v1"}
	dunconfig.RecordFacts(other.URL, dunconfig.ModelFacts{Shared: true, Blessed: map[string]bool{"m": true}})
	t.Cleanup(func() { dunconfig.ForgetFacts(other.URL) })
	if Blessed(other, "m") {
		t.Error("a list that is no owner's blessed a model")
	}
}

// LocalNoRetention never counts the share listener (a peer provider is
// on loopback, but its owner decides).
func TestPeerIsNotLocal(t *testing.T) {
	peer := dunconfig.ProviderConfig{Name: "desktop:corrallm", Kind: dunconfig.ProviderPeer, URL: "http://127.0.0.1:9/p/desktop/corrallm"}
	if LocalNoRetention(peer) || HowOf(peer) != HowShared {
		t.Errorf("peer: local %v, how %q", LocalNoRetention(peer), HowOf(peer))
	}
}
