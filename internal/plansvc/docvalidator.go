package plansvc

import (
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/structdoc"
)

// DocValidator is the plan file's check on a structure edit (`dun mcp
// structure`, docs/structure-mcp.md "The plan file"): CheckText, the one
// ratchet every edit of a plan file goes through (the watcher's on a save,
// the engine's write tool and its bash put-back, dunctl's), against the
// stored plan. It knows no writer, so it checks as an agent's edit (an
// answer is the person's, and refused here); the host still checks the
// file after the call and keeps or reports what it finds. What needs the
// host (a done-when check, a cycle through other plans, the task ratchet)
// runs when the host applies the save.
type DocValidator struct {
	// Sidecar is the plan's store (SidecarOf). "" or unreadable: the plan
	// the old text holds stands for it.
	Sidecar string
}

// SidecarOf is the store of the plan file at path: the one its session
// directory names (StoreOf, ~/.dun/acp/<agent>-<session>/.store), else
// <session>.plan.json for a <session>.plan/plan.md; "" for a file in
// neither place.
func SidecarOf(path string) string {
	if filepath.Base(path) != PlanName {
		return ""
	}
	if s := StoreOf(path); s != "" {
		return s
	}
	dir := filepath.Dir(path)
	if !strings.HasSuffix(dir, ".plan") {
		return ""
	}
	return dir + ".json"
}

// Validate is the problems of new as an edit of old.
func (v *DocValidator) Validate(_ string, old, new []byte) []structdoc.Problem {
	stored, reopens := v.stored(old)
	pre := ""
	if _, p, _ := planfile.ParsePreamble(string(old)); p != "" {
		pre = p
	}
	_, probs := CheckText(stored, string(new), EditOpts{Preamble: pre,
		Reopens: func(id string) int { return len(reopens[id]) }})
	out := make([]structdoc.Problem, 0, len(probs))
	for _, p := range probs {
		out = append(out, structdoc.Problem{Line: p.Line, Msg: p.Msg})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// stored is the plan the edit is checked against, and its reopens: the
// store's, else the old text's when it is a plan.
func (v *DocValidator) stored(old []byte) (*taskgraph.Graph, map[string][]string) {
	if v.Sidecar != "" {
		if d, ok := ReadFile(v.Sidecar); ok {
			g := d.Graph.Clone()
			return &g, d.Reopens
		}
	}
	if g, _, probs := planfile.ParsePreamble(string(old)); g != nil && len(probs) == 0 {
		return g, nil
	}
	return nil, nil
}
