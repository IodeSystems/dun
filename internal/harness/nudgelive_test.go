package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// liveConfig is a config.json in a temp dir with body, read live (a stat
// on every check), and its writer.
func liveConfig(t *testing.T, body string) (*dunconfig.Live, func(string)) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(body)
	return dunconfig.NewLiveEvery(p, dunconfig.DunConfig{}, 0), write
}

// An edit to config.json applies to the running session at the next
// check; a broken file keeps the last good values; an env var still wins.
func TestNudgeAt_ReadsConfigLive(t *testing.T) {
	parallel(t)
	live, write := liveConfig(t, `{"nudges":{"agents":{"max":3}}}`)
	env := map[string]string{}
	h, _ := harness(t, func(c *Config) {
		c.Live = live
		c.Getenv = func(k string) string { return env[k] }
	})
	if got := h.agentsMax(); got != 3 {
		t.Fatalf("agents.max %d, want 3", got)
	}
	write(`{"nudges":{"agents":{"max":5}, "jobs":{"max":4}}}`)
	if got, src := h.agentsMax(), h.nudgeAt(nudgeAgents).Knobs[0].Source; got != 5 || src != NudgeSrcFile {
		t.Fatalf("after the edit: agents.max %d (%s), want 5 (file)", got, src)
	}
	if got := h.jobsMax(); got != 4 {
		t.Fatalf("jobs.max %d, want 4", got)
	}
	write(`{"nudges":{"agents":{"max":`) // cut short
	if got := h.agentsMax(); got != 5 {
		t.Fatalf("broken file: agents.max %d, want the last good 5", got)
	}
	env["DUN_AGENTS_MAX"] = "7"
	write(`{"nudges":{"agents":{"max":6}}}`)
	if got := h.agentsMax(); got != 7 {
		t.Fatalf("env set: agents.max %d, want the env's 7", got)
	}
}

// agents.max raised in the file is read at the queue's next event (a
// spawn), not on a timer: the queued spawn starts then, and the new one
// queues behind; lowered, the running sub-agents go on and a new spawn
// queues.
func TestAgentsMax_FileChangeAppliesLive(t *testing.T) {
	parallel(t)
	live, write := liveConfig(t, `{"nudges":{"agents":{"max":2}}}`)
	g := newGate()
	h, _ := harness(t, func(c *Config) {
		c.Client, c.NoPlanAdvance, c.Live = g, true, live
	})
	addSteps(t, h, "a", "b", "c", "d")
	for _, id := range []string{"1", "2", "3"} {
		ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": id})
	}
	if !h.spawnQueuedFor("3") {
		t.Fatal("step 3 not queued at agents.max 2")
	}
	write(`{"nudges":{"agents":{"max":3}}}`)
	// The next event: a spawn. Step 3 starts from the queue; step 4 queues.
	if out, msg := ctlCall(t, h, h.control.token, "agent.run", map[string]any{"step": "4"}); msg != "" || !strings.Contains(out, "queued:") {
		t.Fatalf("fourth after the raise: %q %q", out, msg)
	}
	waitUntil(t, "the queued start after the raise", func() bool {
		return strings.Contains(queuedText(h), "[agents] the queued sub-agent on step 3 started")
	})
	if n := len(h.agentList()); n != 3 {
		t.Fatalf("%d children, want 3", n)
	}
	write(`{"nudges":{"agents":{"max":2}}}`) // lowered under the 3 running
	if !h.spawnQueuedFor("4") {
		t.Fatal("step 4 started at the lowered limit")
	}
	if got := h.runningAgents(); got != 3 {
		t.Fatalf("%d running after the lower, want the 3 to go on", got)
	}
	g.open(3) // the three finish; one slot frees under 2: step 4 starts
	waitUntil(t, "the queued start after the running finish", func() bool {
		return strings.Contains(queuedText(h), "[agents] the queued sub-agent on step 4 started")
	})
}
