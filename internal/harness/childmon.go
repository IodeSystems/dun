package harness

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/heartbeat"
	"github.com/iodesystems/dun/internal/textfmt"
)

// childmon.go — monitors for work that outlives a turn (USER 2026-12-01:
// an ACP turn may end while children run; monitors catch a child or a job
// that stops working, instead of holding the prompt open; docs/decisions.md
// "Monitors, not a held prompt").
//
//   - Heartbeats run at a fixed interval (internal/heartbeat): jobs.heartbeat,
//     in minutes, default 5, 1 to 60; a job's own (bash heartbeat, dunctl
//     bash monitor --heartbeat) wins.
//   - A spawned child is a session: its jobs are its own engine's.

const defaultHeartbeatMin = 5

// jobHeartbeat is a new job's reminder interval (jobs.heartbeat).
func (h *Harness) jobHeartbeat() time.Duration {
	return time.Duration(h.nudgeKnob(nudgeJobs, "heartbeat")) * time.Minute
}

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
