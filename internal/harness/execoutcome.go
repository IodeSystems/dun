package harness

import "context"

// execOutcomeKey carries an *execOutcome down the dispatch chain, so exec can
// say it failed without anyone parsing its text (ExecResult says why not).
type execOutcomeKey struct{}

type execOutcome struct {
	failed bool
	// verdict is how the command ended, for recap's stub (recapstub.go).
	verdict string
}

// markExecFailed records, for withLeanWatch, that exec failed or timed out.
func markExecFailed(ctx context.Context) {
	if o, ok := ctx.Value(execOutcomeKey{}).(*execOutcome); ok {
		o.failed = true
	}
}

// markExecVerdict records how exec ended; withLeanWatch files it by call id.
func markExecVerdict(ctx context.Context, verdict string) {
	if o, ok := ctx.Value(execOutcomeKey{}).(*execOutcome); ok {
		o.verdict = verdict
	}
}
