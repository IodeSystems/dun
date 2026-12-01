package harness

import (
	"context"
	"slices"
	"strings"
)

// Human-in-the-loop: `dunctl ask` (leanask.go). The turn PAUSES at that
// call until the answer comes back (over the --engine `ask` event → a UI
// picker → an `answer` event, or a terminal prompt), and the answer becomes
// the call's result so the turn continues.

// AskFunc presents a question and its choices to the user and returns their
// answer. It blocks until answered or ctx is done. multi = the user may pick
// several options (the answer is their joined selection). noCustom = the
// answer must be one of the options (no free text). recommended is what the
// model recommends: exactly one option, or for multi any number of them
// (the ones to check).
type AskFunc func(ctx context.Context, question string, options []string, multi bool, noCustom bool, recommended []string) (string, error)

// askMinOptions: a question with fewer choices pushes all the work onto the
// user. USER 2026-10-21: an ask with no options or recommendation is invalid.
const askMinOptions = 2

// checkAsk is why an ask_user call is not fit to show, or "".
func checkAsk(question string, options []string, multi bool, recommended []string) string {
	if strings.TrimSpace(question) == "" {
		return "ask_user requires a question"
	}
	n := 0
	for _, o := range options {
		if strings.TrimSpace(o) != "" {
			n++
		}
	}
	if n < askMinOptions {
		return "ask_user needs at least two concrete options (the user can still type their own answer) " +
			"and the one you recommend in `recommended` — ask again with them"
	}
	if !multi && len(recommended) != 1 {
		if len(recommended) > 1 {
			return "ask_user `recommended` names several options but `multi` is false — set `multi` " +
				"to true if the user may pick several, or recommend one — ask again"
		}
		return "ask_user needs the one option you recommend in `recommended` — ask again"
	}
	for _, r := range recommended {
		if !slices.Contains(options, r) {
			return "ask_user `recommended` must name options exactly as written — ask again"
		}
	}
	return ""
}

// No questions in a round dun added (USER 2026-11-18; autoturn.go).

// askBlockHow is what to do with a question no one may be there to answer:
// the file tools' refusal (fileaccess.go) ends with it.
const askBlockHow = "Block the plan step it is about with the question (dunctl plan block N --reason \"<the question>\") " +
	"and go on with what needs no answer. The user sees the question in the plan."

// autoRound reports whether the round running now is one dun added: after
// the turn-end check. The main agent only.
func (h *Harness) autoRound() bool {
	if h.isChild() {
		return false
	}
	return h.idle.wasChecked()
}
