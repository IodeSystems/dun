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
// is "", writes the file from it first; else the file is text as written.
// Caller holds the root's lean.mu.
// Each step g changes gets the plan's next rev (leanplan.Stamp), and a text's
// rev line is set to the plan's rev (the file is written again for it). The
// child working a changed step hears it (leanQueueTells).
func (r *Harness) leanSave(g *taskgraph.Graph, text string) error { return r.leanSaveAs(g, text, "") }

// leanSaveAs is leanSave for a change made by the child working step skip
// ("" none): that child is not told of its own change.
func (r *Harness) leanSaveAs(g *taskgraph.Graph, text, skip string) error {
	stored := r.leanStored()
	leanplan.Stamp(stored, g)
	wrote := text == ""
	if wrote {
		text = leanplan.MarkdownWith(g, r.lean.preamble)
	} else if t := leanplan.SetRev(text, leanplan.Rev(g)); t != text {
		text, wrote = t, true
	}
	if wrote {
		if err := writePlanFile(r.leanPlanPath(), text); err != nil {
			return err
		}
	}
	err := planStore{r}.Update(context.Background(), func(cur *taskgraph.Graph) error {
		*cur = g.Clone()
		return nil
	})
	if err != nil {
		if wrote {
			_ = writePlanFile(r.leanPlanPath(), r.lean.lastText)
		}
		return err
	}
	r.lean.lastText = text
	r.leanQueueTells(stored, g, skip)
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
	defer r.leanSendTells() // after the unlock
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	// A change in the file not yet checked (a bash edit) is checked first:
	// written from the store over it, the file would lose it with no word to
	// its writer. The file is looked at again just before it is written
	// (leanSave writes it first), and on a change made meanwhile the edit is
	// made again; a change that lands between that look and the write is
	// still lost (a shell's edit takes no lock).
	for try := 0; ; try++ {
		r.leanPlanCheckLocked(nil)
		cur := r.leanStored()
		next := cur.Clone()
		if err := f(&next); err != nil {
			return err
		}
		if probs := taskgraph.Validate(cur, &next); len(probs) > 0 {
			return leanplan.Problems(probs)
		}
		if b, err := os.ReadFile(r.leanPlanPath()); try < 3 && err == nil && string(b) != r.lean.lastText {
			continue
		}
		return r.leanSave(&next, "")
	}
}

// leanPlanWrite is a whole new text for the plan file (the write tool): the
// problems, or nil once it is kept (the file as written).
func (h *Harness) leanPlanWrite(text string) error { return h.leanPlanWriteWith(text, nil) }

// leanPlanWriteEdit is a write of one part of the plan file (write's old/new
// and section): build makes the whole text from the file as it is, under the
// root's lean.mu, so a change made since the model read the file (a step
// rev'd since) is kept.
func (h *Harness) leanPlanWriteEdit(build func(cur string) (string, error)) error {
	return h.leanPlanWriteWith("", build)
}

func (h *Harness) leanPlanWriteWith(text string, build func(string) (string, error)) error {
	err := h.leanPlanWriteOnce(text, build, h.leanWriter())
	if err == nil {
		h.leanRoot().leanSettle()
	}
	return err
}

func (h *Harness) leanPlanWriteOnce(text string, build func(string) (string, error), w leanWho) error {
	r := h.leanRoot()
	defer r.leanSendTells() // after the unlock
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	// A whole text was made from the file as it was: a change in it not yet
	// checked (another writer's bash) is checked first, and the write is made
	// again on what is there now, so it does not carry that change as w's. A
	// part is put into the file as it is after that check.
	if _, changed := r.leanPlanCheckLocked(nil); changed && build == nil {
		return fmt.Errorf("the plan file was changed meanwhile, outside write (a command's edit: checked now); read it again and make the write again")
	}
	if build != nil {
		cur, err := os.ReadFile(r.leanPlanPath())
		if err != nil {
			return err
		}
		if text, err = build(string(cur)); err != nil {
			return err
		}
	}
	stored := r.leanStored()
	g, pre, err := r.leanFileCheck(stored, text, w)
	if err != nil {
		return err
	}
	save := leanKeptText(stored, text)
	if save != "" {
		if err := writePlanFile(r.leanPlanPath(), save); err != nil {
			return err
		}
	}
	r.leanSetPreamble(pre)
	return r.leanSaveAs(g, save, w.own())
}

