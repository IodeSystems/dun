package harness

import (
	"context"
	"log"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// nearloop.go — the model making near-copies of one call, each returning
// what the last one did (docs/nudges.md "near-loop").
//
// loopguard.go catches byte-identical calls back to back and nothing else,
// on purpose (see its header). The loop that shape misses, measured
// (polyglot-c-py, lean, Qwen4-35B-A3B, 2026-12-05): 160 rounds, 12 minutes,
// to the task's timeout, of
//
//	cd /tmp/polytest && printf '#if 0\ny = 2\n#endif\ny = 3\n' > d213.c && gcc -E d213.c …
//	cd /tmp/polytest && cat > pgAX.c <<'EOF' … gcc -E pgAX.c … python3 pgAX.c …
//
// a new file name each round (d146.c, d147.c…; pgA.c … pgAZ.c), the same
// test, alternating two variants, and the same output back every time; replies
// of exactly 187 and 189 tokens, no thinking. The model was stuck on a bug it
// never reasoned about. The byte-identical guard never saw two equal calls;
// agentkit's tool detector keys on exact arguments too.
//
// THE RULE. A call is a repeat when one of the previous nearLoopWindow calls
// was the same tool with arguments at least similarity alike AND a result at
// least similarity alike (Jaccard over token sets; nearSim). Both, because a
// near-copy that got a DIFFERENT answer is progress: a poll whose output
// moves, a sweep over flags whose scores change. Digits in the arguments are
// one token ("d146.c" and "d147.c" are alike); in the results they are not,
// so a number that changed is a result that changed. A result with too little
// in it to compare (a write's "done", under nearLoopMinTokens distinct tokens)
// counts only when the arguments are nearly byte-alike (nearLoopTinyArgs): a
// file rewritten seven times with different code and "done" back each time is
// someone editing (corewars, the stale build), not a loop.
//
// Calibrated on every dun.jsonl in examples/harbor/jobs (458 trials,
// 2026-12-05) at window 4, similarity 0.8, calls 6: it fires on three runs,
// each a real loop (this one; cobol-modernization: the same cobc build with a
// flag changed, the same error ten times; mailman: postconf | grep with an
// echo marker changed, nine times), and on nothing else. At calls 5 it also
// fired on the corewars edit run above, before nearLoopTinyArgs.
//
// WHAT IT DOES. Not a refusal at first: a near-copy may be the one that
// differs. At calls repeats in a row the result carries nearLoopNote: stop
// making variants, reason about why the output is what it is, then one
// different experiment or a different approach. Replayed on this trial's
// context (one request to the endpoint), the model answered the note with
// "I'm stuck in a loop testing the same file. Let me break out and think
// clearly." and a different experiment; without it, pgBA.c. At twice calls:
// the note again, firmer, and the effort steps up one rung (leanForceStepUp).
// At three times: a near-copy is not run (nearLoopRefusal) until a call that
// is not one arrives.
//
// Poll loops: a byte-identical poll is loopguard's business. A near-copy
// poll whose output moves is never a repeat. One whose output does not move
// for calls rounds is told once, and that is the point of the note.

const (
	// nearLoopWindow is how many earlier calls a call is compared with: 4
	// sees a loop that alternates two or three variants.
	nearLoopWindow = 4
	// defaultNearLoopCalls is the run of repeats that gives the note.
	defaultNearLoopCalls = 6
	// defaultNearLoopSimilarity is the likeness, in percent, of the
	// arguments and of the results.
	defaultNearLoopSimilarity = 80
	// nearLoopMinTokens is the distinct tokens a result needs to be compared
	// at the similarity; under it the arguments must be nearLoopTinyArgs alike.
	nearLoopMinTokens = 8
	nearLoopTinyArgs  = 0.95
	// nearLoopScan bounds the text tokenized per call: its head and its tail.
	nearLoopScan = 8000
)

// nearCall is one call that ran, as the detector keeps it.
type nearCall struct {
	tool      string
	args, res map[string]struct{}
}

// nearLoop is a harness's recent calls and its run of repeats.
type nearLoop struct {
	mu     sync.Mutex
	recent []nearCall // the last nearLoopWindow calls that ran, oldest first
	run    int        // repeats in a row, counting the last call
}

// nearTokens is s's token set: runs of letters (and _), runs of digits, and
// single other non-space runes. maskDigits makes every run of digits one
// token. Long text is read at its head and tail only.
func nearTokens(s string, maskDigits bool) map[string]struct{} {
	if len(s) > 2*nearLoopScan {
		s = s[:nearLoopScan] + " " + s[len(s)-nearLoopScan:]
	}
	out := map[string]struct{}{}
	rs := []rune(s)
	for i := 0; i < len(rs); {
		r := rs[i]
		j := i + 1
		switch {
		case unicode.IsSpace(r):
			i = j
			continue
		case unicode.IsLetter(r) || r == '_':
			for j < len(rs) && (unicode.IsLetter(rs[j]) || rs[j] == '_') {
				j++
			}
		case unicode.IsDigit(r):
			for j < len(rs) && unicode.IsDigit(rs[j]) {
				j++
			}
			if maskDigits {
				out["0"] = struct{}{}
				i = j
				continue
			}
		}
		out[string(rs[i:j])] = struct{}{}
		i = j
	}
	return out
}

// nearSim is the Jaccard index of two token sets; two empty sets are alike.
func nearSim(a, b map[string]struct{}) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	small, big := a, b
	if len(small) > len(big) {
		small, big = big, small
	}
	both := 0
	for t := range small {
		if _, ok := big[t]; ok {
			both++
		}
	}
	return float64(both) / float64(len(a)+len(b)-both)
}

