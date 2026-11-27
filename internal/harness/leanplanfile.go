package harness

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/leanplan"
)

// The lean plan file, .dun/plans/<session>.md in the workspace (docs/lean.md
// "Plan file"). The root's: a child reads it, the parent changes it. Every
// write is checked against the last valid plan before it is saved (write,
// dun plan); a change made around that (bash) is checked after the call
// that made it and, when invalid, reverted with a notice (leanPlanCheck).

// leanPlanPath is the plan file's path.
func (h *Harness) leanPlanPath() string {
	r := h.leanRoot()
	id := r.SessionID()
	if id == "" {
		id = "session"
	}
	return filepath.Join(r.Workspace(), ".dun", "plans", id+".md")
}

// leanPlanInit reads the plan file, or creates it with the header (root,
// at start). A file that does not validate is kept as it is and the empty
// plan is the last valid one: the first change replaces it.
func (h *Harness) leanPlanInit() {
	p := h.leanPlanPath()
	h.lean.mu.Lock()
	defer h.lean.mu.Unlock()
	if b, err := os.ReadFile(p); err == nil {
		if pl, err := leanplan.Check(nil, string(b)); err == nil {
			h.lean.last, h.lean.lastText = pl, string(b)
			return
		}
		h.lean.last = leanplan.New("")
		h.lean.lastText = string(b)
		return
	}
	pl := leanplan.New("")
	_ = writePlanFile(p, pl.Markdown())
	h.lean.last, h.lean.lastText = pl, pl.Markdown()
}

func writePlanFile(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return fsutil.WriteAtomic(path, []byte(text), 0o644)
}

// leanPlanGoal sets the plan's goal from the session's first message, while
// the plan has none.
func (h *Harness) leanPlanGoal(goal string) {
	r := h.leanRoot()
	if !r.cfg.Lean || r != h {
		return
	}
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	if r.lean.last == nil || r.lean.last.Goal() != "" || len(r.lean.last.Steps) > 0 || goal == "" {
		return
	}
	pl := leanplan.New(headLine(goal, 120))
	if err := writePlanFile(r.leanPlanPath(), pl.Markdown()); err == nil {
		r.lean.last, r.lean.lastText = pl, pl.Markdown()
	}
}

// leanPlanNow is the last valid plan (a copy is not needed: callers read).
func (h *Harness) leanPlanNow() *leanplan.Plan {
	r := h.leanRoot()
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	if r.lean.last == nil {
		return leanplan.New("")
	}
	return r.lean.last
}

// leanPlanEdit changes the plan with f, validates it against the last
// valid one and saves it; on an error nothing changes.
func (h *Harness) leanPlanEdit(f func(*leanplan.Plan) error) error {
	r := h.leanRoot()
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	cur := r.lean.last
	if cur == nil {
		cur = leanplan.New("")
	}
	next, _ := leanplan.ParseMarkdown(cur.Markdown()) // a copy to change
	if err := f(next); err != nil {
		return err
	}
	text := next.Markdown()
	checked, err := leanplan.Check(cur, text)
	if err != nil {
		return err
	}
	if err := writePlanFile(r.leanPlanPath(), text); err != nil {
		return err
	}
	r.lean.last, r.lean.lastText = checked, text
	return nil
}

// leanPlanWrite is a whole new text for the plan file (the write tool): the
// problems, or nil once it is saved.
func (h *Harness) leanPlanWrite(text string) error {
	r := h.leanRoot()
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	pl, err := leanplan.Check(r.lean.last, text)
	if err != nil {
		return err
	}
	if err := writePlanFile(r.leanPlanPath(), text); err != nil {
		return err
	}
	r.lean.last, r.lean.lastText = pl, text
	return nil
}

// leanPlanCheck looks at the plan file after a call: a change that
// validates becomes the plan; one that does not is reverted to the last
// valid plan, and the notice says what was wrong. "" when nothing changed.
func (h *Harness) leanPlanCheck() string {
	r := h.leanRoot()
	if !r.cfg.Lean {
		return ""
	}
	p := r.leanPlanPath()
	b, err := os.ReadFile(p)
	r.lean.mu.Lock()
	defer r.lean.mu.Unlock()
	if err == nil && string(b) == r.lean.lastText {
		return ""
	}
	if err == nil {
		if pl, cerr := leanplan.Check(r.lean.last, string(b)); cerr == nil {
			r.lean.last, r.lean.lastText = pl, string(b)
			return ""
		} else {
			err = cerr
		}
	} else {
		err = fmt.Errorf("the file was removed")
	}
	if r.lean.last == nil {
		return ""
	}
	text := r.lean.last.Markdown()
	if werr := writePlanFile(p, text); werr != nil {
		return "[plan] " + p + " is not valid and could not be put back: " + werr.Error()
	}
	r.lean.lastText = text
	return fmt.Sprintf("[plan] %s was changed outside write and dun plan, and the change is not valid, so it was put back "+
		"to the last valid plan. Problems:\n%v\nMake the change again with write or dun plan.", p, err)
}
