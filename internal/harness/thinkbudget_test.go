package harness

import (
	"context"
	"testing"

	"github.com/iodesystems/agentkit/llm"
)

// budgetOf is opts' budget, -1 for none.
func budgetOf(opts *llm.ChatOpts) int {
	if opts.ReasoningBudgetTokens == nil {
		return -1
	}
	return *opts.ReasoningBudgetTokens
}

// A request of the default size: window 102400, prompt 1000, so max_tokens
// is the 32768 cap and high's budget a quarter of the context left (25350),
// under the cap less the answer's room (28672).
const (
	tbWindow = 102400
	tbPrompt = 1000
	tbHigh   = (tbWindow - tbPrompt) / thinkContextShare // under the output cap's 28672: a quarter of the context left
)

func TestStepThinkBudget(t *testing.T) {
	for _, c := range []struct {
		word      string
		bump, max int
		want      int
		ok        bool
	}{
		{"low", 0, 32768, 2048, true},
		{"medium", 0, 32768, 6144, true},
		{"high", 0, 32768, 28672, true},
		{"high", 0, 16384, 12288, true}, // DUN_MAX_OUTPUT_TOKENS=16384
		{"low", 1, 32768, 6144, true},   // a step-up: one word up
		{"low", 5, 32768, 28672, true},  // at most high
		{"medium", 0, 8192, 4096, true}, // at most max_tokens less the answer's room
		{"low", 0, 4096, 0, false},      // no room
		{"low", 0, 0, 2048, true},       // uncapped: the word's own number
		{"high", 0, 0, 0, false},        // uncapped: high has none of its own
		{"xhigh", 0, 32768, 0, false},   // not a step word
		{"", 0, 32768, 0, false},
	} {
		got, ok := stepThinkBudget(c.word, c.bump, c.max, 0)
		if got != c.want || ok != c.ok {
			t.Errorf("%s +%d of %d: %d %v, want %d %v", c.word, c.bump, c.max, got, ok, c.want, c.ok)
		}
	}
	t.Setenv("DUN_THINK_BUDGET", "low=1000, medium=3000,high=9000,bogus=1,low=x,medium=0")
	if b := thinkBudgets(); b["low"] != 1000 || b["medium"] != 3000 || b["high"] != 9000 || b["plan"] != 6144 || b["between"] != 4096 || len(b) != 5 {
		t.Errorf("override: %v", b)
	}
	if n, _ := stepThinkBudget("high", 0, 32768, 0); n != 9000 {
		t.Errorf("high override: %d", n)
	}
}

func TestPhaseThinkBudget(t *testing.T) {
	for _, c := range []struct {
		phase string
		max   int
		want  int
		ok    bool
	}{
		{"plan", 32768, 6144, true},
		{"between", 32768, 4096, true},
		{"plan", 8192, 4096, true},  // clamped to max_tokens less the answer's room
		{"between", 4096, 0, false}, // no room
		{"plan", 0, 6144, true},     // uncapped
	} {
		got, ok := phaseThinkBudget(c.phase, 0, c.max, 0)
		if got != c.want || ok != c.ok {
			t.Errorf("%s of %d: %d %v, want %d %v", c.phase, c.max, got, ok, c.want, c.ok)
		}
	}
	t.Setenv("DUN_THINK_BUDGET", "plan=1000,between=0")
	if n, ok := phaseThinkBudget("plan", 0, 32768, 0); n != 1000 || !ok {
		t.Errorf("plan override: %d %v", n, ok)
	}
	if n, ok := phaseThinkBudget("between", 0, 32768, 0); n != 0 || ok {
		t.Errorf("between=0: %d %v", n, ok)
	}
	if b := thinkBudgets(); b["low"] != 2048 {
		t.Errorf("step defaults kept: %v", b)
	}
}

