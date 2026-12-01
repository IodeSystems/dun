package harness

import (
	"strings"
	"testing"
	"time"
)

// Every_bytes and every_secs report that output was written and how much,
// never the output; every_secs reports a burst that is followed by silence.
func TestJobs_ProgressSaysHowMuchNotWhat(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	h := testHarness(t)
	be := &HostShell{Dir: t.TempDir()}
	t.Cleanup(be.Close)
	j := h.newJobStarted(be, "sleep 0.3; echo shh | tr s z; sleep 30") // writes "zhh", not in the command
	t.Cleanup(func() { j.killAndWait("test") })
	// every_secs has a 60s floor through the tool; set the monitor directly
	// so the burst-then-silence report fires within the test.
	j.mu.Lock()
	j.mon.EverySecs = 1
	j.mu.Unlock()
	deadline := time.Now().Add(4 * time.Second)
	var got string
	for time.Now().Before(deadline) && got == "" {
		for _, n := range h.notes() {
			if strings.Contains(n, "since the last report") {
				got = n
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(got, "+4 B, +1 line") || strings.Contains(got, "zhh") {
		t.Fatalf("progress report: %q", got)
	}
}
