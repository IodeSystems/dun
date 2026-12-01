package harness

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/heartbeat"
	"github.com/iodesystems/dun/internal/textfmt"
	"github.com/iodesystems/dun/proto"
)

// childmon.go — monitors for work that outlives a turn (USER 2026-12-01:
// an ACP turn may end while children run; monitors catch a child or a job
// that stops working, instead of holding the prompt open; docs/decisions.md
// "Monitors, not a held prompt").
//
//   - Heartbeats run at a fixed interval (internal/heartbeat): jobs.heartbeat
//     and agents.heartbeat, in minutes, default 5, 1 to 60; a job's own
//     (bash heartbeat, dunctl bash monitor --heartbeat) wins.
//   - A child whose turn ended while its jobs run is waiting-job, not idle.
//     It settles idle only when every job it runs looks hung (the
//     heartbeat's /proc verdict) or is blocked on stdin, and its report
//     names those jobs.
//   - A lean child idle with its step still [>] and its own: after
//     agents.idle_open seconds (default 120) it is nudged once; idle again
//     with the step still open, the parent is woken once.
//   - A stopped child's jobs are killed, and the stop's answer names them.

const (
	defaultHeartbeatMin = 5
	defaultIdleOpenSecs = 120
)

// jobHeartbeat is a new job's reminder interval (jobs.heartbeat).
func (h *Harness) jobHeartbeat() time.Duration {
	return time.Duration(h.nudgeKnob(nudgeJobs, "heartbeat")) * time.Minute
}

// agentHeartbeat is a child's reminder interval (agents.heartbeat).
func (h *Harness) agentHeartbeat() time.Duration {
	return time.Duration(h.nudgeKnob(nudgeAgents, "heartbeat")) * time.Minute
}

// idleOpenAfter is how long a lean child is idle with its step open before
// the monitor acts (agents.idle_open); 0 is off.
func (h *Harness) idleOpenAfter() time.Duration {
	if idleOpenOverride > 0 {
		return idleOpenOverride
	}
	return time.Duration(h.nudgeKnob(nudgeAgents, "idle_open")) * time.Second
}

// idleOpenOverride replaces agents.idle_open in a test (0: the knob).
var idleOpenOverride time.Duration

// childJobPoll is how often a child waiting on its jobs looks at them again
// when nothing woke it. A var so a test can shorten it.
var childJobPoll = 30 * time.Second

// parseHeartbeat reads a heartbeat interval: a duration (90s, 10m, 1h) or
// whole minutes. Outside 1m to 60m it is clamped, and told says so.
func parseHeartbeat(s string) (d time.Duration, told string, err error) {
	s = strings.TrimSpace(s)
	if n, aerr := strconv.Atoi(s); aerr == nil {
		d = time.Duration(n) * time.Minute
	} else if d, err = time.ParseDuration(s); err != nil {
		return 0, "", fmt.Errorf("heartbeat %q: a duration from 1m to 60m (10m, 1h) or whole minutes", s)
	}
	if d <= 0 {
		return 0, "", fmt.Errorf("heartbeat %q: a duration from 1m to 60m", s)
	}
	c, moved := heartbeat.Clamp(d)
	if moved {
		told = fmt.Sprintf("heartbeat %s is outside 1m to 60m: it is %s.", d, textfmt.ShortDur(c))
	}
	return c, told, nil
}

// setHeartbeat sets job j's reminder interval from s; it answers with what
// the model is told (the interval, and a clamp).
func (j *bgJob) setHeartbeat(s string) (string, error) {
	d, told, err := parseHeartbeat(s)
	if err != nil {
		return "", err
	}
	if j.hb != nil {
		j.hb.SetEvery(d)
	}
	if told != "" {
		return told, nil
	}
	return "heartbeat every " + textfmt.ShortDur(d) + ".", nil
}

// jobStuck is why live job j counts as hung for a child's end rule, or ""
// when it may still be working (or cannot be measured: a container job).
// The reading is the heartbeat's /proc sample: idle on a pipe read (its
// stdin), or procstat's verdict that it is stuck (nothing left in its group, only zombies, or every
// process asleep, no CPU, no IO and no output for 2m).
func (j *bgJob) jobStuck() string {
	u, ok := j.sampleUsage()
	if !ok {
		return ""
	}
	j.mu.Lock()
	last := j.outAt
	if j.started.After(last) {
		last = j.started
	}
	j.mu.Unlock()
	quiet := time.Since(last)
	if u.StdinBlocked() {
		return "blocked reading its stdin (asleep on a pipe read, no CPU)"
	}
	if u.Hung(quiet) {
		return u.Verdict(quiet)
	}
	return ""
}

// stuckConfirm is how long a hung reading must hold before a child settles
// on it: a job's shell, after its command exits and before the job is
// done, reads its own command pipe, which one sample takes for a stdin
// block. A var so a test can change it.
var stuckConfirm = 2 * time.Second

// jobsAllStuck is one line per running job when every one is hung
// (jobStuck) now and again after stuckConfirm, "" when any may still be
// working or none runs.
func (h *Harness) jobsAllStuck() string {
	if h.jobsStuckNow() == "" {
		return ""
	}
	time.Sleep(stuckConfirm)
	return h.jobsStuckNow()
}

