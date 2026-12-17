package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
)

// The plan file, <session>.plan/plan.md beside the session file in
// DUN_HOME ($DUN_PLAN in bash; docs/sessions.md "Plan file"): dun writes nothing
// into the workspace. The view and edit surface of the session's plan. The
// store is <session>.plan.json (plan.go), which stays authoritative (agreed
// with agentkit): a text is parsed, validated against the stored graph and
// merged into it by id (planfile.Check); dunctl plan changes the store and
// writes the file. A change made around write and dunctl plan (bash) is checked
// after the call that made it and as each turn begins; one that does not
// validate is put back from the store, with a notice (planCheck). The
// root's.

// planDir holds the root's plan file, its preamble and the children's
// reports: <session>.plan/ beside the session file (an in-memory session's
// under the temp dir). Mounted read-write at its own path under --docker.
func (h *Harness) planDir() string {
	r := h.root()
	if f := r.cfg.SessionFile; f != "" {
		return strings.TrimSuffix(f, ".jsonl") + ".plan"
	}
	id := r.SessionID()
	if id == "" {
		id = "session"
	}
	return filepath.Join(os.TempDir(), "dun-plans", id)
}

// planPath is the plan file's path.
func (h *Harness) planPath() string { return filepath.Join(h.planDir(), "plan.md") }

// preamblePath keeps the plan file's preamble (free text between "#
// Plan:" and the first step), which the store has no place for.
func (h *Harness) preamblePath() string { return filepath.Join(h.planDir(), "preamble.md") }

// reportPath is where a child's report on step is saved.
func (h *Harness) reportPath(step string) string {
	return filepath.Join(h.planDir(), step+".report.md")
}

// setPreamble keeps pre as the plan's preamble ("" removes it). Caller
// holds the root's control.mu.
func (r *Harness) setPreamble(pre string) {
	if pre == r.control.preamble {
		return
	}
	r.control.preamble = pre
	if pre == "" {
		_ = os.Remove(r.preamblePath())
		return
	}
	_ = writePlanFile(r.preamblePath(), pre+"\n")
}

// stored is the stored plan, archived steps too.
func (h *Harness) stored() *taskgraph.Graph {
	g := h.root().planNow().store.Full()
	return &g
}

// planInit writes the plan file from the store (root, at start): a new
// session's is the header and "# Plan:", a resumed one's its steps.
func (h *Harness) planInit() {
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	if b, err := os.ReadFile(h.preamblePath()); err == nil {
		h.control.preamble = strings.TrimSpace(string(b))
	}
	text := planfile.MarkdownWith(h.stored(), h.control.preamble)
	if writePlanFile(h.planPath(), text) == nil {
		h.control.lastText = text
	}
}

func writePlanFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, []byte(text), 0o644)
}

// save replaces the stored plan with g (already checked) and, when text
// is "", writes the file from it first; else the file is text as written.
// Caller holds the root's control.mu.
// Each step g changes gets the plan's next rev (planfile.Stamp), and a text's
// rev line is set to the plan's rev (the file is written again for it). The
// child working a changed step hears it (queueTells).
func (r *Harness) save(g *taskgraph.Graph, text string) error { return r.saveAs(g, text, "") }

// saveAs is save for a change made by the child working step skip
// ("" none): that child is not told of its own change.
func (r *Harness) saveAs(g *taskgraph.Graph, text, skip string) error {
	stored := r.stored()
	if err := r.noRefs(stored, g); err != nil { // a need on another plan, and no dund (xneeds.go)
		return err
	}
	planfile.Stamp(stored, g)
	wrote := text == ""
	if wrote {
		text = planfile.MarkdownWith(g, r.control.preamble)
	} else if t := planfile.SetRev(text, planfile.Rev(g)); t != text {
		text, wrote = t, true
	}
	if wrote {
		if err := writePlanFile(r.planPath(), text); err != nil {
			return err
		}
	}
	err := planStore{r}.Update(context.Background(), func(cur *taskgraph.Graph) error {
		*cur = g.Clone()
		return nil
	})
	if err != nil {
		if wrote {
			_ = writePlanFile(r.planPath(), r.control.lastText)
		}
		return err
	}
	r.control.lastText = text
	r.skillStepsDone(stored, g) // task-mode skill extraction (skillextract.go)
	r.queueTells(stored, g, skip)
	if len(planfile.Unresolved(g)) > 0 {
		go r.resolveLater() // off the lock (xneeds.go)
	}
	return nil
}

