package main

import (
	"errors"
	"regexp"
	"sync/atomic"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
)

// exitEndpoint is the exit status of a --non-interactive run whose last turn
// ended because the model endpoint failed: refused or unreachable, a gateway
// status or 429 until the retry budget ran out, a spent key budget, or the
// endpoint refusing the key or the model (401, 403, 404). 1 is any other
// failed last turn (a 400 for a request dun built, max rounds, an unexpected
// error): dun itself broke. A last turn the --timeout cut is 0 (lastTurnCut).
//
// Why a code of its own (i_1m92c4scr4r71hk0ags6cg, i_1m8cj3vaq7r446xt3ns8ax,
// 2026-12-07): a dead endpoint is a harness failure, not the model's, and
// harbor scored such trials 0.0 like a model outcome. The adapter
// (examples/harbor/dun_agent.py) passes every nonzero status on, failing the
// trial; examples/harbor/run.sh stops the run on 3 alone (a dead endpoint
// ruins every later trial) and reports a 1 as a dun error (Carl 2026-12-07).
const exitEndpoint = 3

// lastTurnEndpoint: the latest turn ended on the endpoint failing
// (emitTurnError); beginTurn clears it, with lastTurnFailed.
var lastTurnEndpoint atomic.Bool

// lastTurnCut: the latest turn ended on its --timeout cut (budgetCut);
// beginTurn clears it, with lastTurnFailed.
var lastTurnCut atomic.Bool

// budgetCut reports whether a turn's error is the --timeout cut
// (harness.BudgetCut: the budget and its grace spent). A --non-interactive
// run whose last turn ended so exits 0: the run's own time limit ending it is
// the model's outcome, like a benchmark's timeout, not dun failing (Carl
// 2026-12-07: a timed-out trial is scored, a dun exit 1 is a dun error). The
// error event still says the turn was cut.
func budgetCut(err error) bool {
	var cut harness.BudgetCut
	return errors.As(err, &cut)
}

// runFailed reports whether a --non-interactive run exits nonzero: its last
// turn failed, and not on its --timeout cut.
func runFailed() bool { return lastTurnFailed.Load() && !lastTurnCut.Load() }

// headlessHalted reports whether a --non-interactive run's last turn failed,
// so that nothing but the script's next message starts another turn: not a
// background job's report, not a wake, not the drain after input closed.
// Each turn clears lastTurnFailed as it begins, so such a turn, even a no-op
// one with nothing new to read, made a run whose last real turn spent its
// 429 retries exit 0, not 3 (2026-12-08, write-compressor: five empty drain
// turns after the failure). No one is left to fix the failure, and the work
// would fail the same way again.
func headlessHalted(h *harness.Harness) bool { return h.NonInteractive() && lastTurnFailed.Load() }

// endpointFailed reports whether a turn's error is the model endpoint
// failing rather than anything the model or the request did.
func endpointFailed(err error) bool {
	if err == nil {
		return false
	}
	var spent *llm.BudgetSpentError
	return errors.As(err, &spent) || llm.TransientUpstream(err) || harness.NetworkDown(err) ||
		accessStatus.MatchString(err.Error())
}

// accessStatus is the endpoint refusing the key (401, 403) or not serving
// the model (404), as llm formats a status ("llm: status 401: …"). Nothing
// the model did causes these, so they are the endpoint's failure, not a
// score (Carl 2026-12-07; run.sh's preflight catches them before a run).
var accessStatus = regexp.MustCompile(`llm: status (401|403|404)\b`)

// failedRunExit is a --non-interactive run's exit status when its last turn
// failed, and what stderr says about it.
func failedRunExit() (int32, string) {
	if lastTurnEndpoint.Load() {
		return exitEndpoint, "dun: the run's last turn failed: the model endpoint failed, its retries spent (its error event says how)"
	}
	return 1, "dun: the run's last turn failed (its error event says why)"
}
