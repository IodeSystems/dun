package harness

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// Human-in-the-loop: `dunctl ask` (askctl.go). The turn PAUSES at that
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

// checkAsk is why an ask_user call is not fit to show, or "". One
// recommendation at most (Carl 2026-12-12, the desk's one choice list: the
// recommended row starts highlighted): exactly one for a single choice,
// none or one for multi. details line up with options.
func checkAsk(question string, options, details []string, multi bool, recommended []string) string {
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
			"and the one you recommend in `recommended` — ask again"
	}
	if len(details) > len(options) {
		return "ask_user has more `details` than options: one per option, in their order — ask again"
	}
	switch {
	case len(recommended) > 1:
		return "ask_user `recommended` names " + strconv.Itoa(len(recommended)) + " options: recommend one, " +
			"the one you would pick — ask again"
	case !multi && len(recommended) == 0:
		return "ask_user needs the one option you recommend in `recommended` — ask again"
	}
	for _, r := range recommended {
		if !slices.Contains(options, r) {
			return "ask_user `recommended` must name options exactly as written — ask again"
		}
	}
	return ""
}

// AskExtra is what a question carries beyond AskFunc's arguments, on its
// ctx (WithAskExtra): the engine puts it on the ask event.
type AskExtra struct {
	// Details line up with the options: each one's tradeoff, one line.
	Details []string
	// Skip: the person may skip; the answer is then ErrAskSkipped.
	Skip bool
}

type askExtraKey struct{}

// WithAskExtra is ctx carrying x to the question asked under it.
func WithAskExtra(ctx context.Context, x AskExtra) context.Context {
	return context.WithValue(ctx, askExtraKey{}, x)
}

// AskExtraFrom is the extra the question asked under ctx carries.
func AskExtraFrom(ctx context.Context) AskExtra {
	x, _ := ctx.Value(askExtraKey{}).(AskExtra)
	return x
}

// ErrAskSkipped is Config.Ask's answer when the person skipped a question
// that takes a skip (AskExtra.Skip).
var ErrAskSkipped = errors.New("the person skipped the question")

// askSkippedTold is what the model is told for a skip, and for a question
// whose own timeout passed (after "no answer in 5m: ").
const askSkippedTold = "the person skipped: decide yourself and say what you decided"

// askOwnWords marks an answer that is none of the options: the person's
// own words, so the model never takes them for a pick.
const askOwnWords = "the person's own words (none of your options): "

// No questions in a round dun added (USER 2026-11-18; autoturn.go).

// askBlockHow is what to do with a question no one may be there to answer:
// the file tools' refusal (fileaccess.go) ends with it.
const askBlockHow = "Ask it on the plan step it is about (dunctl plan ask N \"<the question>\": the step waits on the user, the call does not) " +
	"and go on with what needs no answer. The user answers in their Asks, and the answer arrives as a message."

// autoRound reports whether the round running now is one dun added: after
// the turn-end check. The main agent only.
func (h *Harness) autoRound() bool {
	if h.isChild() {
		return false
	}
	return h.idle.wasChecked()
}
