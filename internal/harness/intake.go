package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/acttext"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Intake (docs/product.md F19; docs/notes/intake.md; docs/sessions.md
// "Intake"). The person's message to a root session whose first word is
// "intake" is a meeting's notes: one side call (kind "intake") lists the
// obligations in them, each with its kind, target, title and done when,
// against the person's open asks across every session and the folders of
// their sessions; dun sets each line's owner. The list is one file, the
// doc of an approve ask on a step of this plan and that step's raw
// artifact, which the person edits in place; an edit asks again with the
// file as it is. The approval (dund's plan-answer control, never a
// message) starts the version the person approved: a new or investigate
// line becomes a Your asks record and a child session in its folder, its
// brief completed by the F22 check with no hold; an extend or refine line
// goes to the owner of its ask with the delta (one dot). A meeting record
// in Your asks groups them.

// intakeInstruction is the list call's prompt; the asks, folders and notes
// follow it.
const intakeInstruction = `The person's notes from a meeting follow. List every obligation in them: each thing that now has to be done or found out.
For each, one line and nothing else:
<kind> <target> | <title> | done when: <check>

kind is one of:
- extend: more work on an open ask below; target: its id (ask:ya3)
- refine: a change to what an open ask below wants; target: its id
- new: work no open ask covers; target: the folder it belongs in, one of the folders below or one the notes name
- investigate: something to find out, answered by a report; target: its folder; done when: the report is in front of the person

title: the obligation in one line, in the notes' words. done when: a check anyone can run or see.
Keep every obligation, one line each; never merge two; add none the notes do not hold. Reply NONE when they hold none.
`

// intakeDoneWhen is the list's step's done when.
const intakeDoneWhen = "the person approves or rejects the list"

// The states of a list (intakeList.State).
const (
	intakeAsked    = "asked"    // the list waits on the person
	intakeApproved = "approved" // the person approved it: dund makes its acts
	intakeRejected = "rejected"
)

// intakeList is one list as dun keeps it (<plan dir>/intake.json): its
// step and dund's ask on it, the file, the meeting's Your asks record and
// its folder, the title, the notes and its state. It is the session's own
// record, for its asking again: what starts is dund's (acts).
type intakeList struct {
	N       int    `json:"n"`
	Step    string `json:"step"`
	Ask     string `json:"ask,omitempty"`
	File    string `json:"file"`
	Meeting string `json:"meeting,omitempty"`
	Folder  string `json:"folder,omitempty"` // the meeting's, as dund had it: the ask's subject
	Title   string `json:"title"`
	Notes   string `json:"notes"`
	State   string `json:"state"`
}

type intakeRecord struct {
	Lists []intakeList `json:"lists"`
}

func (h *Harness) intakePath() string { return filepath.Join(h.planDir(), "intake.json") }

func (h *Harness) readIntake() intakeRecord {
	var r intakeRecord
	if b, err := os.ReadFile(h.intakePath()); err == nil {
		_ = json.Unmarshal(b, &r)
	}
	return r
}

