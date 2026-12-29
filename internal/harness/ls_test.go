package harness

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/std/testwait"
)

// queuedText is the harness's queued notices, one per line.
func queuedText(h *Harness) string {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	var b strings.Builder
	for _, q := range h.queue {
		b.WriteString(q.text + "\n")
	}
	return b.String()
}

// wait polls f for up to 10s.
func wait(t *testing.T, what string, f func() bool) {
	t.Helper()
	testwait.Until(t, what, 0, f)
}

// dunctl bash ls and monitor through the socket: the line, the jobs tool's
// settings, their effect. A spawned child is an engine of its own, with its
// own socket and jobs: no token reaches another session's.
func Test_BashLsMonitor(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	if out, msg := ctlCall(t, h, h.control.token, "bash.ls", nil); msg != "" || !strings.HasPrefix(out, "No background jobs") {
		t.Fatalf("empty ls: %q %q", out, msg)
	}
	out := fileCall(t, h, "bash", map[string]any{"command": "sleep 1.5; for i in $(seq 1 40); do echo 0123456789; sleep 0.05; done", "timeout": 1, "stdin": true})
	if !strings.Contains(out, "dunctl bash ls|kill|monitor 1 manages it.") {
		t.Fatalf("handoff: %s", out)
	}
	dir := h.jobsDir()
	ls, msg := ctlCall(t, h, h.control.token, "bash.ls", nil)
	for _, want := range []string{"1 · pid ", " · running · ", "`sleep 1.5; for i", "out " + dir + "/1.out", "in " + dir + "/1.in", "monitor: end notice"} {
		if !strings.Contains(ls, want) {
			t.Errorf("no %q in ls: %q %q", want, ls, msg)
		}
	}
	// --every under 60s is raised, as every_secs is.
	got, msg := ctlCall(t, h, h.control.token, "bash.monitor", map[string]any{"id": "1", "every": "30s", "every_bytes": "100"})
	if msg != "" || !strings.Contains(got, "--every 30 raised to 60") || !strings.Contains(got, "monitor: end notice, report every 60s or 100 B") {
		t.Errorf("monitor: %q %q", got, msg)
	}
	j := h.bgJobByID(1)
	wait(t, "a progress report", func() bool { return strings.Contains(queuedText(h), "background job #1 — ") })
	// --match and --ignore: both shown on the line; a bad regex is said.
	got, msg = ctlCall(t, h, h.control.token, "bash.monitor", map[string]any{"id": "1", "match": "error", "ignore": "^DEBUG"})
	if msg != "" || !strings.Contains(got, "match /error/, ignore /^DEBUG/") {
		t.Errorf("match and ignore: %q %q", got, msg)
	}
	if got, _ = ctlCall(t, h, h.control.token, "bash.monitor", map[string]any{"id": "1", "ignore": "("}); !strings.Contains(got, "ERROR: ignore \"(\" is not a valid Go regex") {
		t.Errorf("bad ignore: %q", got)
	}
	got, _ = ctlCall(t, h, h.control.token, "bash.monitor", map[string]any{"id": "1", "mute": "on"})
	if !strings.HasSuffix(got, "monitor: muted") || !j.mon.Mute {
		t.Errorf("mute: %q", got)
	}
	for _, bad := range []map[string]any{{"id": "1", "mute": "maybe"}, {"id": "1", "every": "soon"}, {"id": "9"}, {"id": "x"}} {
		if _, msg := ctlCall(t, h, h.control.token, "bash.monitor", bad); msg == "" {
			t.Errorf("no error for %v", bad)
		}
	}
	// Another session (a spawned child's engine): its own jobs, none.
	other, _ := harness(t, func(c *Config) { c.SessionFile = filepath.Join(t.TempDir(), "other.jsonl") })
	if out, _ := ctlCall(t, other, other.control.token, "bash.ls", nil); !strings.HasPrefix(out, "No background jobs") {
		t.Errorf("another session's ls: %q", out)
	}
	if _, msg := ctlCall(t, other, other.control.token, "bash.kill", map[string]any{"id": "1"}); !strings.Contains(msg, "no background job 1") {
		t.Errorf("another session's kill of job 1: %q", msg)
	}
	// Muted: no end notice.
	wait(t, "the job's end", func() bool { return h.BackgroundRunning() == 0 })
	if q := queuedText(h); strings.Contains(q, "background job 1 succeeded") {
		t.Errorf("a muted job's end notice:\n%s", q)
	}
	if ls, msg := ctlCall(t, h, h.control.token, "bash.ls", nil); !strings.Contains(ls, " · exited 0 · ") || strings.Contains(ls, "in "+dir) {
		t.Errorf("ls after: %q %q", ls, msg)
	}
}

// dunctl bash kill N from bash: the job ends, its end notice rides the same
// result, and the kill's own bash is not handed off for it.
//
// The kill's bash has the default grace (execGrace, 30s): it runs five
// dunctl processes and waits for two jobs to die. The test used to cap every
// grace at 1s (Waits.ExecGraceMax, an option this test and three others
// carried for nothing: each handoff here sets "timeout": 1 itself), so on a
// loaded box the kill's bash outran 1s and was handed off as job 3, its
// result only the handoff (aw4 i_1m9bs5f69cvp9xhas07yd9).
func Test_BashKill(t *testing.T) {
	parallel(t)
	h, _ := harness(t, withDun(t))
	fileCall(t, h, "bash", map[string]any{"command": "sleep 60", "timeout": 1})
	fileCall(t, h, "bash", map[string]any{"command": "sleep 60", "timeout": 1})
	out := fileCall(t, h, "bash", map[string]any{"command": "dunctl bash kill 1; dunctl bash kill 2 --signal KILL; dunctl bash kill 7; dunctl bash kill 1 --signal BOGUS; dunctl bash ls"})
	for _, want := range []string{"job #1 killed by the model after", "Sent SIGKILL to job #2", "it ended: #2 was killed by the model",
		"no background job 7", `signal "BOGUS"`, "1 · pid ", " · killed · ", "background job 1 was killed", "background job 2 was killed"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "still running after") {
		t.Errorf("the kill's bash was handed off:\n%s", out)
	}
	out = fileCall(t, h, "bash", map[string]any{"command": "dunctl bash --help; dunctl bash monitor --help"})
	for _, want := range []string{"dunctl bash ls\n", "dunctl bash kill N [--signal", "dunctl bash monitor N [--every 60s] [--every-bytes N] [--mute on|off]", "--mute on|off  on: no reports"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in help:\n%s", want, out)
		}
	}
}
