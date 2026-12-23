package harness

import (
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

const briefedAsk = `dunctl ask "Which db?" --tldr "the cache needs a store" --option SQLite --pros "one file" --cons "one writer" --risks none ` +
	`--option Postgres --pros scales --cons "a server" --risks "a new dependency" --recommend SQLite --why "one writer is all it has" --file store.go`

// With no dund to keep a node (no PlanAskLink), the main agent's ask is
// asked in the turn, planned or not: nothing refuses it. (With dund it
// makes the node: asknode_test.go.) Non-interactive, it is told there is
// no one, as before.
func TestAsk_RootWithoutDundAsksInTheTurn(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "SQLite", func(c *Config) { c.NoPlanAdvance = true })
	if out := fileCall(t, h, "bash", map[string]any{"command": briefedAsk}); out != "SQLite\n" || len(*got) != 1 {
		t.Fatalf("no plan: asked directly: %q", out)
	}
	if _, err := h.PlanImport("# Plan: cache\n\n## 1 [ ] Build the cache\ndone when: it builds\n", "", false); err != nil {
		t.Fatal(err)
	}
	if out := fileCall(t, h, "bash", map[string]any{"command": briefedAsk}); !strings.HasPrefix(out, "SQLite\n") || len(*got) != 2 {
		t.Fatalf("a plan: asked directly: %q", out)
	}
	n, _ := harness(t, func(c *Config) { c.NoPlanAdvance = true }) // non-interactive
	if _, err := n.PlanImport("# Plan: cache\n\n## 1 [ ] Build\ndone when: it builds\n", "", false); err != nil {
		t.Fatal(err)
	}
	if out := fileCall(t, n, "bash", map[string]any{"command": briefedAsk}); !strings.Contains(out, "no one to ask") {
		t.Fatalf("non-interactive: %q", out)
	}
}

// An ask step's owner asks the person itself: the question carries who
// owns it, the answer is written into its root (dun's paragraph), and the
// root closes on it, which it could not before.
func TestAsk_AskOwnerAsksAndCloses(t *testing.T) {
	parallel(t)
	h, got := askHarness(t, "SQLite", func(c *Config) { c.NoPlanAdvance = true })
	text, err := plansvc.DelegatedPlan("Cache store", planfile.AskStepDoneWhen, "The person must decide: SQLite or Postgres?")
	if err != nil {
		t.Fatal(err)
	}
	if !plansvc.AskOwned(text, plansvc.DelegatedStep) {
		t.Fatalf("not an ask: %s", text)
	}
	if _, err := h.PlanImport(text, "", false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetPlanOwnerAsk("20261217-090000", "dun:main", plansvc.DelegatedStep, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.system(), "You own an ask") || !strings.Contains(h.system(), "dunctl ask (--tldr") {
		t.Fatal("no ask owner's part in the prompt")
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "SQLite"}); !strings.Contains(msg, "closes once the person has answered") {
		t.Fatalf("closed before the answer: %q", msg)
	}
	if out := fileCall(t, h, "bash", map[string]any{"command": briefedAsk}); !strings.HasPrefix(out, "SQLite\n") {
		t.Fatalf("the owner asks: %q", out)
	}
	o := (*got)[0].extra.Owner
	if o == nil || o.Step != "1" || o.Parent != "20261217-090000" || o.Plan == "" {
		t.Fatalf("owner %+v", o)
	}
	if b := (*got)[0].extra.Brief; b == nil || b.TLDR != "the cache needs a store" {
		t.Fatalf("brief %+v", b)
	}
	if kb := plansvc.ReadBrief(h.sessionDir()); kb == nil || kb.Question != "Which db?" || kb.Brief == nil || kb.Owner == nil || kb.Owner.Parent != "20261217-090000" {
		t.Fatalf("the briefing kept beside the plan: %+v", kb)
	}
	if d := h.currentPlan().Get("1").Details; !strings.Contains(d, planfile.AnswerPrefix+`(asked "Which db?"): SQLite.`) {
		t.Fatalf("the answer is not in the root: %q", d)
	}
	if _, msg := planDo(t, h, "plan.close", map[string]any{"id": "1", "account": "SQLite: one writer is all it has"}); msg != "" {
		t.Fatalf("closed on the answer: %q", msg)
	}
}

// An ask owner proposes, as the main agent does (asknode_test.go).
func TestPropose_AskOwnerProposes(t *testing.T) {
	parallel(t)
	h, _ := proposeHarness(t)
	if _, err := h.PlanImport("# Plan: reply\n\n## 1 [ ] Draft it\ndone when: drafted\n", "", false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetPlanOwnerAsk("20261217-090000", "", "", true); err != nil {
		t.Fatal(err)
	}
	p := map[string]any{"text": "Friday.", "use": "reply to Dana", "why": "she asked", "tldr": "a reply", "risks": "none"}
	if out, msg := proposeCall(t, h, h.control.token, p); msg != "" || !strings.Contains(out, `"status":"pending"`) {
		t.Fatalf("ask owner: %q %q", out, msg)
	}
}
