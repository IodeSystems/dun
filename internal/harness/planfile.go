package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// The plan file, plan.md in the session's directory, ~/.dun/acp/dun-<id>/
// ($DUN_PLAN in bash; plansvc.SessionDir; docs/sessions.md "The session
// directory"), the same place every ACP agent's is; an in-memory session's
// is in its plan dir. dun writes nothing into the workspace. Its contents
// block (planfile.ContentsFor) is written with it. The view and edit surface of the session's plan. The
// store is <session>.plan.json (plan.go), which stays authoritative (agreed
// with agentkit): a text is parsed, validated against the stored graph and
// merged into it by id (planfile.Check); dunctl plan changes the store and
// writes the file. A change made around write and dunctl plan (bash) is checked
// after the call that made it and as each turn begins; one that does not
// validate is put back from the store, with a notice (planCheck). The
// root's.

// planDir holds the root's plan file, its preamble and the children's
// reports: <session>.plan/ beside the session file (an in-memory session's
// under the temp dir), <session>.plan.cN/ for a later conversation, so
// its reports and preamble are not the cleared conversation's.
// Mounted read-write at its own path under --docker.
func (h *Harness) planDir() string {
	r := h.root()
	if f := r.cfg.SessionFile; f != "" {
		base := strings.TrimSuffix(f, ".jsonl") + ".plan"
		if s := plansvc.ConversationSuffix(r.ConversationID()); s != "" {
			return base + "." + s
		}
		return base
	}
	id := r.SessionID()
	if id == "" {
		id = "session"
	}
	if s := plansvc.ConversationSuffix(r.ConversationID()); s != "" {
		return filepath.Join(os.TempDir(), "dun-plans", id+"."+s)
	}
	return filepath.Join(os.TempDir(), "dun-plans", id)
}

// planPath is the plan file's path: plan.md in the session's directory
// (dun-<id>); an in-memory session's, in its plan dir. Beside it, the
// path of its store (plansvc.StoreName).
func (h *Harness) planPath() string {
	if f := h.root().cfg.SessionFile; f != "" {
		return planFileOfConversation(f, h.root().ConversationID())
	}
	return filepath.Join(h.planDir(), "plan.md")
}

// planFileOf is the plan file of the session in sessionFile: the
// first conversation's.
func planFileOf(sessionFile string) string {
	return planFileOfConversation(sessionFile, "")
}

// planFileOfConversation is conversation conv's plan file of the
// session in sessionFile: dun-<id>/plan.md for the first
// conversation, dun-<id>/cN/plan.md for a later one, so a successor
// conversation's artifacts are not the cleared conversation's.
func planFileOfConversation(sessionFile, conv string) string {
	id := strings.TrimSuffix(filepath.Base(sessionFile), ".jsonl")
	dir := plansvc.DunSessionDir("", id)
	if s := plansvc.ConversationSuffix(conv); s != "" {
		dir = filepath.Join(dir, s)
	}
	return filepath.Join(dir, plansvc.PlanName)
}

// sessionDir is the plan file's directory.
func (h *Harness) sessionDir() string { return filepath.Dir(h.planPath()) }