func (h *Harness) saveIntake(r intakeRecord) error {
	if err := os.MkdirAll(h.planDir(), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(h.intakePath(), b, 0o600)
}

// editIntake changes list n of the record under intakeMu; false when
// there is no such list or f says so.
func (h *Harness) editIntake(n int, f func(l *intakeList) bool) (intakeList, bool) {
	h.control.intakeMu.Lock()
	defer h.control.intakeMu.Unlock()
	r := h.readIntake()
	for i := range r.Lists {
		if r.Lists[i].N != n {
			continue
		}
		if !f(&r.Lists[i]) {
			return r.Lists[i], false
		}
		if h.saveIntake(r) != nil {
			return r.Lists[i], false
		}
		return r.Lists[i], true
	}
	return intakeList{}, false
}

// intakeWords reads an intake message: its first word is "intake"; the
// rest of its first line is the meeting, the lines after it the notes
// (a message of one line: the notes, no meeting named).
func intakeWords(text string) (meeting, notes string, ok bool) {
	t := strings.TrimSpace(text)
	first, rest, _ := strings.Cut(t, "\n")
	f := strings.Fields(first)
	if len(f) == 0 || !strings.EqualFold(strings.TrimRight(f[0], ":"), "intake") {
		return "", "", false
	}
	head := strings.Trim(strings.TrimSpace(strings.TrimSpace(first)[len(f[0]):]), ":- ")
	notes = strings.TrimSpace(rest)
	if notes == "" {
		head, notes = "", head
	}
	if notes == "" {
		return "", "", false
	}
	if head == "" {
		head = "the meeting"
	}
	return head, notes, true
}

// intakeOn: this session takes intake: a root session (dund's row has no
// spawner), interactive, not a step's child, a discussion or an owner,
// with dund to keep asks, spawn and deliver.
func (h *Harness) intakeOn(ctx context.Context) bool {
	if h.cfg.NonInteractive || h.cfg.Worker || h.cfg.StepOf != "" || h.cfg.Subject != "" || h.askOwner() != nil || h.askNodeLink() == nil {
		return false
	}
	if _, err := h.yourAsksLink(); err != nil {
		return false
	}
	if _, ok := h.cfg.Peers.(PlanOwnerLink); !ok {
		return false
	}
	rows, ok := h.peerRows(ctx)
	if !ok {
		return false
	}
	self, ok := selfRow(rows)
	return ok && spawnerOf(self) == ""
}

// intakeTurn is CompleteAsk's first look at a turn's text: an intake
// message lists its obligations and holds the turn; dun's notice of the
// person's edit of a list asks again; the approval's wake is held (the
// control started the work). ok false: not intake's.
func (h *Harness) intakeTurn(ctx context.Context, text string) (Completed, bool) {
	meeting, notes, ok := intakeWords(text)
	if !ok || !h.intakeOn(ctx) {
		return Completed{}, false
	}
	note, err := h.intakeList(ctx, meeting, notes, text)
	if err != nil {
		return Completed{Text: text, Note: "Intake: no list (" + err.Error() + "); the coordinator reads your notes as they are."}, true
	}
	return Completed{Held: true, Note: note}, true
}

// noticeStep is a notice's step: "[dun] <plan> step 4: …", "[dun] step 4 (…".
var noticeStep = regexp.MustCompile(`\bstep (\S+?)(?::| \()`)

// intakeNoticesTurn takes dun's notices of an intake step out of text
// (takeNotices): an edit of the list's file asks again; its answer's wake
// is dropped (the control acts on the answer). dun's delta to this
// session's own ask ("[dun] intake: …") is a turn of its own.
func (h *Harness) intakeNoticesTurn(ctx context.Context, text string) (rest, note string, handled bool) {
	if !strings.Contains(text, plansvc.NoticeMark) {
		return text, "", false
	}
	r := h.readIntake()
	if len(r.Lists) == 0 {
		return text, "", false
	}
	var edits []string
	rest, handled = takeNotices(text, func(_, head string) bool {
		if !strings.HasPrefix(head, plansvc.NoticeMark) || strings.HasPrefix(head, plansvc.NoticeMark+"intake:") {
			return false
		}
		m := noticeStep.FindStringSubmatch(head)
		if m == nil {
			return false
		}
		i := slices.IndexFunc(r.Lists, func(l intakeList) bool { return l.Step == m[1] })
		if i < 0 {
			return false
		}
		if strings.Contains(head, "artifact "+filepath.Base(r.Lists[i].File)+" edited") && !slices.Contains(edits, m[1]) {
			edits = append(edits, m[1])
		}
		return true
	})
	for _, s := range edits {
		h.intakeEdited(ctx, s)
	}
	return rest, "", handled
}

// listItem is a list line's lead: "- ", "* ", "3. ".
var listItem = regexp.MustCompile(`^\s*(?:[-*]|\d+[.)])\s+`)

// parseIntakeReply is the list call's lines; none for NONE.
func parseIntakeReply(out string) []acttext.Line {
	var lines []acttext.Line
	for _, s := range strings.Split(strings.Trim(strings.TrimSpace(out), "`"), "\n") {
		s = listItem.ReplaceAllString(strings.TrimSpace(s), "")
		if s == "" || strings.EqualFold(strings.TrimRight(s, "."), "none") {
			continue
		}
		if l, ok := acttext.ParseIntakeLine(s); ok {
			lines = append(lines, l)
		}
	}
	return lines
}

// intakeOpen is the person's open asks, every session's, and the folders
// of their sessions: what the list's targets are found among.
func (h *Harness) intakeOpen(ctx context.Context) ([]proto.YourAsk, []string, error) {
	link, err := h.yourAsksLink()
	if err != nil {
		return nil, nil, err
	}
	open, err := link.RecordAsks(ctx, proto.YoursRecord{List: true, All: true})
	if err != nil {
		return nil, nil, err
	}
	var folders []string
	add := func(f string) {
		if f != "" && !slices.Contains(folders, f) {
			folders = append(folders, f)
		}
	}
	add(h.Workspace())
	if rows, ok := h.peerRows(ctx); ok {
		for _, r := range rows {
			add(r.Workspace)
		}
	}
	for _, it := range open {
		add(it.Workspace)
	}
	return open, folders, nil
}

// intakeList makes the list of the notes: the call, the file, the meeting
// record and the ask on a new step. It returns the line the person sees.
func (h *Harness) intakeList(ctx context.Context, meeting, notes, text string) (string, error) {
	if h.Session == nil || h.Session.Runner == nil {
		return "", errors.New("no model")
	}
	open, folders, err := h.intakeOpen(ctx)
	if err != nil {
		return "", err
	}
	var p strings.Builder
	p.WriteString(intakeInstruction + "\nOpen asks:\n")
	if len(open) == 0 {
		p.WriteString("(none)\n")
	}
	for _, it := range open {
		p.WriteString("- " + askLine(it) + " · session " + acttext.RootOf(it) + " (" + it.Workspace + ")\n")
	}
	p.WriteString("\nFolders:\n" + strings.Join(folders, "\n") + "\n\nNotes:\n" + notes)
	out, ok := h.rewriteOnce(ctx, "intake", p.String())
	if !ok {
		return "", errors.New("the list call failed")
	}
	self := h.SessionID()
	lines := acttext.Resolve(parseIntakeReply(out), open, self)
	if len(lines) == 0 {
		return "", errors.New("the notes hold no obligation the call could read")
	}
	link, _ := h.yourAsksLink()
	h.control.intakeMu.Lock()
	defer h.control.intakeMu.Unlock()
	rec := h.readIntake()
	n := len(rec.Lists) + 1
	file := filepath.Join(h.sessionDir(), "intake-"+strconv.Itoa(n)+".md")
	got, err := link.RecordAsks(ctx, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursMeeting, Words: meeting, Message: proto.YourQuote{Text: text}}}})
	if err != nil || len(got) == 0 {
		return "", fmt.Errorf("the meeting was not recorded: %v", err)
	}
	sub := subjectOf(got[0])
	sub.Acts = proto.ActsIntake
	// Each child's brief is written now, before the ask, so the hash the
	// person approves covers it; dund gives it to the child as approved.
	for i := range lines {
		if lines[i].Spawns() && lines[i].Fix == "" {
			lines[i].Brief = h.completeBrief(ctx, acttext.IntakeBrief(meeting, notes, lines[i]))
		}
	}
	if err := writePlanFile(file, acttext.IntakeText(sub, meeting, lines, notes, self)); err != nil {
		return "", err
	}
	l := intakeList{N: n, File: file, Meeting: got[0].ID, Folder: sub.Folder, Title: meeting, Notes: notes, State: intakeAsked}
	var step string
	if err := h.planEdit(func(g *taskgraph.Graph) error {
		if g.Goal == "" {
			g.Goal = plansvc.AsksGoal
		}
		nd, err := planfile.Add(g, "Intake: "+meeting, "", nil, intakeDoneWhen, "", "")
		if err != nil {
			return err
		}
		step = nd.ID
		return intakeBlock(g, step, len(lines), meeting, file)
	}); err != nil {
		return "", err
	}
	h.settlePlan()
	l.Step = step
	if l.Ask, err = h.docAsk(ctx, step, sub); err != nil {
		return "", err
	}
	_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: l.Meeting, Steps: []string{step}}}})
	rec.Lists = append(rec.Lists, l)
	if err := h.saveIntake(rec); err != nil {
		return "", err
	}
	return fmt.Sprintf("Intake: %d obligations from %s, listed for you to fix and approve (%s).", len(lines), meeting, file), nil
}

