package harness

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/testwait"
)

// killedAt is when j's kill was asked.
func killedAt(j *bgJob) time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.started.Add(j.killAfter)
}

func endedAt(j *bgJob) time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.ended
}

// Stop all ends everything downstream, children first: a sub-agent's own
// sub-agent's command is gone before the sub-agent's is killed, and that
// one before the session's; every process group is gone; a running
// sub-agent is stopped by the person and keeps its harness; an idle one
// with nothing running is not named. A second Stop all ends nothing.
func TestStopAll_ChildrenFirst(t *testing.T) {
	parallel(t)
	parent := testHarness(t)
	child := testHarness(t)
	grand := testHarness(t)
	idle := testHarness(t)
	t.Cleanup(func() { parent.KillAllJobs("user"); child.KillAllJobs("user"); grand.KillAllJobs("user") })
	sa := &subAgent{num: 1, prompt: "build the parser", parent: parent, h: child, state: agentRunning}
	sg := &subAgent{num: 1, prompt: "read the grammar", parent: child, h: grand, state: agentRunning}
	si := &subAgent{num: 2, prompt: "done already", parent: parent, h: idle, state: agentIdle}
	parent.agents = map[int]*subAgent{1: sa, 2: si}
	child.agents = map[int]*subAgent{1: sg}

	dir := t.TempDir()
	pp, cp, gp := filepath.Join(dir, "p"), filepath.Join(dir, "c"), filepath.Join(dir, "g")
	pj := parent.newJobStarted(HostExec{Dir: dir}, treeCommand(pp))
	cj := child.newJobStarted(HostExec{Dir: dir}, treeCommand(cp))
	gj := grand.newJobStarted(HostExec{Dir: dir}, treeCommand(gp))
	pids := append(append(readPids(t, pp), readPids(t, cp)...), readPids(t, gp)...)

	r := parent.StopAll()
	waitGone(t, pids)
	if len(r.Agents) != 2 || r.Agents[0] != "#1 read the grammar" || r.Agents[1] != "#1 build the parser" {
		t.Errorf("agents %q: the sub-agent's sub-agent first, then the sub-agent; the idle one not named", r.Agents)
	}
	if len(r.Jobs) != 3 || len(r.Failed) != 0 {
		t.Errorf("jobs %q failed %q", r.Jobs, r.Failed)
	}
	if !endedAt(gj).Before(killedAt(cj)) || !endedAt(cj).Before(killedAt(pj)) {
		t.Errorf("not children first: grand ended %v, child killed %v ended %v, parent killed %v",
			endedAt(gj), killedAt(cj), endedAt(cj), killedAt(pj))
	}
	for _, j := range []*bgJob{pj, cj, gj} {
		if st := j.info().State; st != "killed" {
			t.Errorf("job %q: %s", j.command, st)
		}
	}
	// Each kill says so, as an aside: it rides the next turn, starts none.
	for _, h := range []*Harness{parent, child, grand} {
		if n := h.Pending(); n != 0 {
			t.Errorf("%d notices would start a turn behind Stop all", n)
		}
		h.noteMu.Lock()
		said := len(h.queue) == 1 && h.queue[0].kind == queuedAside && strings.Contains(h.queue[0].text, "killed by the user")
		h.noteMu.Unlock()
		if !said {
			t.Errorf("the kill's notice is not an aside: %+v", h.queue)
		}
	}
	select {
	case <-parent.wake:
		t.Error("Stop all's kills woke the driver")
	default:
	}
	if sa.stopWhy != StopStopped || sa.harness() == nil {
		t.Errorf("the sub-agent: stop %q, harness kept %v", sa.stopWhy, sa.harness() != nil)
	}
	if again := parent.StopAll(); again.Turn || len(again.Agents)+len(again.Jobs)+len(again.Calls)+len(again.Failed) > 0 {
		t.Errorf("a second Stop all: %+v", again)
	}
}

// AgentStopAll is one sub-agent's: its command is killed, the session's
// is not.
func TestStopAll_OneAgent(t *testing.T) {
	parallel(t)
	parent := testHarness(t)
	child := testHarness(t)
	t.Cleanup(func() { parent.KillAllJobs("user"); child.KillAllJobs("user") })
	parent.agents = map[int]*subAgent{4: {num: 4, prompt: "lint", parent: parent, h: child, state: agentRunning}}
	dir := t.TempDir()
	pj := parent.newJobStarted(HostExec{Dir: dir}, "sleep 30")
	cp := filepath.Join(dir, "c")
	child.newJobStarted(HostExec{Dir: dir}, treeCommand(cp))
	pids := readPids(t, cp)
	r, ok := parent.AgentStopAll(4)
	if !ok || len(r.Jobs) != 1 {
		t.Fatalf("ok %v %+v", ok, r)
	}
	waitGone(t, pids)
	if pj.info().State != "running" {
		t.Error("the session's own command was killed with its sub-agent's")
	}
	if _, ok := parent.AgentStopAll(9); ok {
		t.Error("no sub-agent #9: ok")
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
	testwait.Until(t, "the exec to start", 5*time.Second, func() bool { return len(h.liveJobs()) == 1 })
	j := h.liveJobs()[0]
	testwait.Until(t, "the command's process group", 5*time.Second, func() bool { return isClosed(j.pgidCh) })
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
