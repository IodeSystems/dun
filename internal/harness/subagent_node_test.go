package harness

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// USER 2026-11-10: "Subagents should only be launchable via plan nodes!" The
// agent tool starts a child only on a ready plan node; every other call is
// refused, says how to fix it, and changes nothing.

// planRowsSig is the plan as a string, to show a refused call left it alone.
func planRowsSig(h *Harness) string {
	var b strings.Builder
	for _, r := range h.Plan().Rows {
		fmt.Fprintf(&b, "%s|%s|%s|%s;", r.ID, r.Title, r.Status, r.Owner)
	}
	return b.String()
}

func TestAgentNode_ToolSchemaHasNoPrompt(t *testing.T) {
	props := agentToolDef("", "", "", nil, nil, "").Function.Parameters.(map[string]any)["properties"].(map[string]any)
	if _, ok := props["prompt"]; ok {
		t.Error("the agent tool still offers prompt")
	}
	if _, ok := props["node"]; !ok {
		t.Error("the agent tool has no node")
	}
}

// With the plan tool switched off there is no node to name: the refusal says so.
func TestAgentNode_PlanToolOff(t *testing.T) {
	h := startParentOf(t, &scriptRunner{})
	names := []string{"agent"}
	h.toolNames.Store(&names)
	if out := spawnTool(context.Background(), h, "", "", "", "", "", false); out != agentNoPlan {
		t.Errorf("%q", out)
	}
}