// The options dun builds per request (roundOpts), lean mode, openai
// dialect: planning sends no budget; each step word its budget, with the
// budget message; a step-up raises it; the request event's budget follows.
func TestRoundOpts_LeanStepBudget(t *testing.T) {
	capsHome(t)
	srv := newLevelServer(t, []string{"low", "medium", "xhigh"})
	c := srv.client()
	SetReasoningDialect(c, llm.DialectOpenAI)
	h, _ := leanHarness(t, func(cfg *Config) { cfg.Client = c; cfg.NoPlanAdvance = true })
	tok := h.lean.token
	build := func() *llm.ChatOpts {
		t.Helper()
		opts := &llm.ChatOpts{}
		if _, ok := h.roundOpts(opts, tbWindow, tbPrompt); !ok {
			t.Fatal("no generation budget")
		}
		return opts
	}
	// Planning: no step, none started. The plan budget.
	if o := build(); budgetOf(o) != 6144 || o.MaxTokens != defaultMaxOutputTokens || h.sentBudget.Load() != 6144 || h.sentPhase.Load() != "plan" {
		t.Errorf("planning: budget %d max %d sent %d %v", budgetOf(o), o.MaxTokens, h.sentBudget.Load(), h.sentPhase.Load())
	}
	for _, s := range []struct{ effort string }{{"low"}, {"medium"}, {"high"}} {
		if _, msg := ctlCall(t, h, tok, "plan.add", map[string]any{"title": s.effort, "effort": s.effort, "done_when": "ok"}); msg != "" {
			t.Fatal(msg)
		}
	}
	// Steps added, none started: still planning.
	if o := build(); budgetOf(o) != 6144 || h.sentPhase.Load() != "plan" {
		t.Errorf("planned, not started: %d %v", budgetOf(o), h.sentPhase.Load())
	}
	for id, want := range map[string]int{"1": 2048, "2": 6144, "3": tbHigh} {
		if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": id}); msg != "" {
			t.Fatal(msg)
		}
		o := build()
		if budgetOf(o) != want || o.ReasoningBudgetMessage != llm.DefaultBudgetMessage || h.sentBudget.Load() != int64(want) || h.sentPhase.Load() != "step" {
			t.Errorf("step %s: budget %d msg %q sent %d, want %d", id, budgetOf(o), o.ReasoningBudgetMessage, h.sentBudget.Load(), want)
		}
		if _, msg := ctlCall(t, h, tok, "plan.close", map[string]any{"id": id, "account": "ok"}); msg != "" {
			t.Fatal(msg)
		}
	}
	// No step doing again, three done: between steps.
	if o := build(); budgetOf(o) != 4096 || h.sentPhase.Load() != "between" {
		t.Errorf("after the steps: %d %v", budgetOf(o), h.sentPhase.Load())
	}
	// between=0 and plan=0: nothing sent (openai dialect: no budget at all).
	t.Setenv("DUN_THINK_BUDGET", "plan=0,between=0")
	if o := build(); budgetOf(o) != -1 || h.sentBudget.Load() != 0 || h.sentPhase.Load() != "" {
		t.Errorf("between=0: %d %v", budgetOf(o), h.sentPhase.Load())
	}
	t.Setenv("DUN_THINK_BUDGET", "")
	// Step-up: a low step after two failed results is one word up.
	if _, msg := ctlCall(t, h, tok, "plan.add", map[string]any{"title": "again", "effort": "low", "done_when": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": "4"}); msg != "" {
		t.Fatal(msg)
	}
	if o := build(); budgetOf(o) != 2048 {
		t.Fatalf("step 4: %d", budgetOf(o))
	}
	h.leanNoteResult(true)
	h.leanNoteResult(true)
	if o := build(); budgetOf(o) != 6144 {
		t.Errorf("step 4 after a step-up: %d, want 6144", budgetOf(o))
	}
}

