package harness

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// Zero data retention (datapolicy.go): every client the harness builds is
// built under it; a sub-agent or a tier on a provider that cannot honour
// it is refused, never moved to a looser client.

type askedUnder struct {
	provider, model string
	policy          llm.DataPolicy
}

// startZDRParent is a root under zero retention whose providers "local"
// and the session's own ("") honour it and "free" does not (honoursOwn
// false: the session's own provider does not either).
func startZDRParent(t *testing.T, kid *scriptRunner, asked *[]askedUnder, honoursOwn bool) *Harness {
	t.Helper()
	testHome(t)
	dir := t.TempDir()
	h, err := Start(context.Background(), Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: &scriptRunner{},
		Endpoint:   Endpoint{URL: "http://own.test/v1", Model: "picked"},
		DataPolicy: llm.DataPolicyZDR,
		ClientFor: func(provider, model string) (ChildClient, error) {
			t.Errorf("ClientFor(%q, %q): every client is built under the policy", provider, model)
			return ChildClient{}, errors.New("not this one")
		},
		ClientForPolicy: func(provider, model string, p llm.DataPolicy) (ChildClient, error) {
			*asked = append(*asked, askedUnder{provider, model, p})
			return ChildClient{Runner: kid, Endpoint: Endpoint{URL: "http://" + provider + ".test/v1", Model: model}}, nil
		},
		HonoursData: func(provider, _ string, p llm.DataPolicy) bool {
			if provider == "" {
				return honoursOwn
			}
			return provider != "free"
		},
		Providers:   []string{"local", "free"},
		SessionFile: testSessionFile(t, dir),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func TestZDR_SubAgentBuiltUnderThePolicy(t *testing.T) {
	parallel(t)
	var asked []askedUnder
	h := startZDRParent(t, &scriptRunner{rounds: []roundFn{textRound("done")}}, &asked, true)
	sa, err := h.spawnAgent(context.Background(), "say done", "local", "m", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	if len(asked) != 1 || asked[0] != (askedUnder{"local", "m", llm.DataPolicyZDR}) {
		t.Errorf("clients built: %v", asked)
	}
	if got := sa.h.DataPolicy(); got != llm.DataPolicyZDR {
		t.Errorf("the child's policy is %q", got)
	}
	if rec := loadAgentState(sa.h.cfg.SessionFile); rec.Data != "zdr" {
		t.Errorf("record keeps data %q", rec.Data)
	}
}

func TestZDR_SubAgentOnNoZDRProviderRefused(t *testing.T) {
	parallel(t)
	var asked []askedUnder
	h := startZDRParent(t, &scriptRunner{}, &asked, true)
	_, err := h.spawnAgent(context.Background(), "x", "free", "f", "", "")
	if err == nil || err.Error() != "no ZDR route for f" {
		t.Fatalf("spawn on free: %v", err)
	}
	if len(asked) != 0 {
		t.Errorf("a client was built: %v", asked)
	}
}

// A tier that cannot honour the policy falls to the child default under
// the same policy, refused in turn when it cannot either: never the
// looser client.
func TestZDR_TierFallbackNeverLoosens(t *testing.T) {
	parallel(t)
	var asked []askedUnder
	h := startZDRParent(t, &scriptRunner{}, &asked, false)
	h.cfg.Tiers = []Tier{{Name: TierLow, Provider: "free", Model: "f"}}
	h.cfg.ChildModel = "other"
	_, err := h.spawnAgentFor(context.Background(), "x", TierLow, "", "", "", "", "")
	if err == nil {
		t.Fatal("spawned on a model that cannot honour ZDR")
	}
	for _, want := range []string{"tier low unavailable: no ZDR route for f", "the child default: no ZDR route for other"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q does not say %q", err, want)
		}
	}
	if len(asked) != 0 {
		t.Errorf("a client was built: %v", asked)
	}
}

// A child on the session's own model shares its client: the person's
// pick, whatever they confirmed it under.
func TestZDR_ChildOnTheSessionsModelSharesItsClient(t *testing.T) {
	parallel(t)
	var asked []askedUnder
	h := startZDRParent(t, &scriptRunner{}, &asked, false)
	run, err := h.clientFor("", "")
	if err != nil {
		t.Fatal(err)
	}
	if run.client != h.cfg.Client || len(asked) != 0 {
		t.Errorf("not the session's client: %+v, built %v", run, asked)
	}
}

// A side call's tier that cannot honour the policy is the session's model:
// the client is not built.
func TestZDR_SideCallTierRefusedIsTheSession(t *testing.T) {
	parallel(t)
	var asked []askedUnder
	fallback := &namedRunner{name: "session"}
	h := &Harness{cfg: Config{
		DataPolicy:    llm.DataPolicyZDR,
		Tiers:         []Tier{{Name: TierLow, Provider: "free", Model: "f"}, {Name: TierHigh, Provider: "local", Model: "l"}},
		SideCallTiers: map[string]string{"journal": TierLow, "rules": TierHigh},
		ClientForPolicy: func(provider, model string, p llm.DataPolicy) (ChildClient, error) {
			asked = append(asked, askedUnder{provider, model, p})
			return ChildClient{Runner: &namedRunner{name: provider + "/" + model}}, nil
		},
		HonoursData: func(provider, _ string, p llm.DataPolicy) bool { return provider != "free" },
	}}
	if got := h.sideRunnerRaw("journal", fallback); got != agent.LLMRunner(fallback) {
		t.Errorf("journal on %v, want the session's", got)
	}
	if tr, ok := h.sideRunnerRaw("rules", fallback).(tierRetry); !ok || tr.tier.(*namedRunner).name != "local/l" {
		t.Errorf("rules not on its tier")
	}
	if len(asked) != 1 || asked[0] != (askedUnder{"local", "l", llm.DataPolicyZDR}) {
		t.Errorf("clients built: %v", asked)
	}
}

// A refusal reads "no ZDR route for <model>", agentkit's or a provider's.
func TestZDR_RefusalText(t *testing.T) {
	parallel(t)
	h := &Harness{cfg: Config{DataPolicy: llm.DataPolicyZDR, Endpoint: Endpoint{Model: "gpt-x"}}}
	for _, err := range []error{
		fmt.Errorf("agent: chat: %w: dialect openai has no per-request data policy", llm.ErrDataPolicyUnsupported),
		&llm.DataPolicyError{Status: 404, Body: "No endpoints found matching your data policy", Asked: llm.DataPolicyZDR},
		errors.New(`llm: status 403: {"error":{"message":"this session asks for zero data retention","type":"zdr_not_honoured"}}`),
	} {
		got := h.describeTurnError(err)
		if got.Error() != "no ZDR route for gpt-x" {
			t.Errorf("%v reads %q", err, got)
		}
		if !errors.Is(got, err) && !datapolicy.IsRefusal(got) {
			t.Errorf("%v: the cause is lost", err)
		}
	}
	if got := h.describeTurnError(errors.New("llm: status 500")); got.Error() != "llm: status 500" {
		t.Errorf("another error reads %q", got)
	}
}
