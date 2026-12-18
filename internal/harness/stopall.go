package harness

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Stop all (Carl 2026-12-17: "Stop should have two layers: when you stop
// a session or a subagent in desk, offer to just stop the agent, or all
// downstream tasks"; docs/dun-acp.md "Stop all"). Stop alone is an
// interrupt: the turn ends, a running command is handed off as a
// background job, the sub-agents go on. StopAll ends everything the
// session runs, in this order:
//
//  1. the session's turn (Interrupt), so the model starts nothing new;
//  2. its sub-agents, each the same way, children first: a sub-agent's
//     own sub-agents, then its turn, its commands and its calls. A
//     sub-agent is stopped by the person (StopStopped) and keeps its
//     harness: a message to it later goes on in its conversation;
//  3. its commands: every job still running, the ones the interrupt just
//     handed off and those still in their grace, each process group
//     killed and waited for (killAndWait);
//  4. its tool calls still running (EndCall): an MCP call, a question.
//
// What it ends says so as it always does (a killed job's notice, a
// stopped sub-agent's report), but as asides (stopQuiet): they ride the
// next turn and start none, so nothing runs again behind the stop. A
// running sub-agent is waited for, at most stopSettleWait, so its report
// is one of them.
//
// Idempotent: what has ended already is not listed again, and nothing
// running is an empty result.

// stopSettleWait bounds the wait for a stopped sub-agent's run to settle.
var stopSettleWait = 10 * time.Second

// stopAllReason is a call's result when Stop all ended it.
const stopAllReason = "stopped with everything it started (Stop all)"

// StopAllResult is what StopAll ended. Agents are "#N <its task>"; Jobs
// one line per command; Calls the tool names of the calls ended; Failed
// what did not end, each with why.
type StopAllResult struct {
	Turn   bool     `json:"turn,omitempty"`
	Agents []string `json:"agents,omitempty"`
	Jobs   []string `json:"jobs,omitempty"`
	Calls  []string `json:"calls,omitempty"`
	Failed []string `json:"failed,omitempty"`
}

// add puts a sub-agent's result into r: its commands and calls count as
// the session's, its sub-agents and failures are named as its.
func (r *StopAllResult) add(num int, c StopAllResult) {
	r.Jobs = append(r.Jobs, c.Jobs...)
	r.Calls = append(r.Calls, c.Calls...)
	r.Agents = append(r.Agents, c.Agents...)
	for _, f := range c.Failed {
		r.Failed = append(r.Failed, fmt.Sprintf("agent #%d: %s", num, f))
	}
}

// StopAll stops the session's turn and ends everything downstream of it
// (above). It waits for the commands it kills, at most jobKillWait each.
func (h *Harness) StopAll() StopAllResult {
	var r StopAllResult
	h.stopQuiet.Add(1)
	defer h.stopQuiet.Add(-1)
	calls := h.liveCalls.snapshot()
	r.Turn = h.Interrupt("")
	for _, sa := range h.agentList() {
		c, ran := h.stopAgentAll(sa)
		if !ran {
			continue
		}
		r.add(sa.num, c) // its own sub-agents first: they were stopped first
		r.Agents = append(r.Agents, fmt.Sprintf("#%d %s", sa.num, oneLine(sa.prompt, 80)))
	}
	killed, stuck := h.killJobsAll()
	r.Jobs, r.Failed = append(r.Jobs, killed...), append(r.Failed, stuck...)
	for _, c := range calls {
		if h.EndCall(c.id, stopAllReason) == nil && c.name != "exec" {
			r.Calls = append(r.Calls, c.name) // a command's call is its job, above
		}
	}
	return r
}

// AgentStopAll is StopAll for sub-agent n alone (its session's Stop all):
// false when there is no such sub-agent.
func (h *Harness) AgentStopAll(n int) (StopAllResult, bool) {
	sa := h.agentByID(n)
	if sa == nil {
		return StopAllResult{}, false
	}
	c, _ := h.stopAgentAll(sa)
	return c, true
}

// stopAgentAll stops sub-agent sa and what it runs; ran is whether
// anything was (its turn, a command, a call).
func (h *Harness) stopAgentAll(sa *subAgent) (StopAllResult, bool) {
	ch := sa.harness()
	if ch == nil {
		return StopAllResult{}, false
	}
	sa.mu.Lock()
	running := sa.state == agentRunning && sa.stopWhy == "" // not one stopped already, still settling
	if running {
		sa.stopWhy = StopStopped
	}
	sa.mu.Unlock()
	h.stopQuiet.Add(1) // its report comes to h (AgentStopAll runs outside StopAll)
	defer h.stopQuiet.Add(-1)
	c := ch.StopAll()
	if running {
		select { // its report, queued as an aside while stopQuiet holds
		case <-sa.waitCh():
		case <-time.After(stopSettleWait):
		}
	}
	return c, running || c.Turn || len(c.Jobs) > 0 || len(c.Calls) > 0 || len(c.Agents) > 0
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
