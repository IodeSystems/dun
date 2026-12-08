package harness

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/heartbeat"
)

// shortChildJobPoll makes a child waiting on its jobs look at them often.
// shortChildJobPoll is a startParentOf option: a child waiting on its jobs
// looks at them every 50ms.
func shortChildJobPoll(c *Config) { c.Waits.ChildJobPoll = 50 * time.Millisecond }

func agentInfoState(h *Harness, id int) string {
	for _, a := range h.Agents() {
		if a.ID == id {
			return a.State
		}
	}
	return ""
}

// A child whose turn ended while its quiet job runs is waiting-job, not
// idle: polling the job does not settle it; the job's end does, with a turn.
func TestChildMon_QuietJobKeepsChildWaiting(t *testing.T) {
	parallel(t)
	child := &scriptRunner{rounds: []roundFn{
		callRound("exec1", "exec", `{"command":"sleep 3","timeout":1}`),
		textRound("started it"),
	}}
	h := startParentOf(t, child, shortChildJobPoll)
	sa := spawnKid(t, h, "run a job")
	leanWait(t, "waiting-job", func() bool { return agentInfoState(h, sa.num) == agentStateWaitingJob })
	for _, a := range h.Agents() {
		if a.ID == sa.num && a.WaitSince == 0 {
			t.Errorf("waiting-job with no wait_since: %+v", a)
		}
	}
	time.Sleep(500 * time.Millisecond) // ten polls
	if st, _, _, _ := sa.snapshot(); st != agentRunning {
		t.Fatalf("a quiet job settled the child: %s", st)
	}
	waitIdle(t, sa)
	sa.mu.Lock()
	ch := sa.h
	sa.mu.Unlock()
	if n := ch.BackgroundRunning(); n != 0 {
		t.Errorf("settled with %d jobs running", n)
	}
	if q := queuedText(h); strings.Contains(q, "looks hung") {
		t.Errorf("a job that ended was called hung:\n%s", q)
	}
}

// A job asleep on its stdin is hung: the child settles idle, and its report
// names the job. Stopping the child then kills the job, and says so.
func TestChildMon_HungJobSettlesAndStopKillsIt(t *testing.T) {
	parallel(t)
	if _, err := os.ReadFile("/proc/self/wchan"); err != nil {
		t.Skip("no /proc wchan here")
	}
	child := &scriptRunner{rounds: []roundFn{
		callRound("exec1", "exec", `{"command":"cat","timeout":1,"stdin":true}`),
		textRound("it reads its stdin"),
	}}
	h := startParentOf(t, child, shortChildJobPoll)
	sa := spawnKid(t, h, "run cat")
	waitIdle(t, sa)
	q := queuedText(h)
	if !strings.Contains(q, "job #1 `cat` is still running but looks hung: blocked reading its stdin") {
		t.Fatalf("the report does not name the hung job:\n%s", q)
	}
	sa.mu.Lock()
	ch := sa.h
	sa.mu.Unlock()
	j := ch.bgJobByID(1)
	out := sa.quit()
	if !strings.Contains(out, "Its background jobs were killed with it") || !strings.Contains(out, "`cat`") {
		t.Errorf("stop does not name the killed job: %q", out)
	}
	if info := j.info(); info.State == "running" {
		t.Errorf("the job outlived its child: %+v", info)
	}
}

// Stopping a child waiting on a running job kills the job.
func TestChildMon_StopKillsJobs(t *testing.T) {
	parallel(t)
	child := &scriptRunner{rounds: []roundFn{
		callRound("exec1", "exec", `{"command":"sleep 30","timeout":1}`),
		textRound("started it"),
	}}
	h := startParentOf(t, child, shortChildJobPoll)
	sa := spawnKid(t, h, "run a long job")
	leanWait(t, "waiting-job", func() bool { return agentInfoState(h, sa.num) == agentStateWaitingJob })
	sa.mu.Lock()
	j := sa.h.bgJobByID(1)
	sa.mu.Unlock()
	out := sa.quit()
	if !strings.Contains(out, "killed with it") || !strings.Contains(out, "sleep 30") {
		t.Errorf("stop: %q", out)
	}
	if info := j.info(); info.State != "killed" {
		t.Errorf("job after stop: %+v", info)
	}
}

