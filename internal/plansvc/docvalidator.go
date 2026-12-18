package plansvc

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/structdoc"
)

// DocValidator is the plan file's check on a structure edit (`dun mcp
// structure`, docs/structure-mcp.md "The plan file"): CheckText, the one
// ratchet every edit of a plan file goes through (the watcher's on a save,
// the engine's write tool and its bash put-back, dunctl's), against the
// stored plan, then the two halves of Service.check that need a host:
// the root rule on each move (Guard), and the done-when check of each
// step the new text closes (CloseCheck, on Runner). It knows no writer, so
// it checks as an agent's edit (an answer is the person's, and refused
// here); the host still checks the file after the call and keeps or
// reports what it finds. A host with no Store still runs this, and keeps
// what the text makes: MountDocs' AfterWrite calls MergeStore, so the plan
// store holds the edit whether or not an engine is there to apply it.
type DocValidator struct {
	// Sidecar is the plan's store (SidecarOf). "" or unreadable: the plan
	// the old text holds stands for it.
	Sidecar string
	// Runner runs a done-when command, in the root the host works in
	// (ShellRunner). Nil: this host runs no checks, so a close of a step
	// whose done when names a command is refused, as EditOpts.NoChecks.
	Runner Runner
	// Guard refuses moving step n to to (plansvc.Guard, the root rule);
	// nil: nothing refused.
	Guard func(plan string, n *taskgraph.Node, to taskgraph.Status) error
	// PlanID is the plan's id, for the guard and the check's flight key
	// ("" the host's one plan).
	PlanID string
	// Timeout bounds a done-when check (0: DefaultCheckTimeout).
	Timeout time.Duration

	flights Flights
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

// MountDocs is the documents under root, with planFile ("" none) allowed
// as "$DUN_PLAN" and every edit of it checked by DocValidator: the
// done-when command runs in root, the root rule by the plan's own root
// step. One validator, every host that serves an edit (`dun mcp structure`
// on stdio, the ACP gateway's mount): the ratchet is the same wherever a
// plan file is written by address.
func MountDocs(root, planFile string) (*structdoc.Docs, error) {
	docs, err := structdoc.New(root)
	if err != nil || planFile == "" {
		return docs, err
	}
	real, err := docs.Allow("$DUN_PLAN", planFile)
	if err != nil {
		// A session's plan file is written at its start; one not there
		// yet is no reason to serve nothing.
		return docs, nil
	}
	docs.Register(func(p string) bool { return p == real }, &DocValidator{
		Sidecar: SidecarOf(real),
		Runner:  ShellRunner(root),
		Guard:   Guard(PlanRoot(real)),
	})
	// The host's half after the write: the store holds what the file
	// holds, so a host with no engine (no watcher, no Service) keeps its
	// plan current when an agent edits the file by address.
	docs.AfterWrite(func(p string, _, next []byte) error {
		if p != real {
			return nil
		}
		return MergeStore(real, string(next))
	})
	return docs, nil
}

// MergeStore merges text, the plan file's new content, into the store
// SidecarOf names, and writes it: the store holds what the file holds
// (docs/structure-mcp.md "The plan file"). A host with no engine — no
// plansvc.Service, no watcher applying the save — has nothing else to keep
// its plan current, and this is the whole of it: the moves are recorded
// (reopens, as ApplyText keeps them) and the graph and preamble are the
// text's, merged into the store by planfile.Merge inside CheckText.
//
// The pure ratchet runs again here, on the store as it is now: an edit this
// host refused never reaches the merge, and a file another writer changed in
// between is merged as it stands or not at all. Its problems are returned,
// not swallowed — the file is written by then, and the caller names them in
// the edit's answer.
// nil when the file names no store (SidecarOf ""), the plan the text holds
// standing for one.
func MergeStore(planFile, text string) error {
	sidecar := SidecarOf(planFile)
	if sidecar == "" {
		return nil
	}
	d, ok := ReadFile(sidecar)
	if !ok {
		d = Data{} // no store yet: the text is the plan
	}
	stored := d.Graph.Clone()
	once := map[string]int{}
	for k, v := range d.Reopens {
		once[k] = len(v)
	}
	ck, probs := CheckText(&stored, text, EditOpts{Preamble: d.Preamble,
		Reopens: func(id string) int { return once[id] }})
	if len(probs) > 0 {
		return ProblemsError(probs)
	}
	for _, m := range ck.Moves {
		if m.From != taskgraph.Done || m.To == taskgraph.Done || m.To == taskgraph.Dropped {
			continue
		}
		why := m.Why
		if why == "" {
			why = "reopened in the plan file"
		}
		if d.Reopens == nil {
			d.Reopens = map[string][]string{}
		}
		d.Reopens[m.ID] = append(d.Reopens[m.ID], why)
	}
	// No planfile.Stamp: the revision lives in the file's rev line, which
	// an edit by address does not write, so stamping the store would make
	// its rev outrun the text's and refuse the agent's next edit as stale.
	d.Graph, d.Preamble = *ck.Graph, ck.Preamble
	return WriteFile(sidecar, d)
}

// PlanRoot is the root step of the plan at path, read when asked: the
// store's when it is kept, else the plan file's own text.
func PlanRoot(path string) func(string) string {
	sidecar := SidecarOf(path)
	return func(string) string {
		if sidecar != "" {
			if d, ok := ReadFile(sidecar); ok {
				return RootStep(&d.Graph)
			}
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		g, _, probs := planfile.ParsePreamble(string(b))
		if g == nil || len(probs) > 0 {
			return ""
		}
		return RootStep(g)
	}
}

// hostChecks is the half of Service.check that needs no Store: the root
// rule on each move, and the done-when check of each step new closes. A
// failing check refuses the move like any other problem, so the edit
// leaves the step as it was. heads is a step's line in new, for the
// problem's line.
func (v *DocValidator) hostChecks(ck CheckedEdit, heads map[string]int) []Problem {
	if v.Guard == nil && v.Runner == nil {
		return nil
	}
	timeout := v.Timeout
	if timeout <= 0 {
		timeout = DefaultCheckTimeout
	}
	ctx := context.Background()
	var probs []Problem
	for _, m := range ck.Moves {
		line := heads[m.ID]
		n := ck.Graph.Get(m.ID)
		if v.Guard != nil {
			if err := v.Guard(v.PlanID, n, m.To); err != nil {
				probs = append(probs, Problem{Line: line, Step: m.ID, Msg: err.Error()})
			}
		}
		if m.To != taskgraph.Done || v.Runner == nil {
			continue
		}
		if _, err := CloseCheck(ctx, &v.flights, FlightKey(v.PlanID, m.ID), v.Runner, n, timeout, nil); err != nil {
			probs = append(probs, Problem{Line: line, Step: m.ID, Msg: err.Error()})
		}
	}
	return dedupe(probs)
}

// Validate is the problems of new as an edit of old.
func (v *DocValidator) Validate(_ string, old, new []byte) []structdoc.Problem {
	stored, reopens := v.stored(old)
	pre := ""
	if _, p, _ := planfile.ParsePreamble(string(old)); p != "" {
		pre = p
	}
	ck, probs := CheckText(stored, string(new), EditOpts{Preamble: pre, NoChecks: v.Runner == nil,
		Reopens: func(id string) int { return len(reopens[id]) }})
	if len(probs) == 0 {
		heads := map[string]int{}
		for _, sp := range planfile.Spans(string(new)) {
			if _, ok := heads[sp.ID]; !ok {
				heads[sp.ID] = sp.Start
			}
		}
		probs = v.hostChecks(ck, heads)
	}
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
