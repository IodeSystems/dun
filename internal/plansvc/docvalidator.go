package plansvc

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/structdoc"
)

// DocValidator is the plan file's check on a structure edit (`dun mcp
// structure`, docs/structure-mcp.md "The plan file"): the edited text must
// be a plan (planfile's format and rules), valid against the stored plan
// (taskgraph.Validate), with every status change one the verbs would make
// (planfile.Transitions), and not stale (its rev line older than a change
// it would undo, planfile.Stale). It is what dun's engine checks a file
// edit with (harness fileCheck), less the guard on who may change what
// (fileGuard: dun's fields, a child's step, the preamble), which needs the
// session; the engine still checks the file after the call, as for a
// bash edit, and puts back what it refuses.
type DocValidator struct {
	// Sidecar is the plan's store (<session>.plan.json, SidecarOf). ""
	// or unreadable: the plan the old text holds stands for it.
	Sidecar string
}

// SidecarOf is the store of the plan file at path: <session>.plan.json
// for <session>.plan/plan.md; "" for a file not in that place.
func SidecarOf(path string) string {
	dir := filepath.Dir(path)
	if filepath.Base(path) != "plan.md" || !strings.HasSuffix(dir, ".plan") {
		return ""
	}
	return dir + ".json"
}

// Validate is the problems of new as an edit of old.
func (v *DocValidator) Validate(_ string, old, new []byte) []structdoc.Problem {
	stored := v.stored(old)
	text := string(new)
	if g, _, _ := planfile.ParsePreamble(text); g != nil && stored != nil {
		if stale := planfile.Stale(stored, planfile.Merge(stored, g), text); stale != "" {
			return []structdoc.Problem{{Msg: stale}}
		}
	}
	_, _, err := planfile.CheckPreamble(stored, text)
	if err == nil {
		return nil
	}
	var ps planfile.Problems
	if !errors.As(err, &ps) {
		return []structdoc.Problem{{Msg: err.Error()}}
	}
	out := make([]structdoc.Problem, 0, len(ps))
	for _, p := range ps {
		line := p.Line
		p.Line = 0
		out = append(out, structdoc.Problem{Line: line, Msg: planfile.Problem(p)})
	}
	return out
}

// stored is the plan the edit is checked against: the store's, else the
// old text's when it is a plan.
func (v *DocValidator) stored(old []byte) *taskgraph.Graph {
	if v.Sidecar != "" {
		if d, ok := ReadFile(v.Sidecar); ok {
			g := d.Graph.Clone()
			return &g
		}
	}
	if g, _, probs := planfile.ParsePreamble(string(old)); g != nil && len(probs) == 0 {
		return g
	}
	return nil
}
