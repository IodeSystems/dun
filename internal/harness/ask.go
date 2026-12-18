package harness

import (
	"context"
	"errors"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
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
const askMinOptions = plansvc.ChoiceMinOptions

// checkAsk is why an ask_user call is not fit to show, or "". One
// recommendation at most (Carl 2026-12-12, the desk's one choice list: the
// recommended row starts highlighted): exactly one for a single choice,
// none or one for multi. details line up with options. A plan ask checks
// its options the same way (plansvc.CheckChoice).
func checkAsk(question string, options, details []string, multi bool, recommended []string) string {
	return plansvc.CheckChoice(question, options, details, multi, recommended)
}

// AskExtra is what a question carries beyond AskFunc's arguments, on its
// ctx (WithAskExtra): the engine puts it on the ask event.
type AskExtra struct {
	// Details line up with the options: each one's tradeoff, one line.
	Details []string
	// Skip: the person may skip; the answer is then ErrAskSkipped.
	Skip bool
	// Brief is the question's briefing, and Owner who owns it (an ask
	// step's owner): the ask event carries them (docs/asks.md).
	Brief *proto.Brief
	Owner *proto.AskOwner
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

// AskReplied starts the answer of a question the person replied to in
// the chat (a message sent while the turn waited on it, Carl 2026-12-18):
// their words, not a pick, and not split into picks. The engine's ask
// (cmd/dun engineAsk) returns it; askUserRun passes it through as is.
const AskReplied = "the person replied in the chat: "

// No questions in a round dun added (USER 2026-11-18; autoturn.go).

// askBlockHow is what to do with a question no one may be there to answer:
// the file tools' refusal (fileaccess.go) ends with it.
const askBlockHow = "Ask it on the plan step it is about ([!] with blocked by: you and ask: <the question> on the step in $DUN_PLAN: the step waits on the user, your turn does not) " +
	"and go on with what needs no answer. The user answers in their Asks, and the answer arrives as a message."

// autoRound reports whether the round running now is one dun added: after
// the turn-end check. The main agent only.
func (h *Harness) autoRound() bool {
	if h.isChild() {
		return false
	}
	return h.idle.wasChecked()
}