// intakeBlock makes step the list's approve ask (docBlock).
func intakeBlock(g *taskgraph.Graph, step string, n int, meeting, file string) error {
	return docBlock(g, step, fmt.Sprintf("Start these %d obligations from %s?", n, meeting),
		"fix a line in place first (its words, its target, or delete it); approve starts the list as it is", file)
}

// docBlock makes step an approve ask on a file the person edits in place
// (intake's list, a findings pick): [!] blocked by you, the file its doc
// and its raw artifact.
func docBlock(g *taskgraph.Graph, step, question, why, file string) error {
	if err := planfile.SetStatus(g, step, taskgraph.Blocked, "waiting on the person's approval of "+filepath.Base(file)); err != nil {
		return err
	}
	nd := g.Get(step)
	planfile.SetMeta(nd, planfile.MetaBlockedBy, proto.PlanOwnerOf)
	planfile.SetMeta(nd, planfile.MetaReadyWhen, plansvc.AskReadyWhen)
	planfile.SetMeta(nd, planfile.MetaAsk, question)
	planfile.SetMeta(nd, planfile.MetaDoc, file)
	planfile.SetMeta(nd, planfile.MetaWhy, why)
	planfile.SetMeta(nd, planfile.MetaArtifact, filepath.Base(file))
	return nil
}