// End to end, through the client to a fake server, openai dialect: the
// body carries reasoning_budget_tokens (and the message) for each step's
// word, 6144 while planning, 4096 between steps, none with between=0.
func TestLean_ThinkBudgetOnTheWire(t *testing.T) {
	capsHome(t)
	srv := newLevelServer(t, []string{"low", "medium", "xhigh"})
	c := srv.client()
	SetReasoningDialect(c, llm.DialectOpenAI)
	h, _ := leanHarness(t, func(cfg *Config) { cfg.Client = c; cfg.NoPlanAdvance = true })
	tok := h.lean.token
	send := func() map[string]any {
		t.Helper()
		opts := &llm.ChatOpts{}
		h.roundOpts(opts, tbWindow, tbPrompt)
		text, errMsg, _, err := collectText(context.Background(), h.teeTurn(h.client, nil), []llm.Message{{Role: "user", Content: "hi"}}, nil, opts)
		if err != nil || errMsg != "" || text != "hi" {
			t.Fatalf("round: %q %q %v", text, errMsg, err)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.bodies[len(srv.bodies)-1]
	}
	budget := func(b map[string]any) int {
		n, ok := b["reasoning_budget_tokens"].(float64)
		if !ok {
			return -1
		}
		return int(n)
	}
	if b := send(); budget(b) != 6144 || b["reasoning_budget_message"] != llm.DefaultBudgetMessage {
		t.Errorf("planning: %v", b)
	}
	for _, e := range []string{"low", "medium", "high"} {
		if _, msg := ctlCall(t, h, tok, "plan.add", map[string]any{"title": e, "effort": e, "done_when": "ok"}); msg != "" {
			t.Fatal(msg)
		}
	}
	for _, s := range []struct {
		id     string
		budget int
	}{{"1", 2048}, {"2", 6144}, {"3", tbHigh}} {
		if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": s.id}); msg != "" {
			t.Fatal(msg)
		}
		b := send()
		if budget(b) != s.budget || b["reasoning_budget_message"] != llm.DefaultBudgetMessage || b["max_tokens"] != float64(defaultMaxOutputTokens) {
			t.Errorf("step %s: budget %v msg %v max %v, want %d", s.id, b["reasoning_budget_tokens"], b["reasoning_budget_message"], b["max_tokens"], s.budget)
		}
		if _, msg := ctlCall(t, h, tok, "plan.close", map[string]any{"id": s.id, "account": "ok"}); msg != "" {
			t.Fatal(msg)
		}
	}
	if b := send(); budget(b) != 4096 {
		t.Errorf("between steps: %v", b["reasoning_budget_tokens"])
	}
	t.Setenv("DUN_THINK_BUDGET", "between=0")
	if b := send(); budget(b) != -1 || b["reasoning_budget_message"] != nil {
		t.Errorf("between=0: %v", b)
	}
}

// A step-up outside a step doubles the phase's budget per rung, at most the
// reserve: polyglot-c-py (2026-12-05) stepped up to max with no plan, and
// every request still carried 6144.
func TestPhaseThinkBudget_StepUp(t *testing.T) {
	for _, c := range []struct{ bump, max, want int }{
		{0, 32768, 6144},
		{1, 32768, 12288},
		{2, 32768, 24576},
		{3, 32768, 32768 - thinkAnswerRoom}, // the reserve, as high in a step
		{40, 32768, 32768 - thinkAnswerRoom},
		{2, 0, 24576}, // uncapped
	} {
		if got, ok := phaseThinkBudget("plan", c.bump, c.max, 0); got != c.want || !ok {
			t.Errorf("plan +%d of %d: %d %v, want %d", c.bump, c.max, got, ok, c.want)
		}
	}
}