// observe records a call that ran and returns the run of repeats it is in
// (0: not a repeat).
func (n *nearLoop) observe(tool, args, result string, sim float64) int {
	c := nearCall{tool: tool, args: nearTokens(args, true), res: nearTokens(result, false)}
	n.mu.Lock()
	defer n.mu.Unlock()
	argsAt := sim
	if len(c.res) < nearLoopMinTokens {
		argsAt = max(sim, nearLoopTinyArgs)
	}
	repeat := false
	for _, p := range n.recent {
		if p.tool == tool && nearSim(c.args, p.args) >= argsAt && nearSim(c.res, p.res) >= sim {
			repeat = true
			break
		}
	}
	if repeat {
		n.run++
	} else {
		n.run = 0
	}
	n.recent = append(n.recent, c)
	if len(n.recent) > nearLoopWindow {
		n.recent = n.recent[len(n.recent)-nearLoopWindow:]
	}
	return n.run
}

// copies reports whether a call not yet run is a near-copy of one of the
// recent calls (its arguments; there is no result yet), while the run is
// at least atRun.
func (n *nearLoop) copies(tool, args string, sim float64, atRun int) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.run < atRun {
		return false
	}
	a := nearTokens(args, true)
	for _, p := range n.recent {
		if p.tool == tool && nearSim(a, p.args) >= sim {
			return true
		}
	}
	return false
}

// reset forgets the calls: a new turn starts its own count.
func (n *nearLoop) reset() {
	n.mu.Lock()
	n.recent, n.run = nil, 0
	n.mu.Unlock()
}

// nearLoopCalls is the run that gives the note, 0 when the nudge is off.
func (h *Harness) nearLoopCalls() (calls int, sim float64) {
	st := h.nudgeAt(nudgeNearLoop)
	if !st.On {
		return 0, 0
	}
	pct := st.Knob("similarity")
	if pct <= 0 || pct > 100 {
		pct = defaultNearLoopSimilarity
	}
	return st.Knob("calls"), float64(pct) / 100
}

// withNearLoop watches the calls that run for near-copies and speaks at a
// run of calls, 2×calls and from 3×calls refuses near-copies (the header).
// Inside withLoopGuard: a byte-identical refusal is not a call that ran.
func withNearLoop(inner agent.ToolDispatcher, h *Harness) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		calls, sim := h.nearLoopCalls()
		if calls <= 0 || byHand(ctx) {
			return inner(ctx, tc)
		}
		name, args := tc.Function.Name, tc.Function.Arguments
		if h.near.copies(name, args, sim, 3*calls) {
			h.fired(nudgeNearLoop)
			return llm.TextResult(h.liftQueued(nearLoopRefusal(calls))), nil
		}
		out, err := inner(ctx, tc)
		if err != nil {
			return out, err
		}
		run := h.near.observe(name, args, out.Text, sim)
		var note string
		switch run {
		case calls:
			note = nearLoopNote(run)
		case 2 * calls:
			note = nearLoopNote(run) + " " + nearLoopFirmer
			h.leanForceStepUp()
		default:
			return out, err
		}
		log.Printf("dun: near-loop — %d near-copies of a %q call in a row, each with the same result", run, name)
		h.fired(nudgeNearLoop)
		out.Text += "\n\n" + note
		h.toolCur.appendShown(tc.ID, "\n\n"+note)
		return out, err
	}
}

// nearLoopNote is what the model reads after a run of near-copies. It asks
// for reasoning first: the loop it answers is a model trying variants instead
// of thinking about why the output is what it is.
func nearLoopNote(run int) string {
	return "[loop] Your last " + strconv.Itoa(run) + " calls were near-copies of one another " +
		"(the same command with a name or a line changed) and each got the same output back. " +
		"Another variant will not tell you anything new. Stop making variants. Before your next call, " +
		"think it through: what you expected, what you actually got, and what cause would explain " +
		"the difference. Then test that cause with one different experiment, or change approach. " +
		"If the task is already done, check it once and finish."
}

// nearLoopFirmer is added the second time.
const nearLoopFirmer = "This is the second time. Near-copies of these calls will soon not be run."

// nearLoopRefusal stands in for a near-copy that was not run. Like
// loopRefusal it holds no count, so it reads the same each time.
func nearLoopRefusal(calls int) string {
	var b strings.Builder
	b.WriteString("ERROR: this call was NOT run. It is a near-copy of your recent calls, and the last ")
	b.WriteString(strconv.Itoa(3 * calls))
	b.WriteString(" of those all returned the same output. ")
	b.WriteString("Write out your reasoning first: what you expected, what you got, and why they differ. " +
		"Then make a call that tests something different, take another approach, " +
		"or finish and say what is blocking you. Near-copies will keep being refused.")
	return b.String()
}