// planGoal sets the plan's goal from the session's first message, while
// the plan has none and no steps.
func (h *Harness) planGoal(goal string) {
	if h.parent != nil || goal == "" {
		return
	}
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	g := h.stored()
	if g.Goal != "" || len(g.Nodes) > 0 {
		return
	}
	g.Goal = headLine(goal, 120)
	_ = h.save(g, "")
}

// currentPlan is the stored plan.
func (h *Harness) currentPlan() *taskgraph.Graph { return h.stored() }

// planEdit changes the plan with f, validates it against the stored one
// and saves it; on an error nothing changes.
func (h *Harness) planEdit(f func(*taskgraph.Graph) error) error {
	r := h.root()
	defer r.sendTells() // after the unlock
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	// A change in the file not yet checked (a bash edit) is checked first:
	// written from the store over it, the file would lose it with no word to
	// its writer. The file is looked at again just before it is written
	// (save writes it first), and on a change made meanwhile the edit is
	// made again; a change that lands between that look and the write is
	// still lost (a shell's edit takes no lock).
	for try := 0; ; try++ {
		r.planCheckLocked(nil)
		cur := r.stored()
		next := cur.Clone()
		if err := f(&next); err != nil {
			return err
		}
		if probs := taskgraph.Validate(cur, &next); len(probs) > 0 {
			return planfile.Problems(probs)
		}
		if b, err := os.ReadFile(r.planPath()); try < 3 && err == nil && string(b) != r.control.lastText {
			continue
		}
		return r.save(&next, "")
	}
}

// planWrite is a whole new text for the plan file (the write tool): the
// problems, or nil once it is kept (the file as written).
func (h *Harness) planWrite(text string) error { return h.planWriteWith(text, nil) }

// planWriteEdit is a write of one part of the plan file (write's old/new
// and section): build makes the whole text from the file as it is, under the
// root's control.mu, so a change made since the model read the file (a step
// rev'd since) is kept.
func (h *Harness) planWriteEdit(build func(cur string) (string, error)) error {
	return h.planWriteWith("", build)
}

func (h *Harness) planWriteWith(text string, build func(string) (string, error)) error {
	err := h.planWriteOnce(text, build, h.writer())
	if err == nil {
		h.root().settlePlan()
	}
	return err
}

func (h *Harness) planWriteOnce(text string, build func(string) (string, error), w who) error {
	r := h.root()
	defer r.sendTells() // after the unlock
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	// A whole text was made from the file as it was: a change in it not yet
	// checked (another writer's bash) is checked first, and the write is made
	// again on what is there now, so it does not carry that change as w's. A
	// part is put into the file as it is after that check.
	if _, changed := r.planCheckLocked(nil); changed && build == nil {
		return fmt.Errorf("the plan file was changed meanwhile, outside write (a command's edit: checked now); read it again and make the write again")
	}
	if build != nil {
		cur, err := os.ReadFile(r.planPath())
		if err != nil {
			return err
		}
		if text, err = build(string(cur)); err != nil {
			return err
		}
	}
	stored := r.stored()
	g, pre, err := r.fileCheck(stored, text, w)
	if err != nil {
		return err
	}
	save := keptText(stored, text)
	if save != "" {
		if err := writePlanFile(r.planPath(), save); err != nil {
			return err
		}
	}
	r.setPreamble(pre)
	return r.saveAs(g, save, w.own())
}

// keptText is the text to save for a kept file edit: text as written,
// or "" (written from the plan) when dun's fields were put back into it
// (planfile.Keep), so the file shows them.
func keptText(stored *taskgraph.Graph, text string) string {
	if planfile.Kept(stored, text) {
		return ""
	}
	return text
}

// fileCheck is planfile.CheckPreamble, after fileGuard (what a file
// edit by w may not change; docs/plan-format.md "Refused edits"). Caller holds
// the root's control.mu.
func (r *Harness) fileCheck(stored *taskgraph.Graph, text string, w who) (*taskgraph.Graph, string, error) {
	g, pre, err := planfile.CheckPreamble(stored, text)
	g0, pre0, _ := planfile.ParsePreamble(text)
	if g0 == nil {
		return g, pre, err
	}
	merged := planfile.Merge(stored, g0)
	if stale := planfile.Stale(stored, merged, text); stale != "" { // before the rest: they may be its effects
		return nil, "", errors.New(stale)
	}
	if gerr := fileGuard(stored, merged, pre0, r.control.preamble, w); gerr != nil {
		if err != nil { // the guard's words first (they name the command), then the shape's
			return nil, "", fmt.Errorf("%v\n%v", gerr, err)
		}
		return nil, "", gerr
	}
	return g, pre, err
}

