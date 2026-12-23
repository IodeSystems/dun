package harness

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/spendmeter"
)

// A response's money names the conversation that asked: a sub-agent's
// turn, told by its trace id, lands on the ledger entry and the round
// line with its conversation and its child; the session's own round
// carries the conversation and no child.
func TestUsageIsAttributedToTheConversationThatAsked(t *testing.T) {
	dir := t.TempDir()
	ledDir := t.TempDir()
	h := &Harness{cfg: Config{SessionFile: "/x/20261024-150405.jsonl"}}
	h.rounds.ledger = NewStatsLedger(dir)
	m := spendmeter.NewMeter()
	m.SetLedger(spendmeter.NewLedger(ledDir), "fp")
	m.SetSession("20261024-150405")
	m.SetRoundHook(h.noteRound)
	m.SetAttributor(h.attribution)
	main := m.NoteAs(spendmeter.Source{Provider: "p", Key: "fp", Model: "m", Role: spendmeter.RoleMain})
	child := m.NoteAs(spendmeter.Source{Provider: "p", Key: "fp", Model: "small", Role: spendmeter.RoleModel})

	child(llm.Usage{TraceID: "dun-20261024-150405-ab12-child#2-1", PromptTokens: 800, CompletionTokens: 20, LatencyMS: 300,
		Cost: llm.Cost{Amount: 0.07, Currency: "USD", Reported: true}})
	main(llm.Usage{TraceID: "dun-20261024-150405-ab12-main-2", PromptTokens: 1000, CompletionTokens: 30, LatencyMS: 400,
		Cost: llm.Cost{Amount: 0.01, Currency: "USD", Reported: true}})
	// A sub-agent's side call is still its child's money.
	child(llm.Usage{TraceID: "dun-20261024-150405-ab12-child#2.fold-3", PromptTokens: 200, CompletionTokens: 10, LatencyMS: 100})

	b, err := readRounds(dir)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 3 {
		t.Fatalf("rounds: %d lines\n%s", len(lines), b)
	}
	var rounds [3]RoundStat
	for i, line := range lines {
		if err := json.Unmarshal([]byte(line), &rounds[i]); err != nil {
			t.Fatal(err)
		}
	}
	if rounds[0].Conversation != "20261024-150405.c1" || rounds[0].Child != "child#2" {
		t.Errorf("child round: conversation=%q child=%q", rounds[0].Conversation, rounds[0].Child)
	}
	if rounds[1].Conversation != "20261024-150405.c1" || rounds[1].Child != "" {
		t.Errorf("main round: conversation=%q child=%q", rounds[1].Conversation, rounds[1].Child)
	}
	if rounds[2].Child != "child#2" || rounds[2].Role != RoleFold {
		t.Errorf("child side call: child=%q role=%q", rounds[2].Child, rounds[2].Role)
	}
	if !strings.Contains(lines[0], `"conversation":"20261024-150405.c1"`) || !strings.Contains(lines[0], `"child":"child#2"`) {
		t.Errorf("child round line on disk: %s", lines[0])
	}

	entries := spendmeter.NewLedger(ledDir).SessionEntries("20261024-150405")
	if len(entries) != 2 {
		t.Fatalf("ledger entries = %d, want 2 (costed rounds only): %+v", len(entries), entries)
	}
	if entries[0].Conversation != "20261024-150405.c1" || entries[0].Child != "child#2" || entries[0].Cost != 0.07 {
		t.Errorf("child ledger entry: %+v", entries[0])
	}
	if entries[1].Conversation != "20261024-150405.c1" || entries[1].Child != "" || entries[1].Cost != 0.01 {
		t.Errorf("main ledger entry: %+v", entries[1])
	}
}

// Without an attributor, a costed line carries no conversation or child:
// attribution is opt-in, and old lines stay readable as before.
func TestAttributionAbsentWithoutAttributor(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	m := spendmeter.NewMeter()
	m.SetLedger(spendmeter.NewLedger(dir), "fp")
	m.SetSession("s1")
	m.NoteAs(spendmeter.Source{Provider: "p", Key: "fp", Model: "m"})(llm.Usage{
		TraceID: "dun-20261024-150405-ab12-child#2-1", Cost: llm.Cost{Amount: 0.5, Currency: "USD", Reported: true}})
	entries := spendmeter.NewLedger(dir).SessionEntries("s1")
	if len(entries) != 1 || entries[0].Conversation != "" || entries[0].Child != "" {
		t.Fatalf("entries = %+v", entries)
	}
	if childOfTrace("dun-20261024-150405-ab12-child#1.2-5") != "child#1.2" ||
		childOfTrace("dun-20261024-150405-ab12-child#1.2.fold-6") != "child#1.2" ||
		childOfTrace("dun-20261024-150405-ab12-fold-7") != "" ||
		childOfTrace("not-a-trace") != "" {
		t.Errorf("childOfTrace misparses nested/side-call traces")
	}
}

// noteRound accumulates a child's cost and context on the child, by
// trace id: side calls count, a nested child folds into its direct
// child, a round in a second currency does not join the first one's
// total, and the session's own rounds touch no child.
func TestNoteRoundAccumulatesChildCostAndContext(t *testing.T) {
	h := &Harness{cfg: Config{SessionFile: "/x/20261024-150405.jsonl"}}
	sa := &subAgent{num: 2, prompt: "lint", parent: h, state: agentIdle}
	h.agents = map[int]*subAgent{2: sa}
	m := spendmeter.NewMeter()
	m.SetRoundHook(h.noteRound)
	child := m.NoteAs(spendmeter.Source{Provider: "p", Key: "fp", Model: "small", Role: spendmeter.RoleModel})
	main := m.NoteAs(spendmeter.Source{Provider: "p", Key: "fp", Model: "m", Role: spendmeter.RoleMain})

	main(llm.Usage{TraceID: "dun-20261024-150405-ab12-main-1", PromptTokens: 9999, Cost: llm.Cost{Amount: 1, Currency: "USD", Reported: true}})
	child(llm.Usage{TraceID: "dun-20261024-150405-ab12-child#2-2", PromptTokens: 800, Cost: llm.Cost{Amount: 0.07, Currency: "USD", Reported: true}})
	child(llm.Usage{TraceID: "dun-20261024-150405-ab12-child#2.fold-3", PromptTokens: 200, Cost: llm.Cost{Amount: 0.03, Currency: "USD", Reported: true}})
	child(llm.Usage{TraceID: "dun-20261024-150405-ab12-child#2.1-4", PromptTokens: 900, Cost: llm.Cost{Amount: 5, Currency: "EUR", Reported: true}})
	child(llm.Usage{TraceID: "dun-20261024-150405-ab12-child#9-5", PromptTokens: 1, Cost: llm.Cost{Amount: 1, Currency: "USD", Reported: true}})

	agents := h.Agents()
	if len(agents) != 1 {
		t.Fatalf("agents = %+v", agents)
	}
	if agents[0].Cost != 0.10 || agents[0].Currency != "USD" || agents[0].Context != 900 {
		t.Errorf("child 2: cost=%v currency=%q context=%d, want 0.10 USD 900", agents[0].Cost, agents[0].Currency, agents[0].Context)
	}
}
