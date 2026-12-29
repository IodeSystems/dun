package harness

import (
	"sort"
	"strings"
	"sync"
)

// Stop all (Carl 2026-12-17: "Stop should have two layers: when you stop
// a session or a subagent in desk, offer to just stop the agent, or all
// downstream tasks"; docs/dun-acp.md "Stop all"). Stop alone is an
// interrupt: the turn ends, a running command is handed off as a
// background job, the sub-agents go on. StopAll ends everything the
// session runs, in this order:
//
//  1. the session's turn (Interrupt), so the model starts nothing new;
//  2. its commands: every job still running, the ones the interrupt just
//     handed off and those still in their grace, each process group
//     killed and waited for (killAndWait);
//  3. its tool calls still running (EndCall): an MCP call, a question.
//
// Its spawned children are sessions of their own: the gateway stops them
// (acpgw stopall.go). What it ends says so as it always does (a killed
// job's notice), but as asides (stopQuiet): they ride the next turn and
// start none, so nothing runs again behind the stop.
//
// Idempotent: what has ended already is not listed again, and nothing
// running is an empty result.

// stopAllReason is a call's result when Stop all ended it.
const stopAllReason = "stopped with everything it started (Stop all)"

// StopAllResult is what StopAll ended: Jobs one line per command; Calls
// the tool names of the calls ended; Failed what did not end, each with
// why. Agents, "#N <its task>", an older engine's in-process children,
// stays on the wire (rollback); this engine writes none.
type StopAllResult struct {
	Turn   bool     `json:"turn,omitempty"`
	Agents []string `json:"agents,omitempty"`
	Jobs   []string `json:"jobs,omitempty"`
	Calls  []string `json:"calls,omitempty"`
	Failed []string `json:"failed,omitempty"`
}

// StopAll stops the session's turn and ends everything downstream of it
// (above). It waits for the commands it kills, at most jobKillWait each.
func (h *Harness) StopAll() StopAllResult {
	var r StopAllResult
	h.stopQuiet.Add(1)
	defer h.stopQuiet.Add(-1)
	calls := h.liveCalls.snapshot()
	r.Turn = h.Interrupt("")
	killed, stuck := h.killJobsAll()
	r.Jobs, r.Failed = append(r.Jobs, killed...), append(r.Failed, stuck...)
	for _, c := range calls {
		if h.EndCall(c.id, stopAllReason) == nil && c.name != "exec" {
			r.Calls = append(r.Calls, c.name) // a command's call is its job, above
		}
	}
	return r
}

// killJobsAll kills every job still running and waits for each, as
// KillAllJobs does: the ones killed, and the ones that have not exited
// after the wait.
func (h *Harness) killJobsAll() (killed, failed []string) {
	live := h.liveJobs()
	out := make([]string, len(live))
	stuck := make([]bool, len(live))
	var wg sync.WaitGroup
	for i, j := range live {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = j.killAndWait("user")
			stuck[i] = strings.Contains(out[i], "has not exited yet")
		}()
	}
	wg.Wait()
	for i, line := range out {
		if stuck[i] {
			failed = append(failed, line)
			continue
		}
		if strings.Contains(line, "already finished") {
			continue // it ended on its own before the kill: not Stop all's
		}
		killed = append(killed, line)
	}
	return killed, failed
}

// runningCall is a running call as StopAll snapshots it.
type runningCall struct{ id, name string }

// snapshot is the calls running now, by id.
func (l *liveCalls) snapshot() []runningCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]runningCall, 0, len(l.m))
	for id, c := range l.m {
		out = append(out, runningCall{id, c.name})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].id < out[b].id })
	return out
}
