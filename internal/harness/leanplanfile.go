package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/leanplan"
)

// The lean plan file, <session>.plan/plan.md beside the session file in
// DUN_HOME ($DUN_PLAN in bash; docs/lean.md "Plan file"): dun writes nothing
// into the workspace. The view and edit surface of the session's plan. The
// store is <session>.plan.json (plan.go), which stays authoritative (agreed
// with agentkit): a text is parsed, validated against the stored graph and
// merged into it by id (leanplan.Check); dunctl plan changes the store and
// writes the file. A change made around write and dunctl plan (bash) is checked
// after the call that made it and as each turn begins; one that does not
// validate is put back from the store, with a notice (leanPlanCheck). The
// root's.

// leanPlanDir holds the root's plan file, its preamble and the children's
// reports: <session>.plan/ beside the session file (an in-memory session's
// under the temp dir). Mounted read-write at its own path under --docker.
func (h *Harness) leanPlanDir() string {
	r := h.leanRoot()
	if f := r.cfg.SessionFile; f != "" {
		return strings.TrimSuffix(f, ".jsonl") + ".plan"
	}
	id := r.SessionID()
	if id == "" {
		id = "session"
	}
	return filepath.Join(os.TempDir(), "dun-plans", id)
}

// leanPlanPath is the plan file's path.
func (h *Harness) leanPlanPath() string { return filepath.Join(h.leanPlanDir(), "plan.md") }

// leanPreamblePath keeps the plan file's preamble (free text between "#
// Plan:" and the first step), which the store has no place for.
func (h *Harness) leanPreamblePath() string { return filepath.Join(h.leanPlanDir(), "preamble.md") }

// leanReportPath is where a child's report on step is saved.
func (h *Harness) leanReportPath(step string) string {
	return filepath.Join(h.leanPlanDir(), step+".report.md")
}

// leanSetPreamble keeps pre as the plan's preamble ("" removes it). Caller
// holds the root's lean.mu.
func (r *Harness) leanSetPreamble(pre string) {
	if pre == r.lean.preamble {
		return
	}
	r.lean.preamble = pre
	if pre == "" {
		_ = os.Remove(r.leanPreamblePath())
		return
	}
	_ = writePlanFile(r.leanPreamblePath(), pre+"\n")
}

// leanStored is the stored plan, archived steps too.
func (h *Harness) leanStored() *taskgraph.Graph {
	g := h.leanRoot().planNow().store.full()
	return &g
}

// leanPlanInit writes the plan file from the store (root, at start): a new
// session's is the header and "# Plan:", a resumed one's its steps.
func (h *Harness) leanPlanInit() {
	h.lean.mu.Lock()
	defer h.lean.mu.Unlock()
	if b, err := os.ReadFile(h.leanPreamblePath()); err == nil {
		h.lean.preamble = strings.TrimSpace(string(b))
	}
	text := leanplan.MarkdownWith(h.leanStored(), h.lean.preamble)
	if writePlanFile(h.leanPlanPath(), text) == nil {
		h.lean.lastText = text
	}
}

func writePlanFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, []byte(text), 0o644)
}

// leanSave replaces the stored plan with g (already checked) and, when text
// is "", writes the file from it; else the file is text as written.
// Caller holds the root's lean.mu.
func (r *Harness) leanSave(g *taskgraph.Graph, text string) error {
	err := planStore{r}.Update(context.Background(), func(cur *taskgraph.Graph) error {
		*cur = g.Clone()
		return nil
	})
	if err != nil {
		return err
	}
	if text == "" {
		text = leanplan.MarkdownWith(g, r.lean.preamble)
		if err := writePlanFile(r.leanPlanPath(), text); err != nil {
			return err
		}
	}
	r.lean.lastText = text
	return nil
}

// leanPlanGoal sets the plan's goal from the session's first message, while
// the plan has none and no steps.
func (h *Harness) leanPlanGoal(goal string) {
	if !h.cfg.Lean || h.parent != nil || goal == "" {
		return
	}
	h.lean.mu.Lock()
	defer h.lean.mu.Unlock()
	g := h.leanStored()
	if g.Goal != "" || len(g.Nodes) > 0 {
		return
	}
	g.Goal = headLine(goal, 120)
	_ = h.leanSave(g, "")
}

// leanPlanNow is the stored plan.
func (h *Harness) leanPlanNow() *taskgraph.Graph { return h.leanStored() }