// withContents is text (the plan file's, any block in it ignored) with
// the contents block for g first.
func withContents(text string, g *taskgraph.Graph, errs []planfile.ContentsError) string {
	return planfile.WithContents(text, g, errs)
}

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
	g := h.stored()
	text := withContents(planfile.MarkdownWith(g, h.control.preamble), g, nil)
	if writePlanFile(h.planPath(), text) == nil {
		h.control.lastText = text
	}
	if f := h.cfg.SessionFile; f != "" {
		_ = plansvc.WriteStorePointer(h.sessionDir(), PlanFileForConversation(f, h.ConversationID()))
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
	raised := planfile.Raise(g) // a need raises a low-priority step (planfile priority.go)
	if r.lowFrom(stored, g) || len(raised) > 0 {
		text = "" // the file is written from g: a text's priority: low would lower it again
	}
	planfile.Stamp(stored, g)
	wrote := text == ""
	if wrote {
		text = planfile.MarkdownWith(g, r.control.preamble)
	} else if t := planfile.SetRev(text, planfile.Rev(g)); t != text {
		text, wrote = t, true
	}
	if t := withContents(text, g, nil); t != text {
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
	for _, x := range raised {
		r.Tell(plansvc.RaisedNotice("", x.Step, x.Title, "step "+x.By))
	}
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
func (h *Harness) planWrite(text string) error {
	return h.planWriteWith(context.Background(), text, nil)
}

// planWriteCtx is planWrite for a call: its closes' checks run under ctx,
// so the call's end kills them.
func (h *Harness) planWriteCtx(ctx context.Context, text string) error {
	return h.planWriteWith(ctx, text, nil)
}

// planWriteEdit is a write of one part of the plan file (write's old/new
// and section): build makes the whole text from the file as it is, under the
// root's control.mu, so a change made since the model read the file (a step
// rev'd since) is kept.
func (h *Harness) planWriteEdit(ctx context.Context, build func(cur string) (string, error)) error {
	return h.planWriteWith(ctx, "", build)
}

func (h *Harness) planWriteWith(ctx context.Context, text string, build func(string) (string, error)) error {
	err := h.planWriteOnce(text, build, h.writer())
	if err == nil {
		h.root().settlePlan()
		if note := h.root().runMoves(ctx); note != "" {
			h.root().control.mu.Lock()
			h.root().control.moveNote = note
			h.root().control.mu.Unlock()
		}
	}
	return err
}

// takeMoveNote is what the verbs said of the last write's closes, drops
// and reopens ("" none), once.
func (h *Harness) takeMoveNote() string {
	r := h.root()
	r.control.mu.Lock()
	defer r.control.mu.Unlock()
	n := r.control.moveNote
	r.control.moveNote = ""
	return n
}

// runMoves makes a file edit's closes, drops and reopens with the verbs
// (plansvc's SetStatus and Reopen): the done-when check runs, the records
// are kept, a reopened step goes back to its worker. A refused one leaves
// its step as it was, and says why. A start becomes the model's own step.
// A close's check runs under ctx (the call that made the edit). The
// root's; control.mu is not held.
func (r *Harness) runMoves(ctx context.Context) string {
	r.control.mu.Lock()
	moves := r.control.moves
	r.control.moves = nil
	r.control.mu.Unlock()
	var out []string
	for _, m := range moves {
		var res string
		var err error
		switch {
		case m.Why == delegateMove:
			res, err = r.delegateStep(m.ID)
		case m.Why == askMove:
			if res = r.planFileAsk(m.ID); res == "" {
				continue
			}
		case m.Why == startMove:
			// The model's start: a step dun gave it goes back to todo, and
			// this one is its own (advance.go).
			if n := r.currentPlan().Get(m.ID); n != nil && n.Status == taskgraph.Doing && !childOwned(n) && !r.stepHasChild(m.ID) {
				r.startByModel(m.ID)
				r.settlePlan()
			}
			continue
		case m.To == taskgraph.Done || m.To == taskgraph.Dropped:
			res, err = r.planVerbs().SetStatus(ctx, plansvc.StatusArgs{ID: m.ID, To: m.To, Why: m.Why, CheckTimeout: checkTimeoutDefault()})
		default: // a reopen
			why := m.Why
			if why == "" {
				why = "reopened in the plan file"
			}
			res, err = r.reopen(m.ID, why)
		}
		if err != nil && m.Why == delegateMove {
			res = fmt.Sprintf("[plan] step %s was not delegated: %v", m.ID, err)
		} else if err != nil {
			res = fmt.Sprintf("[plan] step %s stays %s: %v", m.ID, m.From, err)
		}
		out = append(out, res)
	}
	return strings.Join(out, "\n")
}

// delegateStep hands step id to a new owner (its delegate: spawn line):
// a plan of its title, done when and body, in its folder with its budget,
// whose root the step needs (delegateSpawn's For); the line then names the
// owner. The step's agent: line goes with it (planfile.DelegateAgent: on a
// delegated step the field names the owner's agent), which delegateSpawn
// refuses when it is not dun's own — dun's owners are dun, so an agent it
// cannot run is refused with a word, not dropped in silence.
func (r *Harness) delegateStep(id string) (string, error) {
	n := r.currentPlan().Get(id)
	if n == nil {
		return "", fmt.Errorf("no step %s", id)
	}
	out, err := r.delegateSpawn(context.Background(), plansvc.DelegateOpts{Title: n.Title, DoneWhen: n.DoneWhen, Body: plansvc.DelegatedBody(n),
		Agent: planfile.DelegateAgent(n), Folder: planfile.Meta(n, planfile.MetaFolder),
		Budget: planfile.Meta(n, planfile.MetaBudget), For: id})
	if err != nil {
		return "", err
	}
	owner := ""
	for _, ref := range planfile.XNeeds(r.currentPlan().Get(id)) {
		if a, err := proto.ParseAddress(ref); err == nil && a.Step == plansvc.DelegatedStep && strings.Contains(out, a.PlanID()) {
			owner = a.PlanID()
		}
	}
	if owner != "" {
		_ = r.planEdit(func(g *taskgraph.Graph) error {
			planfile.SetMeta(g.Get(id), planfile.MetaDelegate, owner)
			return nil
		})
	}
	return "[plan] step " + id + ": " + out, nil
}

// verbMove: a move a file edit makes through the verbs (runMoves), not
// by itself: a close, a drop, a reopen (of a done step, or of one a child
// works sent back with a reason).
func verbMove(stored *taskgraph.Graph, m plansvc.Move) bool {
	if m.To == taskgraph.Done || m.To == taskgraph.Dropped || m.From == taskgraph.Done {
		return true
	}
	s := stored.Get(m.ID)
	return m.From == taskgraph.Doing && m.To == taskgraph.Todo && s != nil && childOwned(s)
}

// heldBack is g with the verb moves' steps as stored has them: the edit
// keeps the rest, and the verbs make those (runMoves).
func heldBack(stored, g *taskgraph.Graph, moves []plansvc.Move) (*taskgraph.Graph, []plansvc.Move) {
	var held []plansvc.Move
	for _, m := range moves {
		if !verbMove(stored, m) {
			continue
		}
		n, s := g.Get(m.ID), stored.Get(m.ID)
		if n == nil {
			continue
		}
		if s == nil { // a new step, closed: added as todo, then closed
			n.Status, n.Account, n.Why = taskgraph.Todo, "", ""
			m.From = taskgraph.Todo
		} else {
			n.Status, n.Account, n.Why = s.Status, s.Account, s.Why
			n.ClosedAt, n.ClosedBy = s.ClosedAt, s.ClosedBy
		}
		held = append(held, m)
	}
	return g, held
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
	g, pre, moves, err := r.fileCheck(stored, text, w)
	if err != nil {
		return err
	}
	save := keptText(stored, text)
	if len(moves) > 0 || plansvc.Unblocked(stored, g) {
		save = "" // the held-back steps as they are, a block's fields gone: written from the plan
	}
	r.control.moves = append(r.control.moves, moves...)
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

// fileCheck is the plan file's ratchet (plansvc.CheckText, the one every
// edit of a plan file goes through) for an edit by w: the plan to keep,
// with its closes, drops and reopens held back for the verbs (runMoves),
// its preamble, those moves, or every problem with its line. Caller holds
// the root's control.mu.
func (r *Harness) fileCheck(stored *taskgraph.Graph, text string, w who) (*taskgraph.Graph, string, []plansvc.Move, error) {
	ck, probs := plansvc.CheckText(stored, text, plansvc.EditOpts{Preamble: r.control.preamble, Child: w.child, Step: w.step,
		Reopens: func(id string) int { return len(r.stat(id).reopens) }, NoStart: r.conductOn()})
	if len(probs) > 0 {
		return nil, "", nil, plansvc.ProblemsError(probs)
	}
	g, moves := heldBack(stored, ck.Graph, ck.Moves)
	for _, m := range ck.Moves { // a start: the model's choice wins (runMoves)
		if m.To == taskgraph.Doing && !verbMove(stored, m) && !w.child {
			moves = append(moves, plansvc.Move{ID: m.ID, From: m.From, To: m.To, Why: startMove})
		}
	}
	var bad []plansvc.Problem
	for _, n := range g.Nodes { // delegate: spawn, new: made once the save is kept (runMoves)
		if planfile.Delegated(n) && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
			if s := stored.Get(n.ID); s == nil || !planfile.Delegated(s) {
				moves = append(moves, plansvc.Move{ID: n.ID, From: n.Status, To: n.Status, Why: delegateMove})
			}
		}
		// An ask written in the file (ask:, a proposal), new or changed on
		// a step blocked by you: kept by dund once the save is (runMoves).
		// What the person is shown (the options, the document, the images)
		// is checked first: a bad one refuses the save, as the gateway's
		// does (plansvc's Service.check).
		if k := planfile.AskKey(n); k != "" && plansvc.AsksPerson(n) && !w.child {
			if s := stored.Get(n.ID); s == nil || planfile.AskKey(s) != k || !plansvc.AsksPerson(s) {
				if _, err := plansvc.StepAsk(n, r.cfg.Workspace, r.planAskRoots()); err != nil {
					bad = append(bad, plansvc.Problem{Step: n.ID, Msg: "step " + n.ID + "'s ask: " + err.Error()})
					continue
				}
				moves = append(moves, plansvc.Move{ID: n.ID, From: n.Status, To: n.Status, Why: askMove})
			}
		}
	}
	if len(bad) > 0 {
		for i, p := range bad {
			for _, sp := range planfile.Spans(text) {
				if sp.ID == p.Step {
					bad[i].Line = sp.Start
					break
				}
			}
		}
		return nil, "", nil, plansvc.ProblemsError(bad)
	}
	return g, ck.Preamble, moves, nil
}

// delegateMove marks a Move that is a step's delegate: spawn (runMoves);
// askMove one that is an ask written in the file (planFileAsk); startMove
// a start the model wrote (startByModel).
const (
	delegateMove = "\x00delegate"
	askMove      = "\x00ask"
	startMove    = "\x00start"
)

// planFileAsk hands the ask written on step id's fields (an ask: line, a
// proposal) to dund; "" when it was kept.
func (r *Harness) planFileAsk(id string) string {
	cur := r.currentPlan()
	n := cur.Get(id)
	if n == nil || !plansvc.AsksPerson(n) {
		return "" // moved on since
	}
	link, _ := r.cfg.Peers.(PlanAskLink)
	if link == nil {
		return fmt.Sprintf("[plan] step %s's ask reaches nobody: this session runs without dund, so nothing keeps it. Ask with dunctl ask, or block the step on someone else", id)
	}
	ask, err := plansvc.StepAsk(n, r.cfg.Workspace, r.planAskRoots())
	if err != nil {
		return fmt.Sprintf("[plan] step %s's ask was not kept: %v", id, err)
	}
	ask.Goal = cur.Goal
	ask.Owner = r.askOwnerOf() // an ask step's owner asks the person (dund planAsk)
	kept, err := link.Ask(context.Background(), ask)
	if err != nil {
		return fmt.Sprintf("[plan] step %s's ask was not kept (dund: %v): save the step again to retry", id, err)
	}
	if kept.To != "" { // owner first: dund sent it to the spawner (dund askup.go)
		r.blockOnAsked(id, kept)
		return fmt.Sprintf("[plan] step %s's ask went to %s, which spawned you, not to the person (ask:%s): its answer arrives as a message and unblocks the step",
			id, kept.ToName, kept.ID)
	}
	return ""
}

// planCheck looks at the plan file: a change that validates is kept; one
// that does not is put back from the store, and the notice says what was
// wrong. "" when nothing changed.
func (h *Harness) planCheck() string { return h.planCheckCtx(context.Background()) }

// planCheckCtx is planCheck after a call: a close's check runs under ctx.
func (h *Harness) planCheckCtx(ctx context.Context) string {
	r := h.root()
	note, kept := r.planCheckOnce(r)
	if kept {
		r.settlePlan()
		if note == "" { // a bash edit that was kept: its warnings
			note = strings.TrimSpace(r.lint())
		}
	}
	if m := r.runMoves(ctx); m != "" {
		note = strings.TrimSpace(note + "\n" + m)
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
			g, pre, moves, cerr := r.fileCheck(stored, string(b), w.writer())
			if cerr == nil {
				r.setPreamble(pre)
				save := keptText(stored, string(b))
				if len(moves) > 0 {
					save = ""
				}
				if cerr = r.saveAs(g, save, w.writer().own()); cerr == nil {
					r.control.moves = append(r.control.moves, moves...)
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
	// Put back: the file is the plan again, and the notice has the
	// problems with the edit's lines.
	text := withContents(planfile.MarkdownWith(stored, r.control.preamble), stored, nil)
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

// lowFrom gives each low-priority step new in g with no from: the person's
// latest message, the one it came up after (its context: planfile
// priority.go): whether it gave any.
func (r *Harness) lowFrom(stored, g *taskgraph.Graph) bool {
	var id string
	gave := false
	for _, n := range g.Nodes {
		if !planfile.IsLow(n) || planfile.Meta(n, planfile.MetaFrom) != "" || stored != nil && stored.Get(n.ID) != nil {
			continue
		}
		if id == "" {
			m := r.personMessages(1)
			if len(m) == 0 {
				return gave
			}
			id = m[0].ID
		}
		planfile.SetMeta(n, planfile.MetaFrom, id)
		gave = true
	}
	return gave
}
