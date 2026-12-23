package harness

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/spendmeter"
)

// A fold call on the session's own client (the prefix path) is a round of
// role fold, with its trace id, prompt and cached: not a main round, so no
// shrink line, and the next main round's shrink is measured against the
// last main round, not the fold (live, 2026-12-08: it was role main, wrote
// a shrink with no cause, and moved the baseline).
func TestRoundStats_FoldCallIsItsOwnRole(t *testing.T) {
	dir := t.TempDir()
	h := &Harness{cfg: Config{SessionFile: "/x/20261208-1.jsonl"}, cache: &cacheStats{}}
	h.rounds.ledger = NewStatsLedger(dir)
	m := spendmeter.NewMeter()
	m.SetRoundHook(h.noteRound)
	main := m.NoteAs(spendmeter.Source{Provider: "p", Model: "m", Role: spendmeter.RoleMain})
	cached := func(n int) *llm.PromptTokensDetails { return &llm.PromptTokensDetails{CachedTokens: n} }

	const foldID = "dun-20261208-120000-7f3a-fold-4"
	const childFoldID = "dun-20261208-120000-7f3a-child#2.fold-5"
	h.BeginTurnStats()
	main(llm.Usage{PromptTokens: 13048, PromptTokensDetails: cached(13034), CompletionTokens: 20, TraceID: "dun-20261208-120000-7f3a-main-3"})
	main(llm.Usage{PromptTokens: 8166, PromptTokensDetails: cached(0), CompletionTokens: 900, TraceID: foldID})
	main(llm.Usage{PromptTokens: 7000, PromptTokensDetails: cached(10), CompletionTokens: 500, TraceID: childFoldID})
	main(llm.Usage{PromptTokens: 13500, PromptTokensDetails: cached(13000), CompletionTokens: 30, TraceID: "dun-20261208-120000-7f3a-main-6"})
	turn := h.EndTurnStats()

	b, err := readRounds(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), `"kind":"shrink"`); n != 0 {
		t.Errorf("%d shrink lines; a fold call is not a main round:\n%s", n, b)
	}
	var rounds []RoundStat
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r RoundStat
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatal(err)
		}
		rounds = append(rounds, r)
	}
	if len(rounds) != 4 {
		t.Fatalf("%d lines:\n%s", len(rounds), b)
	}
	if r := rounds[1]; r.Role != RoleFold || r.Trace != foldID || r.Prompt != 8166 || r.Cached != 0 || r.Completion != 900 {
		t.Errorf("fold round: %+v", r)
	}
	if r := rounds[2]; r.Role != RoleFold || r.Trace != childFoldID {
		t.Errorf("a sub-agent's fold round: %+v", r)
	}
	if r := rounds[3]; r.Role != spendmeter.RoleMain || r.Trace == "" {
		t.Errorf("main round: %+v", r)
	}
	// The turn still counts the fold's tokens: what the turn cost.
	if turn.Rounds != 4 || turn.Prompt != 13048+8166+7000+13500 {
		t.Errorf("turn %+v", turn)
	}

	// The baseline is the last main round's: a main round under it after
	// the fold is a shrink from 13500, not from the fold's 7000.
	h.rounds.ledger = NewStatsLedger(t.TempDir())
	main(llm.Usage{PromptTokens: 6000, TraceID: "dun-20261208-120000-7f3a-main-7"})
	b, _ = readRounds(h.rounds.ledger.dir)
	var ev ShrinkEvent
	if err := json.Unmarshal([]byte(strings.Split(string(b), "\n")[0]), &ev); err != nil || ev.Kind != "shrink" || ev.Before != 13500 || ev.After != 6000 {
		t.Errorf("shrink after the fold: %+v (%v)\n%s", ev, err, b)
	}

	// Summary's main rounds leave the fold out.
	if s := NewStatsLedger(dir).Summary(rounds[0].Time.Add(-1)); s.Rounds != 2 || s.Prompt != 13048+13500 {
		t.Errorf("summary %+v", s)
	}
}

func TestSideKindOfTrace(t *testing.T) {
	parallel(t)
	for id, want := range map[string]string{
		"dun-20261208-120000-7f3a-fold-4":           "fold",
		"dun-20261208-120000-7f3a-child#2.fold-5":   "fold",
		"dun-20261208-120000-7f3a-child#2.3.fold-5": "fold",
		"dun-20261208-120000-7f3a-suggest-3":        "suggest",
		"dun-20261208-120000-7f3a-commit-3":         "commit",
		"dun-mem-7f3a-rephrase-1":                   "rephrase",
		"dun-20261208-120000-7f3a-child#1.learn-8":  "learn",
		"dun-20261208-120000-7f3a-main-3":           "",
		"dun-20261208-120000-7f3a-child#2-3":        "",
		"dun-20261208-120000-7f3a-child#2.3-4":      "",
		"dund-main-probe:caps-1":                    "",
		"":                                          "",
		"fold":                                      "",
	} {
		if got := sideKindOfTrace(id); got != want {
			t.Errorf("sideKindOfTrace(%q) = %q, want %q", id, got, want)
		}
	}
}