// leanPlanEdit changes the plan with f, validates it against the stored one
// and saves it; on an error nothing changes.
func (h *Harness) leanPlanEdit(f func(*taskgraph.Graph) error) error {
	r := h.leanRoot()
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	cur := r.leanStored()
	next := cur.Clone()
	if err := f(&next); err != nil {
		return err
	}
	if probs := taskgraph.Validate(cur, &next); len(probs) > 0 {
		return leanplan.Problems(probs)
	}
	return r.leanSave(&next, "")
}

// leanPlanWrite is a whole new text for the plan file (the write tool): the
// problems, or nil once it is kept (the file as written).
func (h *Harness) leanPlanWrite(text string) error {
	err := h.leanPlanWriteOnce(text, h.leanWriter())
	if err == nil {
		h.leanRoot().leanSettle()
	}
	return err
}

func (h *Harness) leanPlanWriteOnce(text string, w leanWho) error {
	r := h.leanRoot()
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	g, pre, err := r.leanFileCheck(r.leanStored(), text, w)
	if err != nil {
		return err
	}
	if err := writePlanFile(r.leanPlanPath(), text); err != nil {
		return err
	}
	r.leanSetPreamble(pre)
	return r.leanSave(g, text)
}

// leanFileCheck is leanplan.CheckPreamble, after leanFileGuard (what a file
// edit by w may not change; docs/plan-format.md "Refused edits"). Caller holds
// the root's lean.mu.
func (r *Harness) leanFileCheck(stored *taskgraph.Graph, text string, w leanWho) (*taskgraph.Graph, string, error) {
	g, pre, err := leanplan.CheckPreamble(stored, text)
	g0, pre0, _ := leanplan.ParsePreamble(text)
	if g0 == nil {
		return g, pre, err
	}
	if gerr := leanFileGuard(stored, leanplan.Merge(stored, g0), pre0, r.lean.preamble, w); gerr != nil {
		if err != nil { // the guard's words first (they name the command), then the shape's
			return nil, "", fmt.Errorf("%v\n%v", gerr, err)
		}
		return nil, "", gerr
	}
	return g, pre, err
}

// leanPlanCheck looks at the plan file: a change that validates is kept; one
// that does not is put back from the store, and the notice says what was
// wrong. "" when nothing changed.
func (h *Harness) leanPlanCheck() string {
	r := h.leanRoot()
	if !r.cfg.Lean {
		return ""
	}
	note, changed := r.leanPlanCheckOnce(leanWho{})
	if changed && note == "" {
		r.leanSettle()
	}
	return note
}

// leanPlanCheckChild is leanPlanCheck for a sub-agent's bash call (h is the
// child): a change to the file that a child may not make is put back. The
// root's.
func (h *Harness) leanPlanCheckChild() string {
	r := h.leanRoot()
	if !r.cfg.Lean {
		return ""
	}
	note, _ := r.leanPlanCheckOnce(h.leanWriter())
	return note
}

// leanPlanCheckOnce is leanPlanCheck's look, and whether the file had
// changed. w is who is looked after (a child's bash edit, or the root's).
// The file is read under lean.mu: a read made before the lock could be older
// than a leanSave made since, and its text would be saved over the newer store.
func (r *Harness) leanPlanCheckOnce(w leanWho) (string, bool) {
	p := r.leanPlanPath()
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	b, err := os.ReadFile(p)
	if err == nil && string(b) == r.lean.lastText {
		return "", false
	}
	stored := r.leanStored()
	if err == nil {
		g, pre, cerr := r.leanFileCheck(stored, string(b), w)
		if cerr == nil {
			r.leanSetPreamble(pre)
			if cerr = r.leanSave(g, string(b)); cerr == nil {
				return "", true
			}
		}
		err = cerr
	} else {
		err = fmt.Errorf("the file was removed")
	}
	text := leanplan.MarkdownWith(stored, r.lean.preamble)
	if werr := writePlanFile(p, text); werr != nil {
		return "[plan] " + p + " is not valid and could not be put back: " + werr.Error(), true
	}
	r.lean.lastText = text
	return fmt.Sprintf("[plan] %s was changed outside write and dunctl plan, and the change is not valid, so it was put back "+
		"to the last valid plan. Problems:\n%v\nMake the change again with write or dunctl plan.", p, err), true
}
