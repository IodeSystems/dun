package harness

import (
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
)

// thinkbudget.go — a thinking budget per lean step effort.
//
// The step's effort word alone barely changes how long Qwen3.8 thinks (eval
// arm L3, 2026-11-27: a low step spent 9.4k output tokens in 2 requests),
// and the model takes reasoning_effort low|medium|xhigh only. What does cap
// thinking is reasoning_budget_tokens: probed against corrallm (llama.cpp
// behind it) 2026-11-27, a budget of 400 stopped thinking at 409 tokens,
// mid-word, with reasoning_budget_message appended, the think block closed
// and the full answer after it (finish_reason stop). With no budget sent,
// corrallm injects one: a fraction of the context left, at most 8192 and at
// most max_tokens-2048 (corrallm's owner, code read) — the ~8.3k stop every
// arm showed.
//
// So a step that is doing sends a budget by its word: low 2048, medium
// 6144, high the request's whole reserve (max_tokens less thinkAnswerRoom,
// so the answer keeps room after the cut). DUN_THINK_BUDGET overrides
// ("low=2048,medium=6144,high=12288"). A step-up raises the budget one word
// per rung (low → medium → high). A step doing with no word (the model's
// own steps, the current-ask step, a child's decimal) is budgeted as
// planning is (leanUnwordedStep). Lean off: nothing changes — the request
// carries what it did before (see stepBudgetOpts).
//
// Outside a step, in lean mode, the time is budgeted too (eval, 2026-11-27:
// 70% of reasoning tokens fell outside steps): planning (no step doing, none
// started yet) 6144, between steps (none doing, one done or started before)
// 4096. DUN_THINK_BUDGET keys plan= and between=; 0 sends nothing (the
// endpoint's own default).
//
// A step-up outside a step doubles the phase's budget per rung, at most the
// request's reserve (what high gets in a step). Before 2026-12-05 it raised
// only the effort word, which per the measurement above barely moves the
// thinking: polyglot-c-py (lean, Qwen4-35B-A3B) stepped up to max and every
// request still went out with 6144, and the one long think of its stuck
// stretch was cut there, mid-analysis (docs/lean.md "Thinking outside a
// step").

// thinkAnswerRoom is the part of max_tokens a budget never takes: the answer
// gets what is left after the cut, and corrallm's owner advises
// max_tokens >= budget + 4096.
const thinkAnswerRoom = 4096

// thinkContextShare: no budget is more than 1/thinkContextShare of the
// context left (the window less this request's prompt), so a step-up's
// doubling is held by what the session can still afford, not only by the
// output cap (USER 2026-12-07). A quarter: about 25k of a 131k window
// with a 30k prompt, 13k with an 80k one. Thinking is not replayed, so a
// long think costs the request, not the context after it.
const thinkContextShare = 4

// thinkRoom is the most a budget may be against a request of maxTokens with
// ctxLeft of the window left (0: unknown): maxTokens less the answer's
// room, at most a share of the context left. ok=false: no room, or no
// max_tokens known (then a word's own number stands).
func thinkRoom(maxTokens, ctxLeft int) (int, bool) {
	if maxTokens <= 0 {
		return 0, false
	}
	room := maxTokens - thinkAnswerRoom
	if ctxLeft > 0 {
		room = min(room, ctxLeft/thinkContextShare)
	}
	return room, true
}

// thinkWords are the step words a budget is set for, in ladder order.
var thinkWords = []string{EffortLow, EffortMedium, EffortHigh}

// defaultThinkBudgets are the budgets for low and medium; high has none of
// its own (the whole reserve).
var defaultThinkBudgets = map[string]int{EffortLow: 2048, EffortMedium: 6144, thinkPlan: 6144, thinkBetween: 4096}

// The phases outside a step that have a budget of their own, and the phase
// names the request event carries (thinkStep is a doing step's).
const (
	thinkPlan    = "plan"
	thinkBetween = "between"
	thinkStep    = "step"
)

