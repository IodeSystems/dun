package acpgw

// A loop's gate (docs/dun-acp.md "Loops"; Carl 2026-12-12, after dun's own
// `dunctl loop gate` and `/loop --gate`): a bash command run in the
// session's folder before each firing, which fires only when it exits 0.
//
// The gateway runs a gate on the model's word, outside the agent's own
// permission prompts, so a gate is set or changed only once the person
// allows it: the session's desks get a session/request_permission the
// gateway asks of its own (Allow, Reject), with the command and the
// folder. With no desk on the session the question waits for one, and the
// tool says it waits on the person. Clearing a gate, or a loop with none,
// asks nothing.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/trigger"
	"github.com/iodesystems/dun/proto"
)

// metaGate marks the gateway's gate question: {command, cwd}.
const metaGate = "dunacp/gate"

var (
	// gateTimeout bounds a gate's run: past it the group is killed, and
	// the firing skipped.
	gateTimeout = 60 * time.Second
	// gateDeadline makes a gate's run context from its timeout; a test
	// swaps it to end the run on an event instead of the clock.
	gateDeadline = context.WithTimeout
	// gateOutMax caps the gate's output kept (for the debug log).
	gateOutMax = 4 << 10
	// cappedOut caps a done-when check's output (tasks.go).
	cappedOut = 1 << 20
	// gateAskWait is how long dun_loop waits for the person's answer when
	// a desk shows the question; past it the tool says it still waits.
	gateAskWait = 5 * time.Minute
	// loopDebug logs a gate's skips (DUN_ACP_DEBUG).
	loopDebug = os.Getenv("DUN_ACP_DEBUG") != ""
)

// runGate runs gate with bash in cwd (trigger.Shell: its own process
// group, killed past timeout and once it exits), and answers its run: the
// exit code (-1: it did not start, or ran past timeout and its group was
// killed) and the start of its output.
func runGate(cwd, gate string, timeout time.Duration) proto.GateRun {
	ctx, cancel := gateDeadline(context.Background(), timeout)
	defer cancel()
	r := trigger.Shell(ctx, cwd, gate, trigger.ShellOpts{Max: gateOutMax, Prep: func(c *exec.Cmd) { dieWithParent(c.SysProcAttr) }})
	run := proto.GateRun{At: time.Now(), Exit: r.Code, First: gateFirst(r.Output)}
	switch {
	case r.Killed:
		run.Exit, run.TimedOut, run.First = -1, true, "timed out after "+timeout.String()
	case r.Err != "":
		run.Exit, run.First = -1, r.Err
	}
	if loopDebug && !run.Passed() {
		log.Printf("dun-acp: gate %q in %s: exit %d: %s", gate, cwd, run.Exit, r.Output)
	}
	return run
}

// gateFirst is s's first line, clipped.
func gateFirst(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// askPerson asks session sid's desks a question of the gateway's own, as
// an agent's session/request_permission; answer gets the outcome (true:
// allowed) on its own goroutine, whenever a desk answers. It reports
// whether a desk has the question now.
func (a *Agent) askPerson(sid string, toolCall map[string]any, meta map[string]any, answer func(allowed bool)) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := a.gid()
	m := notification("session/request_permission", map[string]any{"sessionId": sid, "toolCall": toolCall,
		"options": []any{
			map[string]any{"optionId": "reject", "name": "Reject", "kind": "reject_once"},
			map[string]any{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
		}, "_meta": meta}).withID(id)
	r := &inReq{sid: sid, m: m, at: time.Now(), answer: func(m msg) {
		var res struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		_ = json.Unmarshal(m.get("result"), &res)
		answer(res.Outcome.Outcome == "selected" && res.Outcome.OptionID == "allow")
	}}
	a.in[idKey(id)] = r
	a.ask(r) // forms.go: a desk that attaches later gets it (reattach)
	return len(r.sentTo) > 0
}

// askGate asks the person to allow gate in cwd for session sid's loop;
// apply runs if they do. It waits for the answer while a desk shows the
// question (up to gateAskWait), and answers what to tell the agent.
func (s *Server) askGate(ctx context.Context, a *Agent, sid, cwd, gate, loop string, apply func()) any {
	decided := make(chan bool, 1)
	shown := a.askPerson(sid, map[string]any{
		"toolCallId": "dunacp-gate-" + newConnID(),
		"title":      "Allow this loop's gate? dun-acp runs it in " + cwd + " before each firing",
		"kind":       "execute",
		"rawInput":   map[string]any{"command": gate, "cwd": cwd},
		"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text",
			"text": fmt.Sprintf("The session asks to %s. Before each firing, dun-acp runs this command with bash in %s, outside the agent's own permission prompts; the loop fires only when it exits 0.", loop, cwd)}}},
	}, map[string]any{metaGate: map[string]string{"command": gate, "cwd": cwd}}, func(ok bool) {
		if ok {
			apply()
		}
		decided <- ok
	})
	waits := fmt.Sprintf("waiting on the person to allow the gate `%s` (in %s); nothing changes until they do", gate, cwd)
	if !shown {
		return toolText(waits + ": no desk shows this session now, and the question waits for one")
	}
	t := time.NewTimer(gateAskWait)
	defer t.Stop()
	select {
	case ok := <-decided:
		if !ok {
			return toolErr("the person rejected the gate `" + gate + "`; nothing changed")
		}
		return nil
	case <-t.C:
		return toolText(waits)
	case <-ctx.Done():
		return toolText(waits)
	}
}

// gatedLoop is dun_loop with a gate: the loop starts once it is allowed.
func (s *Server) gatedLoop(ctx context.Context, a *Agent, e *loopEntry, gate string) any {
	cwd := s.sessionCwd(mcpBinding{agent: e.Agent, sid: e.SID})
	if cwd == "" {
		return toolErr("this session has no folder to run a gate in")
	}
	e.Gate, e.Cwd = gate, cwd
	if r := s.askGate(ctx, a, e.SID, cwd, gate, fmt.Sprintf("loop every %s: %s", e.Every, e.Prompt), func() { s.loops.install(e) }); r != nil {
		return r
	}
	return toolText(fmt.Sprintf("allowed: looping every %s, if `%s` exits 0", e.Every, gate))
}

// loopGate is dun_loop_gate: a new gate once allowed; "" clears it at once.
func (s *Server) loopGate(ctx context.Context, a *Agent, sid, gate string) any {
	in := s.loops.info(a.Name, sid)
	if in == nil {
		return toolErr("this session has no loop (dun_loop starts one)")
	}
	if gate == "" {
		s.loops.setGate(a.Name, sid, "", "")
		return toolText("gate cleared: the loop fires every " + in.Every)
	}
	cwd := s.sessionCwd(mcpBinding{agent: a.Name, sid: sid})
	if cwd == "" {
		return toolErr("this session has no folder to run a gate in")
	}
	if r := s.askGate(ctx, a, sid, cwd, gate, fmt.Sprintf("gate its loop (every %s: %s)", in.Every, in.Prompt), func() { s.loops.setGate(a.Name, sid, gate, cwd) }); r != nil {
		return r
	}
	return toolText(fmt.Sprintf("allowed: the loop fires only when `%s` exits 0", gate))
}
