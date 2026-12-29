package harness

import (
	"fmt"
	"strconv"
	"strings"
	"time"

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
//   - A stopped child's jobs are killed, and the stop's answer names them.

const defaultHeartbeatMin = 5

// jobHeartbeat is a new job's reminder interval (jobs.heartbeat).
func (h *Harness) jobHeartbeat() time.Duration {
	return time.Duration(h.nudgeKnob(nudgeJobs, "heartbeat")) * time.Minute
}

// agentHeartbeat is a child's reminder interval (agents.heartbeat).
func (h *Harness) agentHeartbeat() time.Duration {
	return time.Duration(h.nudgeKnob(nudgeAgents, "heartbeat")) * time.Minute
}

// childJobPoll is how often a child waiting on its jobs looks at them again
// when nothing woke it. Config.Waits.ChildJobPoll shortens it in a test.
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

// agentStateWaitingJob is AgentInfo.State for a running child with no turn
// in flight while its background jobs run.
const agentStateWaitingJob = proto.AgentWaitingJob
