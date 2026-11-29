package harness

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

// An old session resumed in the default profile (docs/lean.md "Resuming an
// old session"). Behind a switch, off by default: DUN_RESUME_DEFAULT=1. Off,
// a session that started under the legacy profile keeps it (LeanFor).
//
// On, LeanFor rewrites the session's meta to the default profile and marks
// it (SessionMeta.FromLegacy); the next Start of the session then, once:
//   - imports the legacy plan graph (owners agent:N, a child that no longer
//     runs) through the plan-import path (LeanPlanImport) as the plan file;
//   - appends one note for the model (a notification entry, tag profile):
//     the session continued under the default profile, and the older tools
//     its earlier calls used;
//   - keeps one line for the UI (ResumeNote).
//
// The history is not rewritten: agentkit sends calls to tools the request
// does not declare unchanged, and every dialect takes them
// (legacy_wire_test.go). The legacy sub-agents come back stopped (their
// transcripts use the old tools), said in the same note.

// ResumeDefaultEnv is the switch.
const ResumeDefaultEnv = "DUN_RESUME_DEFAULT"

// resumeDefaultOn: DUN_RESUME_DEFAULT is 1, true, on or yes.
func resumeDefaultOn() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(ResumeDefaultEnv))) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

// sessionMetaFile is the meta sidecar beside a session file (MetaFile).
func sessionMetaFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".meta.json"
}

// legacyResumePending: the session's meta marks a move from legacy not yet
// told (LeanFor set it).
func legacyResumePending(sessionFile string) bool {
	return sessionFile != "" && loadMetaFile(sessionMetaFile(sessionFile)).FromLegacy
}

// leanFromLegacy runs the move once, on a root at Start. The plan import,
// the model's note and the UI line; then the mark is cleared.
func (h *Harness) leanFromLegacy() {
	if !h.cfg.Lean || h.parent != nil || !h.fromLegacy {
		return
	}
	tools := legacyToolsUsed(h.store.History())
	planLine, planErr := h.legacyPlanImport()
	note := "This session continued under the default profile (tools: bash, read, write; dunctl through bash)."
	if len(tools) > 0 {
		note += " Earlier tool calls in it used older tools: " + strings.Join(tools, ", ") + "; they are not available now."
	}
	var stopped []string
	for _, sa := range h.agentList() {
		if state, _, _, _ := sa.snapshot(); state == agentStopped {
			stopped = append(stopped, fmt.Sprintf("#%d", sa.num))
		}
	}
	if len(stopped) > 0 {
		note += " Its sub-agents (" + strings.Join(stopped, ", ") + ") are stopped and are not resumed; `dunctl agent run --step N` starts a new one."
	}
	ui := "this session continued under the default profile (it started under legacy)"
	switch {
	case planErr != nil:
		note += " The old plan was not imported: " + planErr.Error()
		ui += "; the old plan was not imported: " + firstLine(planErr.Error())
	case planLine != "":
		note += " " + planLine
		ui += "; " + strings.ToLower(planLine[:1]) + planLine[1:]
	}
	// Appended now, not queued as an aside: an engine that ends before a
	// turn would lose a queued one, and the mark is cleared below.
	h.store.appendSilent(agent.Entry{ID: uuid.New().String(), Kind: agent.KindNotification, Tag: "profile",
		Content: note, CreatedAt: time.Now().UnixNano()})
	h.legacyNote = ui
	clearFromLegacy(h.cfg.SessionFile)
}

// ResumeNote is the UI's one line for a session moved from legacy at this
// Start; "" otherwise.
func (h *Harness) ResumeNote() string { return h.legacyNote }

// legacyToolsUsed: the tools the history's calls name that the default
// profile does not have, in order of first use.
func legacyToolsUsed(entries []agent.Entry) []string {
	var out []string
	for _, e := range entries {
		if e.Kind != agent.KindToolCall || e.ToolName == "" {
			continue
		}
		switch e.ToolName {
		case "bash", "read", "write":
			continue
		}
		if !slices.Contains(out, e.ToolName) {
			out = append(out, e.ToolName)
		}
	}
	return out
}

// legacyPlanImport makes the legacy plan the plan file, through the import
// path: archived steps left out, a step a child owned (agent:N, gone with
// the old engine) open again and unowned. "" with no open plan.
func (h *Harness) legacyPlanImport() (string, error) {
	p := h.planNow()
	g := p.store.full()
	h.planMu.Lock()
	archived := slices.Clone(p.archived)
	h.planMu.Unlock()
	hideArchived(&g, archived)
	if len(g.Nodes) == 0 {
		return "", nil
	}
	freed := 0
	for _, n := range g.Nodes {
		// The file form asks a done step for its account and a blocked or
		// dropped one for its reason; the legacy tools did not always.
		switch {
		case n.Status == taskgraph.Done && strings.TrimSpace(n.Account) == "":
			n.Account = "closed in the legacy session"
		case (n.Status == taskgraph.Blocked || n.Status == taskgraph.Dropped) && strings.TrimSpace(n.Why) == "":
			n.Why = "set in the legacy session"
		}
		if _, ok := planAgentNum(n.Owner); !ok {
			continue
		}
		n.Owner = ""
		if n.Status == taskgraph.Doing {
			n.Status = taskgraph.Todo
			freed++
		}
	}
	if _, err := h.leanImport(leanplan.Markdown(&g), "", true, true); err != nil {
		return "", err
	}
	h.planMu.Lock()
	p.archived = nil // the import holds only what was shown
	h.planMu.Unlock()
	line := fmt.Sprintf("The old plan is the plan file now ($DUN_PLAN, %d step(s)).", len(g.Nodes))
	if freed > 0 {
		line = fmt.Sprintf("The old plan is the plan file now ($DUN_PLAN, %d step(s); %d a sub-agent was working are open again).", len(g.Nodes), freed)
	}
	return line, nil
}

// clearFromLegacy clears the meta's mark, keeping the rest.
func clearFromLegacy(sessionFile string) {
	m := loadMetaFile(sessionMetaFile(sessionFile))
	if !m.FromLegacy {
		return
	}
	m.FromLegacy = false
	_ = saveMetaFile(sessionMetaFile(sessionFile), m)
}
