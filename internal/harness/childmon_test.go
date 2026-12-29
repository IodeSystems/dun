package harness

import (
	"strings"
	"testing"
	"time"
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

// bash heartbeat and dunctl bash monitor --heartbeat set a job's interval,
// clamped to 1m..60m with a note; the ls line shows it.
func TestChildMon_JobHeartbeatSetting(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	out := fileCall(t, h, "bash", map[string]any{"command": "sleep 5", "timeout": 1, "heartbeat": "30s"})
	if !strings.Contains(out, "[jobs] heartbeat 30s is outside 1m to 60m: it is 1m.") {
		t.Errorf("handoff: %s", out)
	}
	j := h.bgJobByID(1)
	if d := j.hb.Interval(); d != time.Minute {
		t.Errorf("interval %s", d)
	}
	got, msg := ctlCall(t, h, h.control.token, "bash.monitor", map[string]any{"id": "1", "heartbeat": "10m"})
	if msg != "" || !strings.Contains(got, "heartbeat every 10m.") || !strings.Contains(got, "monitor: end notice, heartbeat 10m") {
		t.Errorf("monitor: %q %q", got, msg)
	}
	if _, msg := ctlCall(t, h, h.control.token, "bash.monitor", map[string]any{"id": "1", "heartbeat": "soon"}); msg == "" {
		t.Error("no error for heartbeat soon")
	}
	_, _ = ctlCall(t, h, h.control.token, "bash.kill", map[string]any{"id": "1"})
}