// thinkBudgets is DUN_THINK_BUDGET over the defaults. A word left out keeps
// its default; a bad entry is logged and ignored. plan and between take 0
// (none); the step words need a number above 0.
func thinkBudgets() map[string]int {
	out := map[string]int{}
	for k, v := range defaultThinkBudgets {
		out[k] = v
	}
	env := strings.TrimSpace(os.Getenv("DUN_THINK_BUDGET"))
	if env == "" {
		return out
	}
	for _, part := range strings.Split(env, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		k = strings.ToLower(strings.TrimSpace(k))
		n, err := strconv.Atoi(strings.TrimSpace(v))
		phase := k == thinkPlan || k == thinkBetween
		if !ok || err != nil || n < 0 || (n == 0 && !phase) || !(phase || slices.Contains(thinkWords, k)) {
			log.Printf("dun: ignoring DUN_THINK_BUDGET entry %q (want low|medium|high=<tokens>, plan|between=<tokens, 0 none>)", part)
			continue
		}
		out[k] = n
	}
	return out
}

// stepThinkBudget is the budget for a step's word raised bump rungs, against
// a request of maxTokens with ctxLeft of the window left: at most thinkRoom.
// maxTokens 0 (no window known, the response uncapped): a word's own number
// only, so high with no number of its own has none. ok=false: no budget.
func stepThinkBudget(word string, bump, maxTokens, ctxLeft int) (int, bool) {
	i := slices.Index(thinkWords, word)
	if i < 0 {
		return 0, false
	}
	word = thinkWords[min(i+max(bump, 0), len(thinkWords)-1)]
	n, has := thinkBudgets()[word]
	room, known := thinkRoom(maxTokens, ctxLeft)
	if !known {
		return n, has
	}
	if room <= 0 {
		return 0, false
	}
	if !has || n > room {
		n = room
	}
	return n, true
}

// phaseThinkBudget is the budget for a phase outside a step (thinkPlan or
// thinkBetween) raised bump rungs (doubled per rung), against a request of
// maxTokens with ctxLeft of the window left, clamped like a step's.
// ok=false: none (set to 0, or no room).
func phaseThinkBudget(phase string, bump, maxTokens, ctxLeft int) (int, bool) {
	n := thinkBudgets()[phase]
	if n <= 0 {
		return 0, false
	}
	for i := 0; i < bump && n < 1<<20; i++ {
		n *= 2
	}
	room, known := thinkRoom(maxTokens, ctxLeft)
	if !known {
		return n, true
	}
	if room <= 0 {
		return 0, false
	}
	return min(n, room), true
}

// roundOpts is the main role's options for the next request, in order: the
// window's caps (applyGeneration), the effort (sessionOpts: /effort or the
// lean step's, clamped to the model), then the thinking budget
// (stepBudgetOpts), which the request event reports. gen, ok are
// applyGeneration's.
func (h *Harness) roundOpts(opts *llm.ChatOpts, window, promptTokens int) (gen int, ok bool) {
	gen, ok = applyGeneration(opts, window, promptTokens, h.outputLimit())
	h.sessionOpts(opts, RoleMain)
	n, phase := h.stepBudgetOpts(opts, max(window-promptTokens, 0))
	h.sentBudget.Store(int64(n))
	h.sentPhase.Store(phase)
	return gen, ok
}

// stepBudgetOpts sets opts' thinking budget for this request, after the
// window budget (applyGeneration) and the effort (sessionOpts). Returns the
// budget sent (0 none) and its phase (thinkStep, thinkPlan, thinkBetween; ""
// when none, or the window's own).
//
//   - A lean step doing (this harness's own, leanStep) with an effort word
//     and no /effort of the person's: the step's budget.
//   - Lean, no step doing, no /effort of the person's: the plan or between
//     budget (leanPhase), unless set to 0.
//   - Lean, a step of this harness's doing with no effort word, no
//     /effort of the person's: plan's budget raised by the step's step-up
//     (leanUnwordedStep).
//   - Otherwise the request is as before, but for the openai dialect: there
//     agentkit before v0.45 dropped any budget, and since then sends it, so
//     the window budget applyGeneration put there is taken off — the
//     endpoint's own default stays in force, as it was.
func (h *Harness) stepBudgetOpts(opts *llm.ChatOpts, ctxLeft int) (int, string) {
	if opts == nil {
		return 0, ""
	}
	if word, bump, ok := h.leanBudgetWord(); ok {
		if n, ok := stepThinkBudget(word, bump, opts.MaxTokens, ctxLeft); ok {
			opts.ReasoningBudgetTokens = &n
			opts.ReasoningBudgetMessage = llm.DefaultBudgetMessage
			return n, thinkStep
		}
	} else if phase := h.leanPhase(); phase != "" {
		if n, ok := phaseThinkBudget(phase, h.leanPhaseBump(), opts.MaxTokens, ctxLeft); ok {
			opts.ReasoningBudgetTokens = &n
			opts.ReasoningBudgetMessage = llm.DefaultBudgetMessage
			return n, phase
		}
	} else if bump, ok := h.leanUnwordedStep(); ok {
		if n, ok := phaseThinkBudget(thinkPlan, bump, opts.MaxTokens, ctxLeft); ok {
			opts.ReasoningBudgetTokens = &n
			opts.ReasoningBudgetMessage = llm.DefaultBudgetMessage
			return n, thinkStep
		}
	}
	if namedDialect(h.client) == llm.DialectOpenAI {
		opts.ReasoningBudgetTokens, opts.ReasoningBudgetMessage = nil, ""
	}
	if opts.ReasoningBudgetTokens != nil && *opts.ReasoningBudgetTokens > 0 {
		return *opts.ReasoningBudgetTokens, ""
	}
	return 0, ""
}

