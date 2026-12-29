package harness

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/textfmt"
)

// No child runs in its parent's engine (6e): every sub-agent is a session
// dund spawns, a row by SpawnedBy (docs/sessions.md "Sub-agents"). What is
// left here: isChild and Config.Parent (6g deletes them with the 87 sites
// that read them), the client a session builds for another model, and the
// legacy reads of an older engine's in-process children on disk (their
// sidecars and transcripts, <session>.sub<n>.jsonl), for a replayed
// history.

// isChild: h runs in its parent's engine. Nothing makes one since 6e.
func (h *Harness) isChild() bool { return h != nil && h.parent != nil }

// ChildClient is what Config.ClientFor builds: the runner, and the endpoint
// it talks to, so the child learns its own model's context window and not
// its parent's.
type ChildClient struct {
	Runner   agent.LLMRunner
	Endpoint Endpoint
}

func tokenCount(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d tokens", n)
	}
	return fmt.Sprintf("%.1fk tokens", float64(n)/1000)
}

func oneLine(s string, max int) string {
	return textfmt.ClipRune(textfmt.OneLine(s), max)
}

// agentRecord is what a child's sidecar (<sub>.agent.json) keeps of it for a
// resume: its state when last settled, its model and its task.
type agentRecord struct {
	State    string `json:"state"`
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"` // "" is the parent session's
	Tier     string `json:"tier,omitempty"`     // "" no tier picked its model
	Effort   string `json:"effort,omitempty"`   // "" is the saved /effort level
	Data     string `json:"data,omitempty"`     // its data policy; "" its parent's
	Prompt   string `json:"prompt,omitempty"`   // as asked: the transcript's first message has the isolation brief too
	// CallID is the parent's agent tool call that spawned the child: what
	// lets a replayed history name the child on that call (agentSpawns).
	CallID string `json:"call_id,omitempty"`
	// Cleared: its row was cleared from the UI list (ClearDoneAgents); a
	// resume of the session keeps it hidden. Resuming the child resets it.
	Cleared bool `json:"cleared,omitempty"`
	// Stop is how its last run ended (childid.go: done, failed, stopped,
	// budget); "" a run its parent's end cut, or a record from before stop
	// reasons.
	Stop string `json:"stop,omitempty"`
	// SystemBrief: Prompt is its system prompt's brief (Config.Brief),
	// not its first message: an in-process discussion spawned from
	// 2026-12-27 to 6e. Read for its history (turn.go).
	SystemBrief bool `json:"system_brief,omitempty"`
}

func agentFile(sessionFile string) string {
	if sessionFile == "" {
		return ""
	}
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".agent.json"
}

// agentSpawns maps each spawning agent call of the session in sessionFile to
// the child it started, from the children's sidecars: a history read with no
// harness (SessionHistory) names them as History does.
func agentSpawns(sessionFile string) map[string]int {
	if sessionFile == "" {
		return nil
	}
	matches, _ := filepath.Glob(strings.TrimSuffix(sessionFile, ".jsonl") + ".sub*.jsonl")
	out := map[string]int{}
	for _, path := range matches {
		num, ok := subNumFromPath(sessionFile, path)
		if !ok {
			continue
		}
		if rec := loadAgentState(path); rec.CallID != "" {
			out[rec.CallID] = num
		}
	}
	return out
}

// noticeAgentRe is the head every notice from or about a child starts with,
// as this file and plan.go write them: its message ("agent #N: …"), its
// report ("agent #N is idle after …"), its reminder ("agent #N is still
// running, quiet for …") and its plan publish ("[control/plan] agent #N
// published …"). The writers are here, so the reading is too.
var noticeAgentRe = regexp.MustCompile(`^(?:\[control/plan\] )?agent #(\d+)[: ]`)

// NoticeAgent is the child a notice is from or about, or 0: what the
// notification event and its history item carry as agent, so a client
// opens the child without reading the text. A session entry keeps no field
// for it, so the replay reads it from the same head the live event does.
func NoticeAgent(text string) int {
	m := noticeAgentRe.FindStringSubmatch(text)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// loadAgentState reads a child's sidecar. A transcript from before the
// sidecar existed has none: it comes back stopped, as it always did.
func loadAgentState(sessionFile string) agentRecord {
	var rec agentRecord
	if b, err := os.ReadFile(agentFile(sessionFile)); err == nil {
		_ = json.Unmarshal(b, &rec)
	}
	return rec
}

// subNumFromPath recovers a child's id from its transcript filename.
func subNumFromPath(base, path string) (int, bool) {
	prefix := strings.TrimSuffix(base, ".jsonl") + ".sub"
	if !strings.HasPrefix(path, prefix) {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(path, prefix), ".jsonl"))
	if err != nil {
		return 0, false
	}
	return n, true
}
