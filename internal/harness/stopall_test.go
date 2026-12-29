package harness

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/std/testwait"
)

// Stop all ends the session's commands: every process group is gone,
// each kill is an aside that starts no turn, and a second Stop all ends
// nothing. A spawned child is a session of its own: the gateway stops it
// (6e), not this engine.
func TestStopAll_EndsTheSessionsJobs(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	t.Cleanup(func() { h.KillAllJobs("user") })
	dir := t.TempDir()
	ap, bp := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	aj := h.newJobStarted(HostExec{Dir: dir}, treeCommand(ap))
	bj := h.newJobStarted(HostExec{Dir: dir}, treeCommand(bp))
	pids := append(readPids(t, ap), readPids(t, bp)...)

	r := h.StopAll()
	waitGone(t, pids)
	if len(r.Agents) != 0 || len(r.Jobs) != 2 || len(r.Failed) != 0 {
		t.Errorf("agents %q jobs %q failed %q", r.Agents, r.Jobs, r.Failed)
	}
	for _, j := range []*bgJob{aj, bj} {
		if st := j.info().State; st != "killed" {
			t.Errorf("job %q: %s", j.command, st)
		}
	}
	if n := h.Pending(); n != 0 {
		t.Errorf("%d notices would start a turn behind Stop all", n)
	}
	h.noteMu.Lock()
	asides := 0
	for _, q := range h.queue {
		if q.kind == queuedAside && strings.Contains(q.text, "killed by the user") {
			asides++
		}
	}
	h.noteMu.Unlock()
	if asides == 0 {
		t.Errorf("the kills' notices are not asides: %+v", h.queue)
	}
	select {
	case <-h.wake:
		t.Error("Stop all's kills woke the driver")
	default:
	}
	if again := h.StopAll(); again.Turn || len(again.Agents)+len(again.Jobs)+len(again.Calls)+len(again.Failed) > 0 {
		t.Errorf("a second Stop all: %+v", again)
	}
}

// The turn first: a command running in the turn is killed, not handed
// off as a job that runs on, and the turn ends interrupted.
func TestStopAll_TurnAndItsCommand(t *testing.T) {
	parallel(t)
	r := &scriptRunner{rounds: []roundFn{
		func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
			tc := &llm.ToolCall{ID: "c1", Type: "function"}
			tc.Function.Name, tc.Function.Arguments = "exec", `{"command":"sleep 30","timeout":60}`
			out <- llm.StreamChunk{ToolCall: tc}
			out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
		},
	}}
	dir := t.TempDir()
	be := &HostShell{Dir: dir}
	t.Cleanup(be.Close)
	h, err := Start(context.Background(), Config{
		Workspace: dir, Servers: []mcpserver.Server{}, Client: r, Exec: be,
		SessionFile: testSessionFile(t, dir),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	t.Cleanup(func() { h.KillAllJobs("user") })
	done := askAsync(h, "run the tests")
	testwait.Until(t, "the exec to start", 0, func() bool { return len(h.liveJobs()) == 1 })
	j := h.liveJobs()[0]
	testwait.Until(t, "the command's process group", 0, func() bool { return isClosed(j.pgidCh) })
	res := h.StopAll()
	if err := waitErr(t, done); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("err = %v", err)
	}
	if !res.Turn || len(res.Jobs) != 1 || !strings.Contains(res.Jobs[0], "sleep 30") {
		t.Errorf("result %+v", res)
	}
	if left := h.RunningJobs(); len(left) != 0 {
		t.Errorf("still running after Stop all: %+v", left)
	}
}
