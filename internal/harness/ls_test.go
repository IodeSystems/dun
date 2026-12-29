package harness

import (
	"context"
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
// settings, their effect; a child sees only its own jobs.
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
	t.Logf("handoff notice: %d bytes", len(out))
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
	// A child's token: its own jobs (none), not its parent's.
	child := spawnChild(t, h)
	if out, _ := ctlCall(t, h, child.control.token, "bash.ls", nil); !strings.HasPrefix(out, "No background jobs") {
		t.Errorf("child ls: %q", out)
	}
	if _, msg := ctlCall(t, h, child.control.token, "bash.kill", map[string]any{"id": "1"}); !strings.Contains(msg, "no background job 1") {
		t.Errorf("child kill of the parent's job: %q", msg)
	}
	// Muted: no end notice.
	wait(t, "the job's end", func() bool { return h.BackgroundRunning() == 0 })
	if q := queuedText(h); strings.Contains(q, "background job 1 succeeded") {
		t.Errorf("a muted job's end notice:\n%s", q)
	}
	if ls, _ := ctlCall(t, h, h.control.token, "bash.ls", nil); !strings.Contains(ls, " · exited 0 · ") || strings.Contains(ls, "in "+dir) {
		t.Errorf("ls after: %q", ls)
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

// dunctl agent ls: parent only. A step's child is a line from the step's
// record (running until its report); an in-process child that asked is
// waiting-on-ask until told, then done.
func Test_AgentLs(t *testing.T) {
	parallel(t)
	sh, _, _ := stepHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	planDo(t, sh, "plan.add", map[string]any{"title": "c", "effort": "low", "agent": "sub", "done_when": "x"})
	if _, msg := ctlCall(t, sh, sh.control.token, "agent.run", map[string]any{"step": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if out, _ := ctlCall(t, sh, sh.control.token, "agent.ls", nil); !strings.HasPrefix(out, "step 1 · child site:kid1 (kid1) · running · ") ||
		!strings.Contains(out, "(no report yet)") {
		t.Errorf("a step's child: %q", out)
	}
	reportStep(t, sh, "1", "it is done", nil)
	if out, _ := ctlCall(t, sh, sh.control.token, "agent.ls", nil); !strings.Contains(out, " · reported · ") || !strings.Contains(out, "it is done") {
		t.Errorf("a step's child that reported: %q", out)
	}

	link := &fakePeers{}
	h, _ := harness(t, func(c *Config) { c.Peers = link })
	link.loop = h
	if out, _ := ctlCall(t, h, h.control.token, "agent.ls", nil); !strings.HasPrefix(out, "No sub-agents.") {
		t.Errorf("empty: %q", out)
	}
	sa, err := h.spawnAgentFor(context.Background(), "look it up", "", "", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sa.mu.Lock()
	child := sa.h
	sa.mu.Unlock()
	if _, msg := ctlCall(t, h, child.control.token, "agent.ls", nil); !strings.Contains(msg, "not allowed") {
		t.Errorf("child agent ls: %q", msg)
	}
	ctlCall(t, h, child.control.token, "ask", map[string]any{"question": "which?"})
	idle := func() bool { st, _, _, _ := sa.snapshot(); return st == agentIdle }
	wait(t, "child idle", idle)
	out, _ := ctlCall(t, h, h.control.token, "agent.ls", nil)
	if !strings.HasPrefix(out, "brief · child 1 · waiting-on-ask · effort ") || !strings.HasSuffix(out, " · look it up") {
		t.Errorf("asked: %q", out)
	}
	ctlCall(t, h, h.control.token, "msg", map[string]any{"to": sa.address(), "message": "the first"})
	wait(t, "child done", func() bool {
		out, _ = ctlCall(t, h, h.control.token, "agent.ls", nil)
		return strings.Contains(out, " · done · ")
	})
	ctlCall(t, h, h.control.token, "agent.stop", map[string]any{"child": "1"})
	if out, _ = ctlCall(t, h, h.control.token, "agent.ls", nil); !strings.Contains(out, "child 1 · stopped · ") {
		t.Errorf("stopped: %q", out)
	}
}