// Every side call is its own role, its kind, whatever client sent it: a
// commit message, a suggestion or a rephrase on the session's client is no
// main round, writes no shrink line and leaves the baseline alone; a side
// call on a tier model is its kind too. A sub-agent's own rounds stay main.
// The turn still counts them all.
func TestRoundStats_SideCallsAreTheirOwnRoles(t *testing.T) {
	dir := t.TempDir()
	h := &Harness{cfg: Config{SessionFile: "/x/20261208-2.jsonl"}, cache: &cacheStats{}}
	h.rounds.ledger = NewStatsLedger(dir)
	m := spendmeter.NewMeter()
	m.SetRoundHook(h.noteRound)
	main := m.NoteAs(spendmeter.Source{Provider: "p", Model: "m", Role: spendmeter.RoleMain})
	tier := m.NoteAs(spendmeter.Source{Provider: "p", Model: "small", Role: spendmeter.RoleModel})
	id := func(role string, n int) string { return "dun-20261208-120000-7f3a-" + role + "-" + string(rune('0'+n)) }

	h.BeginTurnStats()
	main(llm.Usage{PromptTokens: 12000, CompletionTokens: 10, TraceID: id("main", 1)})
	main(llm.Usage{PromptTokens: 900, CompletionTokens: 40, TraceID: id("commit", 2)})
	main(llm.Usage{PromptTokens: 3000, CompletionTokens: 20, TraceID: id("suggest", 3)})
	main(llm.Usage{PromptTokens: 400, CompletionTokens: 30, TraceID: id("rephrase", 4)})
	tier(llm.Usage{PromptTokens: 500, CompletionTokens: 5, TraceID: id("rules", 5)})
	main(llm.Usage{PromptTokens: 12500, CompletionTokens: 10, TraceID: id("child#1", 6)})
	main(llm.Usage{PromptTokens: 12600, CompletionTokens: 10, TraceID: id("main", 7)})
	turn := h.EndTurnStats()

	b, err := readRounds(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), `"kind":"shrink"`); n != 0 {
		t.Errorf("%d shrink lines; a side call is not a main round:\n%s", n, b)
	}
	var roles []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var r RoundStat
		if err := json.Unmarshal([]byte(l), &r); err != nil {
			t.Fatal(err)
		}
		roles = append(roles, r.Role)
	}
	if want := "main commit suggest rephrase rules main main"; strings.Join(roles, " ") != want {
		t.Errorf("roles %v, want %s", roles, want)
	}
	if turn.Rounds != 7 || turn.Prompt != 12000+900+3000+400+500+12500+12600 {
		t.Errorf("turn %+v", turn)
	}
}

// foldUsageFake replies with a summary and usage, one per call.
type foldUsageFake struct {
	reply string
	usage []llm.Usage
	calls int
}

func (f *foldUsageFake) ChatStream(_ context.Context, _ []llm.Message, _ []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	u := f.usage[min(f.calls, len(f.usage)-1)]
	f.calls++
	if opts != nil {
		u.TraceID = opts.TraceID
	}
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: f.reply, Done: true, FinishReason: "stop"}
	ch <- llm.StreamChunk{Usage: &u}
	close(ch)
	return ch, nil
}

// The fold line carries its summary calls' own prompt, cached and
// completion, summed, and the last call's trace: cached/prompt on the line
// is the fold's cache reuse. The sums start over after the line.
func TestFoldLine_CarriesItsCallsTokens(t *testing.T) {
	h := newNoteHarness(t)
	dir := t.TempDir()
	h.rounds.ledger = NewStatsLedger(dir)
	h.cache = &cacheStats{}
	h.ask = foldAsk{id: "u", text: repoAsk, at: 1}
	f := &foldUsageFake{reply: foldGoodSummary(repoAsk), usage: []llm.Usage{
		{PromptTokens: 9611, PromptTokensDetails: &llm.PromptTokensDetails{CachedTokens: 8126}, CompletionTokens: 700},
	}}
	h.foldBegin()
	opts := &llm.ChatOpts{MaxTokens: 1000, Effort: llm.EffortNone, TraceID: "dun-20261208-120000-7f3a-fold-9"}
	if _, errMsg, _, err := collectText(foldCtx(t), foldRunner{inner: f, h: h}, foldMsgs(), nil, opts); err != nil || errMsg != "" {
		t.Fatalf("fold call: %q %v", errMsg, err)
	}
	h.noteCompactionCause(agent.CompactionInfo{TokensBefore: 90000, TokensAfter: 12000}, foldByShaper)
	h.noteCompactionCause(agent.CompactionInfo{TokensBefore: 50000, TokensAfter: 10000}, foldByOverflow)
	var folds []RoundEvent
	for _, e := range ledgerEvents(t, dir) {
		if e.Kind == "fold" {
			folds = append(folds, e)
		}
	}
	if len(folds) != 2 {
		t.Fatalf("fold lines %+v", folds)
	}
	if e := folds[0]; e.Prompt != 9611 || e.Cached != 8126 || e.Completion != 700 || e.Trace != opts.TraceID {
		t.Errorf("fold line %+v", e)
	}
	if e := folds[1]; e.Prompt != 0 || e.Cached != 0 || e.Trace != "" {
		t.Errorf("a fold with no calls of its own: %+v", e)
	}
}