// reopen puts step back to todo when it is done (an approval dund made no
// acts of: errNoActs), so docBlock blocks it on the person again.
func reopen(g *taskgraph.Graph, step, why string) {
	if n := g.Get(step); n != nil && n.Status == taskgraph.Done {
		_ = planfile.SetStatus(g, step, taskgraph.Todo, why)
	}
}

// docAsk asks the person on step as its fields hold it (the file read
// now), for sub (what the approval is for; dund checks it): dund keeps
// one ask per step, so a second replaces the first.
func (h *Harness) docAsk(ctx context.Context, step string, sub proto.AskSubject) (string, error) {
	cur := h.currentPlan()
	nd := cur.Get(step)
	if nd == nil {
		return "", fmt.Errorf("step %s went before it was kept", step)
	}
	ask, err := plansvc.StepAsk(nd, h.cfg.Workspace, h.planAskRoots())
	if err != nil {
		return "", err
	}
	ask.Goal, ask.Subject = cur.Goal, &sub
	got, err := h.askNodeLink().Ask(ctx, ask)
	if err != nil {
		return "", fmt.Errorf("the list was not asked: %w", err)
	}
	return got.ID, nil
}

// intakeEdited is the person's edit of the list on step: the file is read
// again, its lines set again, and asked again, so the card shows it. A
// list already answered is not asked again.
func (h *Harness) intakeEdited(ctx context.Context, step string) {
	r := h.readIntake()
	var l *intakeList
	for i := range r.Lists {
		if r.Lists[i].Step == step && r.Lists[i].State == intakeAsked {
			l = &r.Lists[i]
		}
	}
	if l == nil {
		return
	}
	b, err := os.ReadFile(l.File)
	if err != nil {
		return
	}
	open, _, err := h.intakeOpen(ctx)
	if err != nil {
		return
	}
	self := h.SessionID()
	lines := acttext.Resolve(acttext.ParseIntakeFile(string(b)), open, self)
	if t := acttext.IntakeText(l.subject(), l.Title, lines, l.Notes, self); t != string(b) {
		if writePlanFile(l.File, t) != nil {
			return
		}
	}
	_ = h.planEdit(func(g *taskgraph.Graph) error {
		if nd := g.Get(step); nd != nil {
			planfile.SetMeta(nd, planfile.MetaAsk, fmt.Sprintf("Start these %d obligations from %s?", len(lines), l.Title))
		}
		return nil
	})
	h.settlePlan()
	if id, err := h.docAsk(ctx, step, l.subject()); err == nil {
		h.editIntake(l.N, func(x *intakeList) bool { x.Ask = id; return x.State == intakeAsked })
	}
}

// subject is what l's ask is for: its meeting and the meeting's folder.
func (l intakeList) subject() proto.AskSubject {
	return proto.AskSubject{Item: l.Meeting, Folder: l.Folder, Acts: proto.ActsIntake}
}