// leanPhase is the phase of a lean request outside a step: thinkPlan while
// no step has been started, thinkBetween once one has (done, blocked or
// dropped, or doing in another agent's name); "" when lean is off, the
// person set /effort, or a step of this harness is doing (leanBudgetWord).
func (h *Harness) leanPhase() string {
	if h.effortHere.Load() {
		return ""
	}
	if id, _ := h.leanStep(); id != "" {
		return ""
	}
	for _, n := range h.leanPlanNow().Nodes {
		if n.Status != taskgraph.Todo {
			return thinkBetween
		}
	}
	return thinkPlan
}

// leanUnwordedStep reports a step of this harness's doing with no effort
// word a budget is set for — the model's own steps and the current-ask
// step carry none, a child's decimal is not a word — and its step-up
// rungs. Such a step is budgeted as planning is (plan's number, doubled per
// rung, at most the reserve). It went out with no budget, on the reading
// that the endpoint caps it (corrallm injected at most 8192); basalt
// injects none, and in the v8 held-out run (2026-12-07) these 610 of 2539
// requests thought up to the 32768 output cap: 37 of the 48 requests over
// 8k tokens, and every one cut at the cap with no answer.
func (h *Harness) leanUnwordedStep() (bump int, ok bool) {
	if h.effortHere.Load() {
		return 0, false
	}
	id, eff := h.leanStep()
	if id == "" || slices.Contains(thinkWords, eff) {
		return 0, false
	}
	h.lean.mu.Lock()
	if id == h.lean.bumpStep {
		bump = h.lean.bump
	}
	h.lean.mu.Unlock()
	return bump, true
}

// leanPhaseBump is the step-up's rungs outside a step (leaneffort.go: the
// count is kept for the step id "", no step).
func (h *Harness) leanPhaseBump() int {
	h.lean.mu.Lock()
	defer h.lean.mu.Unlock()
	if h.lean.bumpStep != "" {
		return 0
	}
	return h.lean.bump
}

// leanBudgetWord is the step word this request's budget is for, and the
// step-up's rungs: lean on, no /effort of the person's in this session, a
// step of this harness's that is doing with an effort word.
func (h *Harness) leanBudgetWord() (word string, bump int, ok bool) {
	if h.effortHere.Load() {
		return "", 0, false
	}
	id, eff := h.leanStep()
	if id == "" || !slices.Contains(thinkWords, eff) {
		return "", 0, false
	}
	h.lean.mu.Lock()
	if id == h.lean.bumpStep {
		bump = h.lean.bump
	}
	h.lean.mu.Unlock()
	return eff, bump, true
}

// dialects is the reasoning dialect each client was named (SetReasoningDialect).
var dialects sync.Map // *llm.Client → string

// SetReasoningDialect names c's reasoning dialect ("" detects it) and
// remembers it, so the harness can tell what reaches the wire.
func SetReasoningDialect(c *llm.Client, d string) {
	c.SetReasoningDialect(d)
	dialects.Store(c, d)
}

// namedDialect is the dialect r's client was named; "" detected or unknown.
// The openai dialect is only ever named, never detected.
func namedDialect(r agent.LLMRunner) string {
	c, ok := untee(r).(*llm.Client)
	if !ok {
		return ""
	}
	d, _ := dialects.Load(c)
	s, _ := d.(string)
	return s
}
