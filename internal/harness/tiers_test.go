package harness

import (
	"context"
	"errors"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// Model tiers (USER 2026-11-18): a spawn names the kind of work, the tier
// names the model.

func tierSet() []Tier {
	return []Tier{
		{Name: TierLow, Provider: "local", Model: "small", Effort: EffortLow, Use: "mechanical work"},
		{Name: TierMedium, Use: "scoped research"}, // no model: the child default
		{Name: TierHigh, Model: "big-think", Effort: EffortHigh, Use: "planning"},
	}
}

// A spawn on a tier runs on its model and is shown with it: the report, the
// agents pane and the record a resume reads.
func TestSubAgent_OnATier(t *testing.T) {
	parallel(t)
	var asked []askedFor
	h := startParentOn(t, &scriptRunner{rounds: []roundFn{textRound("done")}}, &asked)
	h.cfg.Tiers = tierSet()
	sa, err := h.spawnAgentFor(context.Background(), "say done", TierLow, "", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	waitIdle(t, sa)
	if len(asked) != 1 || asked[0] != (askedFor{"local", "small"}) {
		t.Errorf("ClientFor was asked %v", asked)
	}
	if got := h.Agents()[0]; got.Tier != TierLow || got.Model != "low: small (local), effort low" {
		t.Errorf("agents pane: %+v", got)
	}
	if rec := loadAgentState(sa.h.cfg.SessionFile); rec.Tier != TierLow || rec.Model != "small" {
		t.Errorf("record %+v", rec)
	}
}

type namedRunner struct {
	agent.LLMRunner
	name string
}

// A side call runs on its tier's model; session, a tier with no model, no
// entry, or a client that cannot be built is the runner it had before.
func TestSideRunner(t *testing.T) {
	parallel(t)
	fallback := &namedRunner{name: "session"}
	var asked []askedFor
	h := &Harness{cfg: Config{
		Tiers:         tierSet(),
		SideCallTiers: map[string]string{"journal": TierLow, "fold": TierSession, "commit": TierMedium, "rules": TierHigh},
		ClientFor: func(provider, model string) (ChildClient, error) {
			asked = append(asked, askedFor{provider, model})
			if model == "big-think" {
				return ChildClient{}, errors.New("no")
			}
			return ChildClient{Runner: &namedRunner{name: provider + "/" + model}}, nil
		},
	}}
	name := func(r agent.LLMRunner) string {
		if tr, ok := r.(tierRetry); ok {
			r = tr.tier
		}
		return r.(*namedRunner).name
	}
	for kind, want := range map[string]string{
		"journal": "local/small", // fast
		"fold":    "session",     // session: the prompt cache
		"commit":  "session",     // work has no model
		"rules":   "session",     // think's client fails
		"suggest": "session",     // no entry
	} {
		if got := name(h.sideRunnerRaw(kind, fallback)); got != want {
			t.Errorf("%s: on %s, want %s", kind, got, want)
		}
	}
	if len(asked) != 2 {
		t.Errorf("ClientFor asked %v; only fast and think have models", asked)
	}
}

// fold on its default, session, calls the Shaper's own runner: the one the
// session's prompt cache is on.
func TestFoldRunner_DefaultStaysOnTheSessionModel(t *testing.T) {
	parallel(t)
	inner := &scriptRunner{rounds: []roundFn{textRound("## Ask\nx\n")}}
	other := &scriptRunner{}
	h := &Harness{cfg: Config{
		Tiers:         tierSet(),
		SideCallTiers: map[string]string{"fold": TierSession},
		ClientFor: func(string, string) (ChildClient, error) {
			return ChildClient{Runner: other}, nil
		},
	}}
	r := foldRunner{inner: inner, h: h}
	if _, _, _, err := r.call(context.Background(), []llm.Message{{Role: "user", Content: "fold"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(inner.sent) != 1 || len(other.sent) != 0 {
		t.Errorf("fold went to the session runner %d times, a tier's %d", len(inner.sent), len(other.sent))
	}
}

// errRunner refuses every call: as an error from ChatStream, or as the
// first chunk's error (a provider's 400, context too long).
type errRunner struct {
	inChunk bool
	calls   int
}

func (r *errRunner) ChatStream(context.Context, []llm.Message, []llm.ToolDef, *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.calls++
	if !r.inChunk {
		return nil, errors.New("401 bad key")
	}
	ch := make(chan llm.StreamChunk, 1)
	ch <- llm.StreamChunk{Error: "400 context length exceeded", Done: true}
	close(ch)
	return ch, nil
}

// A side call the tier model refuses is asked once more on the session's
// runner; a reply that started on the tier stays the tier's.
func TestSideRunner_RetriesOnTheSession(t *testing.T) {
	parallel(t)
	for _, inChunk := range []bool{false, true} {
		tierR := &errRunner{inChunk: inChunk}
		session := &scriptRunner{rounds: []roundFn{textRound("from the session")}}
		h := &Harness{cfg: Config{
			Tiers:         tierSet(),
			SideCallTiers: map[string]string{"journal": TierLow},
			ClientFor:     func(string, string) (ChildClient, error) { return ChildClient{Runner: tierR}, nil },
		}}
		text, errMsg, _, err := collectText(context.Background(), h.sideRunner("journal", session), []llm.Message{{Role: "user", Content: "x"}}, nil, nil)
		if err != nil || errMsg != "" || text != "from the session" || tierR.calls != 1 || len(session.sent) != 1 {
			t.Errorf("inChunk %v: %q %q %v, tier %d calls, session %d", inChunk, text, errMsg, err, tierR.calls, len(session.sent))
		}
	}
	// It worked on the tier: the session is not asked.
	tierR := &scriptRunner{rounds: []roundFn{textRound("from the tier")}}
	session := &scriptRunner{}
	h := &Harness{cfg: Config{
		Tiers:         tierSet(),
		SideCallTiers: map[string]string{"journal": TierLow},
		ClientFor:     func(string, string) (ChildClient, error) { return ChildClient{Runner: tierR}, nil },
	}}
	text, _, _, _ := collectText(context.Background(), h.sideRunner("journal", session), []llm.Message{{Role: "user", Content: "x"}}, nil, nil)
	if text != "from the tier" || len(session.sent) != 0 {
		t.Errorf("%q, session asked %d times", text, len(session.sent))
	}
	// A tier whose provider is not logged in is the session's at once.
	h.cfg.Tiers = []Tier{{Name: TierLow, Provider: "gone", Model: "small", Off: "no saved provider gone"}}
	if got := h.sideRunnerRaw("journal", session); got != agent.LLMRunner(session) {
		t.Errorf("an off tier got %T", got)
	}
}

// The fallback clientFor always had, a model on this session's provider
// with no client, is said too.
func TestSubAgent_SilentFallbackIsSaid(t *testing.T) {
	parallel(t)
	var asked []askedFor
	h := startParentOn(t, &scriptRunner{}, &asked)
	h.cfg.ClientFor = func(string, string) (ChildClient, error) { return ChildClient{}, errors.New("no such model") }
	for _, c := range []struct{ tier, model, want string }{
		{"", "missing", "missing unavailable: no such model; ran on this session's model"},
		{TierLow, "", "tier low unavailable: no such model; ran on this session's model"},
	} {
		h.cfg.Tiers = []Tier{{Name: TierLow, Model: "missing"}}
		sa, err := h.spawnAgentFor(context.Background(), "x", c.tier, "", c.model, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		waitIdle(t, sa)
		if sa.note != c.want || sa.tierName() != "" {
			t.Errorf("%+v: note %q, tier %q", c, sa.note, sa.tierName())
		}
	}
}