// intakeAnswered is dund's plan-answer control on a list's step:
// approved, the step is done; rejected, dropped. The step leaves [ ] here,
// in the control, so nothing works it in between. Off the caller, the
// approval's acts, dund's, are shown; with none (a dund before acts), the
// person hears to update dund, and the list is asked again. False when
// step is no waiting list's.
func (h *Harness) intakeAnswered(c proto.PlanAnswerCtl) bool {
	approved, ask, dunds := approvalOf(c)
	l, ok := h.editIntakeStep(c.Step, func(l *intakeList) bool {
		if l.State != intakeAsked || !dunds {
			return false
		}
		l.State = map[bool]string{true: intakeApproved, false: intakeRejected}[approved]
		return true
	})
	if !ok && !dunds && slices.ContainsFunc(h.readIntake().Lists, func(x intakeList) bool { return x.Step == c.Step && x.State == intakeAsked }) {
		h.notify("Step " + c.Step + ": " + errNotDunds.Error() + ".")
		return true
	}
	if !ok {
		return false
	}
	_ = h.planEdit(func(g *taskgraph.Graph) error {
		if !approved {
			return planfile.SetStatus(g, l.Step, taskgraph.Dropped, "the person rejected the list: nothing of it started")
		}
		return planfile.SetStatus(g, l.Step, taskgraph.Done, "the person approved the list: dund starts its lines")
	})
	h.settlePlan()
	if !approved {
		return true
	}
	h.offCaller(func() {
		ctx := context.Background()
		if h.showActs(ctx, ask, "Intake "+l.Title) {
			return
		}
		h.editIntake(l.N, func(x *intakeList) bool { x.State = intakeAsked; return true })
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			reopen(g, l.Step, errNoActs.Error())
			return intakeBlock(g, l.Step, len(acttext.ParseIntakeFile(readOr(l.File))), l.Title, l.File)
		})
		h.settlePlan()
		h.intakeAgain(ctx, l, errNoActs.Error())
	})
	return true
}

// editIntakeStep is editIntake for the list on step.
func (h *Harness) editIntakeStep(step string, f func(l *intakeList) bool) (intakeList, bool) {
	for _, l := range h.readIntake().Lists {
		if l.Step == step {
			return h.editIntake(l.N, f)
		}
	}
	return intakeList{}, false
}

// notify is a line for the person (the engine's notification).
func (h *Harness) notify(s string) {
	if h.cfg.OnNotify != nil {
		h.cfg.OnNotify(s)
	}
}

// intakeAgain asks the person again on list l's step (blocked again by
// the control), with why: nothing of it started.
func (h *Harness) intakeAgain(ctx context.Context, l intakeList, why string) {
	if id, err := h.docAsk(ctx, l.Step, l.subject()); err == nil {
		h.editIntake(l.N, func(x *intakeList) bool { x.Ask = id; return true })
	}
	h.notify("Intake " + l.Title + ": nothing started: " + why + " (" + l.File + ").")
}

func readOr(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

// completeBrief is the F22 check of a child's brief, before the person is
// asked: the rewrite when it lacks a part, its blocking question taken on
// its recommendation. Nothing holds and nothing is refused: the person
// reads the brief under its line, and approves or edits it.
func (h *Harness) completeBrief(ctx context.Context, brief string) string {
	if !h.nudgeOn(nudgeCompleteAsk) {
		return brief
	}
	c, ok := h.checkComplete(ctx, "A child's brief, proposed to the person under its line of a list", brief)
	if !ok || c.Complete || c.Rewrite == "" {
		return brief
	}
	out := c.Rewrite
	if c.Blocking != "" {
		out += "\nOpen question: " + c.Blocking + "\nAssumed (the person approves the brief as it reads; nothing waits on them): " + nameOr(c.Recommend, "your best reading")
	}
	return out
}

// reportFile is an investigation's report as asks set --report names it:
// the file's absolute path, or why not (none, not a file, empty).
func (h *Harness) reportFile(p string) (string, error) {
	p = acttext.ExpandFolder(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(h.Workspace(), p)
	}
	st, err := os.Stat(p)
	switch {
	case err != nil:
		return "", fmt.Errorf("--report %s: %w", p, err)
	case !st.Mode().IsRegular():
		return "", fmt.Errorf("--report %s: not a file", p)
	case st.Size() == 0:
		return "", fmt.Errorf("--report %s: empty", p)
	}
	return filepath.Clean(p), nil
}
