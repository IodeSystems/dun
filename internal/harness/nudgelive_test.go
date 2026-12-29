package harness

import (
	"os"
	"path/filepath"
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

// agents.max follows config.json as it changes: raised, a go starts more;
// lowered, fewer.
func TestAgentsMax_FileChangeAppliesLive(t *testing.T) {
	parallel(t)
	live, write := liveConfig(t, `{"nudges":{"agents":{"max":2}}}`)
	h, _ := harness(t, func(c *Config) { c.Client, c.NoPlanAdvance, c.Live = newGate(), true, live })
	if n := h.agentsMax(); n != 2 {
		t.Fatalf("agents.max %d, want 2", n)
	}
	write(`{"nudges":{"agents":{"max":3}}}`)
	waitUntil(t, "the raise", func() bool { return h.agentsMax() == 3 })
	write(`{"nudges":{"agents":{"max":1}}}`)
	waitUntil(t, "the lower", func() bool { return h.agentsMax() == 1 })
}
