package main

import (
	"errors"
	"regexp"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// exitEndpoint is the exit status of a --non-interactive run whose last turn
// ended because the model endpoint failed: refused or unreachable, a gateway
// status or 429 until the retry budget ran out, a spent key budget, or the
// endpoint refusing the key or the model (401, 403, 404). 1 is any other
// failed last turn (a 400 for a request dun built, max rounds, an unexpected
// error): dun itself broke. A last turn the --timeout cut is 0 (EndCut).
//
// Why a code of its own (i_1m92c4scr4r71hk0ags6cg, i_1m8cj3vaq7r446xt3ns8ax,
// 2026-12-07): a dead endpoint is a harness failure, not the model's, and
// harbor scored such trials 0.0 like a model outcome. The adapter
// (examples/harbor/dun_agent.py) passes every nonzero status on, failing the
// trial; examples/harbor/run.sh stops the run on 3 alone (a dead endpoint
// ruins every later trial) and reports a 1 as a dun error (Carl 2026-12-07).
const exitEndpoint = 3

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

// turnEnd is how a failed turn ended, for its error event (proto.Error
// End): the --timeout cut, the endpoint failing, or any other failure.
func turnEnd(err error) string {
	switch {
	case budgetCut(err):
		return proto.EndCut
	case endpointFailed(err):
		return proto.EndEndpoint
	}
	return proto.EndFailed
}

// exitStatus is a --non-interactive run's exit status from how its last
// turn ended (proto.Exit End), and what stderr says about a nonzero one.
// The --timeout cut is 0 (budgetCut).
func exitStatus(end string) (int, string) {
	switch end {
	case proto.EndEndpoint:
		return exitEndpoint, "dun: the run's last turn failed: the model endpoint failed, its retries spent (its error event says how)"
	case proto.EndFailed:
		return 1, "dun: the run's last turn failed (its error event says why)"
	}
	return 0, ""
}
