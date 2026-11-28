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
// per rung (low → medium → high). No step doing (planning, waiting on
// children, lean off): nothing changes — the request carries what it did
// before (see stepBudgetOpts).

// thinkAnswerRoom is the part of max_tokens a budget never takes: the answer
// gets what is left after the cut, and corrallm's owner advises
// max_tokens >= budget + 4096.
const thinkAnswerRoom = 4096

// thinkWords are the step words a budget is set for, in ladder order.
var thinkWords = []string{EffortLow, EffortMedium, EffortHigh}

// defaultThinkBudgets are the budgets for low and medium; high has none of
// its own (the whole reserve).
var defaultThinkBudgets = map[string]int{EffortLow: 2048, EffortMedium: 6144}

// thinkBudgets is DUN_THINK_BUDGET over the defaults. A word left out keeps
// its default; a bad entry is logged and ignored.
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
		if !ok || err != nil || n <= 0 || !slices.Contains(thinkWords, k) {
			log.Printf("dun: ignoring DUN_THINK_BUDGET entry %q (want low|medium|high=<tokens>)", part)
			continue
		}
		out[k] = n
	}
	return out
}

// stepThinkBudget is the budget for a step's word raised bump rungs, against
// a request of maxTokens: at most maxTokens-thinkAnswerRoom. maxTokens 0 (no
// window known, the response uncapped): a word's own number only, so high
// with no number of its own has none. ok=false: no budget.
func stepThinkBudget(word string, bump, maxTokens int) (int, bool) {
	i := slices.Index(thinkWords, word)
	if i < 0 {
		return 0, false
	}
	word = thinkWords[min(i+max(bump, 0), len(thinkWords)-1)]
	n, has := thinkBudgets()[word]
	if maxTokens <= 0 {
		return n, has
	}
	room := maxTokens - thinkAnswerRoom
	if room <= 0 {
		return 0, false
	}
	if !has || n > room {
		n = room
	}
	return n, true
}

// roundOpts is the main role's options for the next request, in order: the
// window's caps (applyGeneration), the effort (sessionOpts: /effort or the
// lean step's, clamped to the model), then the thinking budget
// (stepBudgetOpts), which the request event reports. gen, ok are
// applyGeneration's.
func (h *Harness) roundOpts(opts *llm.ChatOpts, window, promptTokens int) (gen int, ok bool) {
	gen, ok = applyGeneration(opts, window, promptTokens, h.outputLimit())
	h.sessionOpts(opts, RoleMain)
	h.sentBudget.Store(int64(h.stepBudgetOpts(opts)))
	return gen, ok
}

// stepBudgetOpts sets opts' thinking budget for this request, after the
// window budget (applyGeneration) and the effort (sessionOpts). Returns the
// budget sent (0 none).
//
//   - A lean step doing (this harness's own, leanStep) with an effort word
//     and no /effort of the person's: the step's budget.
//   - Otherwise the request is as before, but for the openai dialect: there
//     agentkit before v0.45 dropped any budget, and since then sends it, so
//     the window budget applyGeneration put there is taken off — the
//     endpoint's own default stays in force, as it was.
func (h *Harness) stepBudgetOpts(opts *llm.ChatOpts) int {
	if opts == nil {
		return 0
	}
	if word, bump, ok := h.leanBudgetWord(); ok {
		if n, ok := stepThinkBudget(word, bump, opts.MaxTokens); ok {
			opts.ReasoningBudgetTokens = &n
			opts.ReasoningBudgetMessage = llm.DefaultBudgetMessage
			return n
		}
	}
	if namedDialect(h.client) == llm.DialectOpenAI {
		opts.ReasoningBudgetTokens, opts.ReasoningBudgetMessage = nil, ""
	}
	if opts.ReasoningBudgetTokens != nil && *opts.ReasoningBudgetTokens > 0 {
		return *opts.ReasoningBudgetTokens
	}
	return 0
}

// leanBudgetWord is the step word this request's budget is for, and the
// step-up's rungs: lean on, no /effort of the person's in this session, a
// step of this harness's that is doing with an effort word.
func (h *Harness) leanBudgetWord() (word string, bump int, ok bool) {
	if !h.cfg.Lean || h.effortHere.Load() {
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