// The ceiling is a quarter of the context left, under the output cap's:
// a step-up's doubling and high's reserve both stop there.
func TestThinkBudget_ContextCeiling(t *testing.T) {
	for _, c := range []struct {
		name string
		got  func() (int, bool)
		want int
	}{
		{"plan +3, 101k left", func() (int, bool) { return phaseThinkBudget("plan", 3, 32768, 101072) }, 25268},
		{"plan +3, 51k left", func() (int, bool) { return phaseThinkBudget("plan", 3, 32768, 51072) }, 12768},
		{"plan +0, 20k left", func() (int, bool) { return phaseThinkBudget("plan", 0, 32768, 20000) }, 5000},
		{"high, 51k left", func() (int, bool) { return stepThinkBudget("high", 0, 32768, 51072) }, 12768},
		{"high, 200k left", func() (int, bool) { return stepThinkBudget("high", 0, 32768, 200000) }, 28672}, // the output cap's
		{"low, 51k left", func() (int, bool) { return stepThinkBudget("low", 0, 32768, 51072) }, 2048},
	} {
		if n, ok := c.got(); n != c.want || !ok {
			t.Errorf("%s: %d %v, want %d", c.name, n, ok, c.want)
		}
	}
}

// Through roundOpts: no plan, two failed results; the next request's budget
// is the plan budget one rung up, and the near-loop's forced step-up is one
// more.
func TestRoundOpts_PlanPhaseStepUp(t *testing.T) {
	capsHome(t)
	srv := newLevelServer(t, []string{"low", "medium", "xhigh"})
	c := srv.client()
	SetReasoningDialect(c, llm.DialectOpenAI)
	// The trial's: a saved medium (a default level has no rung to climb).
	h, _ := leanHarness(t, func(cfg *Config) { cfg.Client = c; cfg.NoPlanAdvance = true; cfg.Effort = "medium" })
	build := func() int {
		t.Helper()
		opts := &llm.ChatOpts{}
		if _, ok := h.roundOpts(opts, tbWindow, tbPrompt); !ok {
			t.Fatal("no generation budget")
		}
		return budgetOf(opts)
	}
	if n := build(); n != 6144 {
		t.Fatalf("planning: %d", n)
	}
	h.leanNoteResult(true)
	h.leanNoteResult(true)
	if n := build(); n != 12288 || h.sentPhase.Load() != "plan" {
		t.Errorf("after a step-up: %d %v, want 12288 plan", n, h.sentPhase.Load())
	}
	h.leanForceStepUp()
	if n := build(); n != 24576 {
		t.Errorf("after a forced step-up: %d, want 24576", n)
	}
}

// A step of the model's own doing with no effort word is budgeted as
// planning is: 6144, doubled per step-up rung. It went out with none, and
// basalt injects none: such requests thought to the 32768 output cap
// (held-out v8 run, 2026-12-07).
func TestRoundOpts_UnwordedStepBudget(t *testing.T) {
	capsHome(t)
	srv := newLevelServer(t, []string{"low", "medium", "xhigh"})
	c := srv.client()
	SetReasoningDialect(c, llm.DialectOpenAI)
	h, _ := leanHarness(t, func(cfg *Config) { cfg.Client = c; cfg.NoPlanAdvance = true; cfg.Effort = "medium" })
	tok := h.lean.token
	build := func() int {
		t.Helper()
		opts := &llm.ChatOpts{}
		if _, ok := h.roundOpts(opts, tbWindow, tbPrompt); !ok {
			t.Fatal("no generation budget")
		}
		return budgetOf(opts)
	}
	if _, msg := ctlCall(t, h, tok, "plan.add", map[string]any{"title": "mine", "done_when": "ok"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if n := build(); n != 6144 || h.sentPhase.Load() != "step" {
		t.Fatalf("own step, no word: %d %v, want 6144 step", n, h.sentPhase.Load())
	}
	h.leanNoteResult(true)
	h.leanNoteResult(true)
	if n := build(); n != 12288 {
		t.Errorf("after a step-up: %d, want 12288", n)
	}
	// The person's /effort: nothing of lean's, as for a worded step.
	h.effortHere.Store(true)
	if n := build(); n != -1 {
		t.Errorf("with /effort here: %d, want none", n)
	}
}