func (h *Harness) jobsStuckNow() string {
	var lines []string
	for _, j := range h.liveJobs() {
		j.mu.Lock()
		done := j.done
		j.mu.Unlock()
		if done {
			continue
		}
		why := j.jobStuck()
		if why == "" {
			return ""
		}
		lines = append(lines, fmt.Sprintf("job %s `%s` is still running but looks hung: %s", j.name(), oneLine(j.command, 80), why))
	}
	return strings.Join(lines, "\n")
}

// setJobWait marks the child waiting on its jobs (on) or not. The start of
// a wait is kept across the polls of one wait; the agents event says each
// change.
func (s *subAgent) setJobWait(on bool) {
	s.mu.Lock()
	changed := on == s.jobWait.IsZero()
	switch {
	case on && s.jobWait.IsZero():
		s.jobWait = time.Now()
	case !on:
		s.jobWait = time.Time{}
	}
	s.mu.Unlock()
	if changed && s.parent != nil {
		s.parent.agentsChanged()
	}
}

// waitingJob is when the child began waiting on its jobs with no turn
// running; zero when it is not.
func (s *subAgent) waitingJob() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != agentRunning {
		return time.Time{}
	}
	return s.jobWait
}

// setJobsLeft records the jobs a run settled with (jobsAllStuck), for its
// report; "" clears it.
func (s *subAgent) setJobsLeft(lines string) {
	s.mu.Lock()
	s.jobsLeft = lines
	s.mu.Unlock()
}

// jobsLeftNote is the report's line on the hung jobs the run left, "" none.
func (s *subAgent) jobsLeftNote(stop string) string {
	s.mu.Lock()
	left := s.jobsLeft
	s.mu.Unlock()
	if left == "" {
		return ""
	}
	return "\nIt ended its run with background jobs still running, because they look hung:\n" + left +
		"\nIt is not watching them. " + stop
}

// killJobsOnQuit kills the jobs a child being dismissed still runs, and
// says which; "" none ran.
func (h *Harness) killJobsOnQuit() string {
	if len(h.liveJobs()) == 0 {
		return ""
	}
	return " Its background jobs were killed with it:\n" + h.KillAllJobs("parent")
}

// The idle-open-step monitor. phase counts what it did in this idle
// episode: 0 nothing, 1 nudged the child, 2 woke the parent (and stops).
// An episode ends when the child is told something by anyone else.

// idleOpenArm starts the monitor's clock for a lean child that just
// settled idle. It does nothing once the parent was woken this episode.
func (s *subAgent) idleOpenArm() {
	if s.leanStep == "" || s.parent == nil {
		return
	}
	d := s.parent.leanRoot().idleOpenAfter()
	if d <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idlePhase >= 2 || s.closed {
		return
	}
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}
	s.idleTimer = time.AfterFunc(d, s.idleOpenFire)
}

// idleOpenStop stops the monitor's clock (a run started, the child went).
func (s *subAgent) idleOpenStopLocked() {
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

// idleOpenReset ends an idle episode: a tell from anyone but the monitor.
func (s *subAgent) idleOpenResetLocked() {
	if s.idleNudging {
		s.idleNudging = false
		return
	}
	s.idlePhase = 0
}

// stepOpen reports whether the child's step is still [>] with it as owner.
func (s *subAgent) stepOpen() bool {
	r := s.parent.leanRoot()
	r.lean.mu.Lock()
	num, ok := r.lean.steps[s.leanStep]
	r.lean.mu.Unlock()
	if !ok || num != s.num {
		return false
	}
	pl := r.leanPlanNow()
	if pl == nil {
		return false
	}
	n := pl.Get(s.leanStep)
	return n != nil && n.Status == taskgraph.Doing && n.Owner == leanChildOwner(s.num)
}

// idleOpenFire is the clock's end: the child is nudged, or the parent woken.
func (s *subAgent) idleOpenFire() {
	defer RecoverSide("idle_open")
	state, _, _, _ := s.snapshot()
	if state != agentIdle || !s.stepOpen() {
		return
	}
	r := s.parent.leanRoot()
	r.lean.mu.Lock()
	joining := r.lean.joining
	r.lean.mu.Unlock()
	if joining > 0 { // a join's notice is still to come: look again later
		s.idleOpenArm()
		return
	}
	s.mu.Lock()
	asked := !s.leanAskedAt.IsZero() && !s.leanAskedAt.Before(s.started)
	phase := s.idlePhase
	if phase == 0 && asked {
		phase = 1 // it waits on the parent's answer: nothing to nudge it about
	}
	s.idlePhase = phase + 1
	s.idleTimer = nil
	if phase == 0 {
		s.idleNudging = true
	}
	s.mu.Unlock()
	step := s.leanStep
	if phase == 0 {
		s.tell(fmt.Sprintf("[plan] Your step %s is still open ([>], owner child %d) and you are idle. "+
			"If it is finished, end your turn with your report; if it is not, finish it, "+
			"or end your turn saying what blocks it.", step, s.num))
		return
	}
	what := "is idle"
	if asked {
		what = "is waiting on your answer to its question"
	}
	s.parent.notifyAndWake(fmt.Sprintf("[agents] step %s: child %d %s, and the step is still open ([>], owner child %d). "+
		"Close it if the report covers it (dunctl plan close %s --account \"…\"), "+
		"give the child more (dunctl agent tell %s \"…\"), take it over, or end the child (dunctl agent stop %s).",
		step, s.num, what, s.num, step, step, step))
}

// agentStateWaitingJob is AgentInfo.State for a running child with no turn
// in flight while its background jobs run.
const agentStateWaitingJob = proto.AgentWaitingJob