// A lean child idle with its step still open is nudged once; idle again
// with the step open, the parent is woken once; nothing more after that.
func TestChildMon_IdleOpenNudgeThenParent(t *testing.T) {
	parallel(t)
	h, _ := leanHarness(t, func(c *Config) { c.Waits.IdleOpen = 150 * time.Millisecond })
	run := h.cfg.Client.(*scriptRunner)
	ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": "c", "effort": "low", "agent": "sub", "done_when": "x"})
	if _, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	sa := h.agentByID(1)
	const wake = "[agents] step 1: child 1 is idle, and the step is still open"
	leanWait(t, "the parent woken", func() bool { return strings.Contains(queuedText(h), wake) })
	time.Sleep(600 * time.Millisecond) // four more intervals: nothing more
	if n := strings.Count(queuedText(h), wake); n != 1 {
		t.Errorf("parent woken %d times, want 1", n)
	}
	if n := run.calls(); n != 2 {
		t.Errorf("child rounds %d, want 2 (its run and the one nudge)", n)
	}
	if got := llmText(run.lastSent()); strings.Count(got, "Your step 1 is still open") != 1 {
		t.Errorf("the nudge, once, in the child's conversation:\n%s", got)
	}
	// A tell from the parent ends the episode: the monitor may act again.
	sa.tell("more")
	leanWait(t, "the parent woken again", func() bool { return strings.Count(queuedText(h), wake) == 2 })
	if n := run.calls(); n != 4 {
		t.Errorf("child rounds %d, want 4 (the tell, then one nudge)", n)
	}
}

// A closed step is not the monitor's: no nudge, no wake.
func TestChildMon_ClosedStepNotNudged(t *testing.T) {
	parallel(t)
	h, _ := leanHarness(t, func(c *Config) { c.Waits.IdleOpen = 100 * time.Millisecond })
	run := h.cfg.Client.(*scriptRunner)
	ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": "c", "effort": "low", "agent": "sub", "done_when": "x"})
	if _, msg := ctlCall(t, h, h.lean.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	sa := h.agentByID(1)
	waitIdle(t, sa)
	if _, msg := ctlCall(t, h, h.lean.token, "plan.close", map[string]any{"id": "1", "account": "x held"}); msg != "" {
		t.Fatal(msg)
	}
	time.Sleep(400 * time.Millisecond)
	if n := run.calls(); n != 1 {
		t.Errorf("child rounds %d, want 1", n)
	}
	if q := queuedText(h); strings.Contains(q, "[agents] step 1") {
		t.Errorf("woken about a closed step:\n%s", q)
	}
}

// bash heartbeat and dunctl bash monitor --heartbeat set a job's interval,
// clamped to 1m..60m with a note; the ls line shows it.
func TestChildMon_JobHeartbeatSetting(t *testing.T) {
	parallel(t)
	h, _ := leanHarness(t, leanShortGrace)
	out := fileCall(t, h, "bash", map[string]any{"command": "sleep 5", "timeout": 1, "heartbeat": "30s"})
	if !strings.Contains(out, "[jobs] heartbeat 30s is outside 1m to 60m: it is 1m.") {
		t.Errorf("handoff: %s", out)
	}
	j := h.bgJobByID(1)
	if d := j.hb.Interval(); d != time.Minute {
		t.Errorf("interval %s", d)
	}
	got, msg := ctlCall(t, h, h.lean.token, "bash.monitor", map[string]any{"id": "1", "heartbeat": "10m"})
	if msg != "" || !strings.Contains(got, "heartbeat every 10m.") || !strings.Contains(got, "monitor: end notice, heartbeat 10m") {
		t.Errorf("monitor: %q %q", got, msg)
	}
	if _, msg := ctlCall(t, h, h.lean.token, "bash.monitor", map[string]any{"id": "1", "heartbeat": "soon"}); msg == "" {
		t.Error("no error for heartbeat soon")
	}
	_, _ = ctlCall(t, h, h.lean.token, "bash.kill", map[string]any{"id": "1"})
}

// The session default: jobs.heartbeat in minutes, clamped with a warning.
func TestChildMon_HeartbeatKnob(t *testing.T) {
	h, _ := leanHarness(t)
	if d := h.jobHeartbeat(); d != heartbeat.Default {
		t.Errorf("default %s", d)
	}
	t.Setenv("DUN_JOBS_HEARTBEAT", "90")
	st := h.nudgeAt(nudgeJobs)
	if st.Knob("heartbeat") != 60 || !strings.Contains(strings.Join(st.Warnings, "\n"), "heartbeat 90 (env) is outside 1 to 60: 60 is used") {
		t.Errorf("clamp: %d %q", st.Knob("heartbeat"), st.Warnings)
	}
	t.Setenv("DUN_AGENTS_HEARTBEAT", "2")
	if d := h.agentHeartbeat(); d != 2*time.Minute {
		t.Errorf("agents.heartbeat %s", d)
	}
}
