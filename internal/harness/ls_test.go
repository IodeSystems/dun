package harness

import (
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
