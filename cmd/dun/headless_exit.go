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
// failed last turn (a 400, the budget cut, max rounds).
//
// Why a code of its own (i_1m92c4scr4r71hk0ags6cg, i_1m8cj3vaq7r446xt3ns8ax,
// 2026-12-07): a dead endpoint is a harness failure, not the model's, and
// harbor scored such trials 0.0 like a model outcome. The adapter
// (examples/harbor/dun_agent.py) fails the trial on this code alone.
const exitEndpoint = 3

// lastTurnEndpoint: the latest turn ended on the endpoint failing
// (emitTurnError); beginTurn clears it, with lastTurnFailed.
var lastTurnEndpoint atomic.Bool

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