// leanKeptText is the text to save for a kept file edit: text as written,
// or "" (written from the plan) when dun's fields were put back into it
// (leanplan.Keep), so the file shows them.
func leanKeptText(stored *taskgraph.Graph, text string) string {
	if leanplan.Kept(stored, text) {
		return ""
	}
	return text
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
	merged := leanplan.Merge(stored, g0)
	if stale := leanplan.Stale(stored, merged, text); stale != "" { // before the rest: they may be its effects
		return nil, "", errors.New(stale)
	}
	if gerr := leanFileGuard(stored, merged, pre0, r.lean.preamble, w); gerr != nil {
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
	note, kept := r.leanPlanCheckOnce(r)
	if kept {
		r.leanSettle()
		if note == "" { // a bash edit that was kept: its warnings
			note = strings.TrimSpace(r.leanLint())
		}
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
	note, _ := r.leanPlanCheckOnce(h)
	return note
}

// leanPlanCheckOnce is leanPlanCheck's look after a call of by's (the root,
// or a child's bash call): the notice, with one put aside for by by another
// check, and whether a change was kept.
func (r *Harness) leanPlanCheckOnce(by *Harness) (string, bool) {
	defer r.leanSendTells() // after the unlock
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	note, changed := r.leanPlanCheckLocked(by)
	kept := changed && note == ""
	if held := r.lean.notes[by]; held != "" {
		delete(r.lean.notes, by)
		note = strings.TrimSpace(held + "\n\n" + note)
	}
	return note, kept
}

// leanPlanCheckLocked looks at the plan file for by (nil: for dun's own
// change, leanPlanEdit) and says whether it had changed. The caller holds the
// root's lean.mu, and the file is read under it: a read made before the lock
// could be older than a leanSave made since, and its text would be saved over
// the newer store.
//
// The file does not say who changed it. A change is checked as each writer
// that could have made it (leanPlanWriters) and kept when one of them may
// make it; else it is put back, and each of them hears it (lean.notes, for
// a writer other than by). So a child's bash edit is a child's edit, whichever
// check finds it first: never taken as the root's.
func (r *Harness) leanPlanCheckLocked(by *Harness) (string, bool) {
	defer r.leanPruneBashing()
	p := r.leanPlanPath()
	b, err := os.ReadFile(p)
	if err == nil && string(b) == r.lean.lastText {
		return "", false
	}
	writers := r.leanPlanWriters(by)
	stored := r.leanStored()
	if err == nil {
		var first error
		for _, w := range writers {
			g, pre, cerr := r.leanFileCheck(stored, string(b), w.leanWriter())
			if cerr == nil {
				r.leanSetPreamble(pre)
				if cerr = r.leanSaveAs(g, leanKeptText(stored, string(b)), w.leanWriter().own()); cerr == nil {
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
	text := leanplan.MarkdownWith(stored, r.lean.preamble)
	var note string
	if werr := writePlanFile(p, text); werr != nil {
		note = "[plan] " + p + " is not valid and could not be put back: " + werr.Error()
	} else {
		r.lean.lastText = text
		note = fmt.Sprintf("[plan] %s was changed outside write and dunctl plan, and the change is not valid, so it was put back "+
			"to the last valid plan. Problems:\n%v\nMake the change again with write or dunctl plan.", p, err)
	}
	for _, w := range writers {
		if w != by {
			if r.lean.notes == nil {
				r.lean.notes = map[*Harness]string{}
			}
			r.lean.notes[w] = note
		}
	}
	return note, true
}

// leanPlanWriters is who could have made a change the check found: by when
// it is a child, and each child with a bash call or job running
// (lean.bashing); the root only when there is none. While a child's bash
// runs, a root's bash edit of the plan file is so checked as the child's:
// put back unless it changes only that child's step details (the root's
// write and dunctl plan are not checked so).
func (r *Harness) leanPlanWriters(by *Harness) []*Harness {
	var ws []*Harness
	if by != nil && by != r {
		ws = append(ws, by)
	}
	for c := range r.lean.bashing {
		if c != by {
			ws = append(ws, c)
		}
	}
	if len(ws) == 0 {
		ws = append(ws, r)
	}
	return ws
}

// leanBashing counts a child's bash call in (d 1) or out (d -1) (root).
func (r *Harness) leanBashing(c *Harness, d int) {
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	if r.lean.bashing == nil {
		r.lean.bashing = map[*Harness]int{}
	}
	r.lean.bashing[c] += d
}

// leanPruneBashing forgets a child with no bash call and no job running,
// after a check: what it changed was seen. Caller holds lean.mu.
func (r *Harness) leanPruneBashing() {
	for c, n := range r.lean.bashing {
		if n <= 0 && len(c.liveJobs()) == 0 {
			delete(r.lean.bashing, c)
		}
	}
}