// planCheck looks at the plan file: a change that validates is kept; one
// that does not is put back from the store, and the notice says what was
// wrong. "" when nothing changed.
func (h *Harness) planCheck() string {
	r := h.root()
	note, kept := r.planCheckOnce(r)
	if kept {
		r.settlePlan()
		if note == "" { // a bash edit that was kept: its warnings
			note = strings.TrimSpace(r.lint())
		}
	}
	return note
}

// planCheckChild is planCheck for a sub-agent's bash call (h is the
// child): a change to the file that a child may not make is put back. The
// root's.
func (h *Harness) planCheckChild() string {
	r := h.root()
	note, _ := r.planCheckOnce(h)
	return note
}

// planCheckOnce is planCheck's look after a call of by's (the root,
// or a child's bash call): the notice, with one put aside for by by another
// check, and whether a change was kept.
func (r *Harness) planCheckOnce(by *Harness) (string, bool) {
	defer r.sendTells() // after the unlock
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	note, changed := r.planCheckLocked(by)
	kept := changed && note == ""
	if held := r.control.notes[by]; held != "" {
		delete(r.control.notes, by)
		note = strings.TrimSpace(held + "\n\n" + note)
	}
	return note, kept
}

// planCheckLocked looks at the plan file for by (nil: for dun's own
// change, planEdit) and says whether it had changed. The caller holds the
// root's control.mu, and the file is read under it: a read made before the lock
// could be older than a save made since, and its text would be saved over
// the newer store.
//
// The file does not say who changed it. A change is checked as each writer
// that could have made it (planWriters) and kept when one of them may
// make it; else it is put back, and each of them hears it (control.notes, for
// a writer other than by). So a child's bash edit is a child's edit, whichever
// check finds it first: never taken as the root's.
func (r *Harness) planCheckLocked(by *Harness) (string, bool) {
	defer r.pruneBashing()
	p := r.planPath()
	b, err := os.ReadFile(p)
	if err == nil && string(b) == r.control.lastText {
		return "", false
	}
	writers := r.planWriters(by)
	stored := r.stored()
	if err == nil {
		var first error
		for _, w := range writers {
			g, pre, cerr := r.fileCheck(stored, string(b), w.writer())
			if cerr == nil {
				r.setPreamble(pre)
				if cerr = r.saveAs(g, keptText(stored, string(b)), w.writer().own()); cerr == nil {
					return "", true
				}
			}
			if first == nil {
				first = cerr
			}
		}
		err = first
	} else {
		err = fmt.Errorf("the file was removed")
	}
	text := planfile.MarkdownWith(stored, r.control.preamble)
	var note string
	if werr := writePlanFile(p, text); werr != nil {
		note = "[plan] " + p + " is not valid and could not be put back: " + werr.Error()
	} else {
		r.control.lastText = text
		note = fmt.Sprintf("[plan] %s was changed outside write and dunctl plan, and the change is not valid, so it was put back "+
			"to the last valid plan. Problems:\n%v\nMake the change again with write or dunctl plan.", p, err)
	}
	for _, w := range writers {
		if w != by {
			if r.control.notes == nil {
				r.control.notes = map[*Harness]string{}
			}
			r.control.notes[w] = note
		}
	}
	return note, true
}

// planWriters is who could have made a change the check found: by when
// it is a child, and each child with a bash call or job running
// (control.bashing); the root only when there is none. While a child's bash
// runs, a root's bash edit of the plan file is so checked as the child's:
// put back unless it changes only that child's step details (the root's
// write and dunctl plan are not checked so).
func (r *Harness) planWriters(by *Harness) []*Harness {
	var ws []*Harness
	if by != nil && by != r {
		ws = append(ws, by)
	}
	for c := range r.control.bashing {
		if c != by {
			ws = append(ws, c)
		}
	}
	if len(ws) == 0 {
		ws = append(ws, r)
	}
	return ws
}

// bashing counts a child's bash call in (d 1) or out (d -1) (root).
func (r *Harness) bashing(c *Harness, d int) {
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	if r.control.bashing == nil {
		r.control.bashing = map[*Harness]int{}
	}
	r.control.bashing[c] += d
}

// pruneBashing forgets a child with no bash call and no job running,
// after a check: what it changed was seen. Caller holds control.mu.
func (r *Harness) pruneBashing() {
	for c, n := range r.control.bashing {
		if n <= 0 && len(c.liveJobs()) == 0 {
			delete(r.control.bashing, c)
		}
	}
}
