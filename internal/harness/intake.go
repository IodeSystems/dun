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
	"github.com/iodesystems/dun/internal/findings"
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

// The kinds of an intake line.
const (
	intakeExtend      = "extend"
	intakeRefine      = "refine"
	intakeNew         = "new"
	intakeInvestigate = "investigate"
)

// intakeDoneWhen is the list's step's done when.
const intakeDoneWhen = "the person approves or rejects the list"

// intakeLine is one obligation: its kind, its target (an ask's address,
// or a folder), its title and done when; Owner is dun's (the session that
// owns it), Fix why it cannot start as written ("" it can).
type intakeLine struct {
	Kind, Target, Title, DoneWhen string
	Owner, Fix                    string
}

// The states of a list (intakeList.State) and of a line (intakeDone.State).
const (
	intakeAsked    = "asked"    // the list waits on the person
	intakeApproved = "approved" // the control recorded the approval; the lines start
	intakeStarted  = "started"  // every line was carried out (or skipped)
	intakeRejected = "rejected"
	intakeRefused  = "refused" // approved in the record, not in dund's: nothing starts

	lineStarting = "starting" // written before the act: found again after a restart, it may have happened
	lineDone     = "done"
	lineSkipped  = "skipped"
	lineUnknown  = "unknown" // was starting when the engine stopped
)

// intakeList is one list as dun keeps it (<plan dir>/intake.json): its
// step and dund's ask on it, the file, the meeting's Your asks record,
// the notes, its state, the copy dund made of the version approved, and
// each line's outcome. The one record of a line's state.
type intakeList struct {
	N       int    `json:"n"`
	Step    string `json:"step"`
	Ask     string `json:"ask,omitempty"`
	File    string `json:"file"`
	Meeting string `json:"meeting,omitempty"`
	Folder  string `json:"folder,omitempty"` // the meeting's, as dund had it: the ask's subject
	// Again: asked again once, its approval having no subject (errReapprove).
	Again    bool         `json:"again,omitempty"`
	Title    string       `json:"title"`
	Notes    string       `json:"notes"`
	State    string       `json:"state"`
	Approved string       `json:"approved,omitempty"`
	Lines    []intakeDone `json:"lines,omitempty"`
}

// intakeDone is a line's outcome: the line as approved, its state, the
// address it made or sent to, and why when it was skipped.
type intakeDone struct {
	Line  string `json:"line"`
	State string `json:"state"`
	Item  string `json:"item,omitempty"`
	Why   string `json:"why,omitempty"`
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
	h.intakeResume()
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

// rootOf is the session an ask is tied to: its chain's last, else the
// session it was heard in (docs/notes/coordinators-and-asks.md).
func rootOf(it proto.YourAsk) string {
	if n := len(it.Chain); n > 0 {
		return it.Chain[n-1]
	}
	return it.Session
}

// askOf is target's open ask in open: ya3 or ask:ya3.
func askOf(target string, open []proto.YourAsk) (proto.YourAsk, bool) {
	id := strings.TrimPrefix(strings.TrimSpace(target), proto.KindAsk+":")
	for _, it := range open {
		if it.ID == id {
			return it, true
		}
	}
	return proto.YourAsk{}, false
}

// parseIntakeLine reads "<kind> <target> | <title> | done when: <check>"
// (and dun's "| owner: …" and "| fix: …", which it sets again); ok false
// for a line of another shape.
func parseIntakeLine(s string) (intakeLine, bool) {
	parts := strings.Split(s, "|")
	if len(parts) < 2 {
		return intakeLine{}, false
	}
	kt := strings.Fields(parts[0])
	if len(kt) == 0 {
		return intakeLine{}, false
	}
	l := intakeLine{Kind: strings.ToLower(kt[0]), Target: strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(parts[0]), kt[0])), Title: strings.TrimSpace(parts[1])}
	for _, p := range parts[2:] {
		p = strings.TrimSpace(p)
		k, v, _ := strings.Cut(p, ":")
		if strings.EqualFold(strings.TrimSpace(k), "done when") {
			l.DoneWhen = strings.TrimSpace(v)
		}
	}
	return l, true
}

// listItem is a list line's lead: "- ", "* ", "3. ".
var listItem = regexp.MustCompile(`^\s*(?:[-*]|\d+[.)])\s+`)

// parseIntakeReply is the list call's lines; none for NONE.
func parseIntakeReply(out string) []intakeLine {
	var lines []intakeLine
	for _, s := range strings.Split(strings.Trim(strings.TrimSpace(out), "`"), "\n") {
		s = listItem.ReplaceAllString(strings.TrimSpace(s), "")
		if s == "" || strings.EqualFold(strings.TrimRight(s, "."), "none") {
			continue
		}
		if l, ok := parseIntakeLine(s); ok {
			lines = append(lines, l)
		}
	}
	return lines
}

// intakeNotesHead starts the file's notes: nothing after it is a line.
const intakeNotesHead = "## Notes"

// numbered is a list line in the file: "3. …".
var numbered = regexp.MustCompile(`^\s*\d+\.\s+(.*)$`)

// parseIntakeFile is the file's lines, as the person left them.
func parseIntakeFile(text string) []intakeLine {
	var lines []intakeLine
	for _, s := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(s), intakeNotesHead) {
			break
		}
		m := numbered.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		l, ok := parseIntakeLine(m[1])
		if !ok {
			l = intakeLine{Title: strings.TrimSpace(m[1]), Fix: "not a line of the list: <kind> <target> | <title> | done when: <check>"}
		}
		lines = append(lines, l)
	}
	return lines
}

// expandFolder is a folder as typed: ~ is the home folder.
func expandFolder(s string) string {
	s = strings.TrimSpace(s)
	if s == "~" || strings.HasPrefix(s, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(s, "~"))
		}
	}
	return s
}

// resolveIntake sets each line's owner, or why it cannot start: an ask's
// owner is its root session; a new or investigate line's is self, which
// spawns it.
func resolveIntake(lines []intakeLine, open []proto.YourAsk, self string) []intakeLine {
	for i := range lines {
		l := &lines[i]
		if l.Fix != "" && l.Kind == "" {
			continue
		}
		l.Owner, l.Fix = "", ""
		switch l.Kind {
		case intakeExtend, intakeRefine:
			it, ok := askOf(l.Target, open)
			if !ok {
				l.Fix = "no open ask " + l.Target + ": name one (dunctl asks ls --all), or make it new <folder>"
				break
			}
			l.Target, l.Owner = proto.KindAsk+":"+it.ID, rootOf(it)
		case intakeNew, intakeInvestigate:
			if f := expandFolder(l.Target); filepath.IsAbs(f) {
				l.Target, l.Owner = filepath.Clean(f), self
			} else {
				l.Fix = "a folder, as an absolute path or ~/…"
			}
			if l.Kind == intakeInvestigate {
				l.DoneWhen = proto.ReportDoneWhen
			}
		default:
			l.Fix = "the kind: extend, refine, new or investigate"
		}
		if l.Fix == "" && l.Title == "" {
			l.Fix = "a title"
		}
		if l.Fix == "" && l.DoneWhen == "" {
			l.Fix = "a done when"
		}
	}
	return lines
}

// lineText is a line as the file shows it.
func (l intakeLine) lineText(self string) string {
	s := strings.TrimSpace(l.Kind+" "+l.Target) + " | " + l.Title + " | done when: " + l.DoneWhen
	switch {
	case l.Fix != "":
		s += " | fix: " + l.Fix
	case l.Owner == self:
		s += " | owner: this session (" + self + ")"
	case l.Owner != "":
		s += " | owner: " + l.Owner
	}
	return s
}

// intakeText is the list's file: the meeting it is for (sub), the lines,
// how to fix them, the notes.
func intakeText(sub proto.AskSubject, meeting string, lines []intakeLine, notes, self string) string {
	var b strings.Builder
	b.WriteString("# Intake: " + meeting + "\n\n" + acttext.SubjectLines(sub) + "\n")
	b.WriteString("Fix a line in place: its words, its target (a move: an ask, or a folder), or delete it (a drop). Approve starts the list as it is then.\n\n")
	for i, l := range lines {
		fmt.Fprintf(&b, "%d. %s\n", i+1, l.lineText(self))
	}
	b.WriteString("\n" + intakeNotesHead + "\n\n" + notes + "\n")
	return b.String()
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
		p.WriteString("- " + askLine(it) + " · session " + rootOf(it) + " (" + it.Workspace + ")\n")
	}
	p.WriteString("\nFolders:\n" + strings.Join(folders, "\n") + "\n\nNotes:\n" + notes)
	out, ok := h.rewriteOnce(ctx, "intake", p.String())
	if !ok {
		return "", errors.New("the list call failed")
	}
	self := h.SessionID()
	lines := resolveIntake(parseIntakeReply(out), open, self)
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
	if err := writePlanFile(file, intakeText(sub, meeting, lines, notes, self)); err != nil {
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

// reopen puts step back to todo when it is done (an approval to ask
// again: errReapprove), so docBlock blocks it on the person again.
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
	lines := resolveIntake(parseIntakeFile(string(b)), open, self)
	if t := intakeText(l.subject(), l.Title, lines, l.Notes, self); t != string(b) {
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
	return proto.AskSubject{Item: l.Meeting, Folder: l.Folder}
}

// versionAnswered is the copy dund wrote of the version the person
// answered and the hash of the text shown, named in the control's line
// ("(the version answered: <copy> sha256:<hex>)"; a dund before the hash:
// the copy alone).
var versionAnswered = regexp.MustCompile(`the version answered: (\S+?)(?: (sha256:[0-9a-f]{64}))?\)`)

// answeredCopy reads dund's plan-answer control on an approve ask whose
// doc the person edits in place: approved or not, the copy dund wrote of
// the version answered ("" none named) and the hash of the text shown.
func answeredCopy(c proto.PlanAnswerCtl) (approved bool, copyOf, hash string) {
	approved = strings.Contains(c.Line, "): "+plansvc.ApprovedWords)
	if ms := versionAnswered.FindAllStringSubmatch(c.Line, -1); len(ms) > 0 {
		copyOf, hash = ms[len(ms)-1][1], ms[len(ms)-1][2]
	}
	return approved, copyOf, hash
}

// sameAsShown: dund's copy of the version answered has the control's hash
// (when it names one) and is the file as it is now (an edit not yet asked
// again differs).
func sameAsShown(copyOf, hash, file string) bool {
	shown, err := os.ReadFile(copyOf)
	if err != nil || copyOf == "" || (hash != "" && plansvc.DocHash(string(shown)) != hash) {
		return false
	}
	return string(shown) == readOr(file)
}

// approvedText is the version the person approved on step, and what for:
// dund's copy, checked against dund's decision (read through
// ProposalStatus): the ask the copy is of (answers/<ask>-r0-<file>),
// approved, on step, with the copy's hash (plansvc.DocHash) and a
// subject. The session's own records (its plan dir, intake.json,
// findings.json) can be written by its model: none of them starts work.
func (h *Harness) approvedText(ctx context.Context, step, copyOf string) (string, proto.AskSubject, error) {
	ask, _, ok := strings.Cut(filepath.Base(copyOf), "-r0-")
	if !ok || ask == "" {
		return "", proto.AskSubject{}, fmt.Errorf("%w: %s is not dund's copy of an answer", errNotApproved, copyOf)
	}
	b, err := os.ReadFile(copyOf)
	if err != nil {
		return "", proto.AskSubject{}, fmt.Errorf("%w: the version you approved was not found (%s)", errNotApproved, copyOf)
	}
	st, err := h.proposalStatus(ctx, ask, nil)
	switch {
	case err != nil:
		return "", proto.AskSubject{}, fmt.Errorf("dund's record of the approval was not read: %v", err)
	case st.Status == proto.ProposalApproved && (st.Step == "" || st.Hash == ""):
		return "", proto.AskSubject{}, errDundOld
	case st.Status == proto.ProposalApproved && st.Subject == nil:
		return "", proto.AskSubject{}, errReapprove
	case st.Status != proto.ProposalApproved || st.Step != step:
		return "", proto.AskSubject{}, fmt.Errorf("%w: dund has no approval of ask %s on step %s", errNotApproved, ask, step)
	case st.Hash != plansvc.DocHash(string(b)):
		return "", proto.AskSubject{}, fmt.Errorf("%w: the copy %s is not the version dund recorded as approved", errNotApproved, copyOf)
	}
	return string(b), *st.Subject, nil
}

// errNotApproved: dund's record has no such approval; an error without
// it (dund not reached) is tried again at the next turn.
var errNotApproved = errors.New("not approved")

// intakeAnswered is dund's plan-answer control on a list's step. An
// approval names dund's copy of the version shown: the same as the file,
// the step is done and the lines start off the caller; another (an edit
// not yet asked again) blocks the step again and asks it again. A
// rejection drops the step. The step leaves [ ] here, in the control, so
// nothing works it in between. False when step is no waiting list's.
func (h *Harness) intakeAnswered(c proto.PlanAnswerCtl) bool {
	approved, copyOf, hash := answeredCopy(c)
	same, again := false, false
	l, ok := h.editIntakeStep(c.Step, func(l *intakeList) bool {
		if l.State != intakeAsked {
			return false
		}
		same = sameAsShown(copyOf, hash, l.File)
		switch {
		case !approved:
			l.State = intakeRejected
		case same:
			l.State, l.Approved = intakeApproved, copyOf
		default:
			again = true // asked again, below; the record is unchanged
			return false
		}
		return true
	})
	if !ok && !again {
		return false
	}
	switch {
	case !approved:
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			return planfile.SetStatus(g, l.Step, taskgraph.Dropped, "the person rejected the list: nothing of it started")
		})
	case same:
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			return planfile.SetStatus(g, l.Step, taskgraph.Done, "the person approved the list: dun starts its lines")
		})
	default:
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			return intakeBlock(g, l.Step, len(parseIntakeFile(readOr(l.File))), l.Title, l.File)
		})
	}
	h.settlePlan()
	switch {
	case same:
		h.offCaller(func() { h.intakeStart(context.Background(), l.N) })
	case approved:
		h.offCaller(func() { h.intakeAgain(context.Background(), l, "the list changed after the version you approved") })
	}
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

// intakeResume carries on each approved list not finished (an engine
// stopped while it ran): a line found starting is not done again.
func (h *Harness) intakeResume() {
	for _, l := range h.readIntake().Lists {
		if l.State == intakeApproved {
			n := l.N
			h.offCaller(func() { h.intakeStart(context.Background(), n) })
		}
	}
}

// intakeStart carries out approved list n, one line at a time, each
// line's state written before and after its act. The version run is the
// copy dund made of the one approved (intakeAnswered checked it was the
// file then), never the file now.
func (h *Harness) intakeStart(ctx context.Context, n int) {
	h.control.mu.Lock()
	if h.control.intakeRunning == nil {
		h.control.intakeRunning = map[int]bool{}
	}
	if h.control.intakeRunning[n] {
		h.control.mu.Unlock()
		return
	}
	h.control.intakeRunning[n] = true
	h.control.mu.Unlock()
	defer func() {
		h.control.mu.Lock()
		delete(h.control.intakeRunning, n)
		h.control.mu.Unlock()
	}()
	var l intakeList
	for _, x := range h.readIntake().Lists {
		if x.N == n {
			l = x
		}
	}
	if l.State != intakeApproved {
		return
	}
	// What drives the start is dund's (trusted.go): the approval and the
	// copy's hash, and the meeting, its subject, this session's, its words
	// and notes. intake.json says only where this engine got to.
	approved, mt, _, err := h.dundApproved(ctx, l.Step, l.Approved, proto.YoursMeeting) // the version the person saw, never the file now
	if err == nil && mt.ID != l.Meeting {
		err = fmt.Errorf("%w: the approval is for ask:%s, not ask:%s", errNotApproved, mt.ID, l.Meeting)
	}
	if errors.Is(err, errReapprove) && !l.Again {
		h.editIntake(n, func(x *intakeList) bool { x.State, x.Again = intakeAsked, true; return true })
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			reopen(g, l.Step, err.Error())
			return intakeBlock(g, l.Step, len(parseIntakeFile(readOr(l.File))), l.Title, l.File)
		})
		h.settlePlan()
		h.intakeAgain(ctx, l, err.Error())
		return
	}
	if errors.Is(err, errReapprove) {
		err = rollbackWhy(true)
	}
	if errors.Is(err, errNotApproved) {
		h.editIntake(n, func(x *intakeList) bool { x.State = intakeRefused; return true })
		h.refusedOn(ctx, nameOr(mt.ID, l.Meeting), "nothing started: "+err.Error())
		h.notify("Intake " + l.Title + ": nothing started, " + err.Error() + ".")
		return
	}
	if err != nil {
		h.notify("Intake " + l.Title + ": nothing started yet, " + err.Error() + "; it starts at this session's next turn.")
		return
	}
	l.Title, l.Notes = mt.Words, mt.Message.Text
	if mt.State == proto.YoursWorking && len(mt.Items) > 0 { // started already, by dund's record: never twice
		h.editIntake(n, func(x *intakeList) bool { x.State = intakeStarted; return true })
		return
	}
	open, _, err := h.intakeOpen(ctx)
	if err != nil {
		h.notify(fmt.Sprintf("Intake: %s did not start (%v); it starts at this session's next turn.", l.Title, err))
		return
	}
	self := h.SessionID()
	lines := resolveIntake(parseIntakeFile(string(approved)), open, self)
	if len(l.Lines) == 0 {
		for _, ln := range lines {
			l.Lines = append(l.Lines, intakeDone{Line: ln.lineText(self)})
		}
		h.editIntake(n, func(x *intakeList) bool { x.Lines = l.Lines; return true })
	}
	var items []string
	for k, ln := range lines {
		if k >= len(l.Lines) {
			break
		}
		switch l.Lines[k].State {
		case lineDone:
			items = append(items, l.Lines[k].Item)
			continue
		case lineSkipped, lineUnknown:
			continue
		}
		if ln.Kind == intakeNew || ln.Kind == intakeInvestigate {
			// An ask from the meeting for this line in dund's record already
			// (a restart, a record reset): never a second child.
			if d, found := h.intakeExisting(ctx, mt.ID, ln); found {
				h.setLine(n, k, d)
				if d.State == lineDone {
					items = append(items, d.Item)
				}
				continue
			}
		}
		if l.Lines[k].State == lineStarting { // the engine stopped mid-act: it may have happened
			h.setLine(n, k, intakeDone{State: lineUnknown, Why: "it was starting when the engine stopped: see whether it did"})
			continue
		}
		h.setLine(n, k, intakeDone{State: lineStarting})
		item, why := h.intakeAct(ctx, l, ln)
		if why != "" {
			h.setLine(n, k, intakeDone{State: lineSkipped, Why: why})
			continue
		}
		h.setLine(n, k, intakeDone{State: lineDone, Item: item})
		items = append(items, item)
	}
	if link, err := h.yourAsksLink(); err == nil && l.Meeting != "" && len(items) > 0 {
		_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: l.Meeting, State: proto.YoursWorking, Items: items}}})
	}
	for _, x := range h.readIntake().Lists {
		if x.N == n {
			h.notify(intakeOutcome(x))
		}
	}
	h.editIntake(n, func(x *intakeList) bool { x.State = intakeStarted; return true }) // last: what a waiter reads as finished
}

// setLine sets line k of list n.
func (h *Harness) setLine(n, k int, d intakeDone) {
	h.editIntake(n, func(x *intakeList) bool {
		if k >= len(x.Lines) {
			return false
		}
		d.Line = x.Lines[k].Line
		x.Lines[k] = d
		return true
	})
}

// intakeOutcome is the line the person sees when a list has started.
func intakeOutcome(l intakeList) string {
	var started, sent, skipped []string
	for k, d := range l.Lines {
		at := strconv.Itoa(k + 1)
		switch {
		case d.State == lineDone && strings.HasPrefix(d.Line, intakeNew), d.State == lineDone && strings.HasPrefix(d.Line, intakeInvestigate):
			started = append(started, at+" "+d.Item)
		case d.State == lineDone:
			sent = append(sent, at+" "+d.Item)
		default:
			skipped = append(skipped, at+" ("+d.Why+")")
		}
	}
	s := "Intake " + l.Title + ": started " + orNone(strings.Join(started, ", ")) + "; sent to their owners " + orNone(strings.Join(sent, ", "))
	if len(skipped) > 0 {
		s += "; not started " + strings.Join(skipped, ", ")
	}
	return s + ". Your asks has them under " + proto.KindAsk + ":" + l.Meeting + "."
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
	h.notify("Intake " + l.Title + ": nothing started, " + why + ": approve it again as it is now (" + l.File + ").")
}

func readOr(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

// intakeExisting is the ask from meeting for a new or investigate line in
// dund's record (its words the line's title), found or not: with its child
// on it, done; without, unknown; dund not read, unknown.
func (h *Harness) intakeExisting(ctx context.Context, meeting string, ln intakeLine) (intakeDone, bool) {
	it, ok, err := h.dundFrom(ctx, meeting, func(it proto.YourAsk) bool { return it.Words == ln.Title })
	switch {
	case err != nil:
		return intakeDone{State: lineUnknown, Why: "not started, " + err.Error() + ": see whether it did"}, true
	case !ok:
		return intakeDone{}, false
	case len(it.Agents) > 0:
		return intakeDone{State: lineDone, Item: proto.KindAsk + ":" + it.ID}, true
	}
	return intakeDone{State: lineUnknown, Item: proto.KindAsk + ":" + it.ID, Why: "its ask was recorded and its child was not: see whether it started"}, true
}

// intakeAct carries out one line: the address it made or sent to, or why
// it did not start.
func (h *Harness) intakeAct(ctx context.Context, l intakeList, ln intakeLine) (string, string) {
	if ln.Fix != "" {
		return "", ln.Fix
	}
	link, err := h.yourAsksLink()
	if err != nil {
		return "", err.Error()
	}
	quote := proto.YourQuote{Text: l.Notes}
	self := h.SessionID()
	switch ln.Kind {
	case intakeNew, intakeInvestigate:
		spawn, _ := h.cfg.Peers.(PlanOwnerLink)
		if spawn == nil {
			return "", "no dund to start it"
		}
		kind := proto.YoursRequest
		if ln.Kind == intakeInvestigate {
			kind = proto.YoursInvestigation
		}
		got, err := link.RecordAsks(ctx, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: kind, Words: ln.Title, Message: quote, From: l.Meeting, DoneWhen: ln.DoneWhen}}})
		if err != nil || len(got) == 0 {
			return "", fmt.Sprintf("not recorded: %v", err)
		}
		id := got[0].ID
		brief := h.completeBrief(ctx, intakeBrief(l, ln)) + intakeTail(id, ln.Kind)
		b := 0.0
		kid, err := spawn.SpawnOwner(ctx, PlanSpawnRequest{Brief: brief + RulesNoticeIn(ln.Target), Folder: ln.Target, Budget: &b})
		if err != nil {
			return "", "not started: " + err.Error()
		}
		_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: id, State: proto.YoursWorking, Agents: []string{kid.ID}}}})
		return proto.KindAsk + ":" + id, ""
	case intakeExtend, intakeRefine:
		delta := fmt.Sprintf("From the meeting %q, which the person approved as a list (%s): %s %s: %s. Done when: %s.",
			l.Title, l.File, ln.Kind, ln.Target, ln.Title, ln.DoneWhen)
		if ln.Owner == self { // its own ask: it changes it (one dot)
			it := strings.TrimPrefix(ln.Target, proto.KindAsk+":")
			if _, err := link.RecordAsks(ctx, proto.YoursRecord{Adds: []proto.YourAskAdd{{Refines: it, Words: ln.Kind + ": " + ln.Title, Message: quote}}}); err != nil {
				return "", "not recorded: " + err.Error()
			}
			h.ServiceNotice(plansvc.NoticeMark + "intake: " + delta + " It is your ask: change its plan as it says.")
			return ln.Target, ""
		}
		if _, err := h.sendMsg(ctx, ln.Owner, delta+" It is your ask: you decide how it changes, and the person reads it on the ask."); err != nil {
			return "", "not sent to " + ln.Owner + ": " + err.Error()
		}
		return ln.Target, ""
	}
	return "", "the kind: extend, refine, new or investigate"
}

// intakeBrief is a new or investigate line's task, as the person approved
// it, with the notes it came from.
func intakeBrief(l intakeList, ln intakeLine) string {
	notes := l.Notes
	if len(notes) > 4<<10 {
		notes = notes[:4<<10] + "…"
	}
	return ln.Title + "\n\nDone when: " + ln.DoneWhen + "\nFolder: " + ln.Target +
		"\n\nFrom the meeting " + strconv.Quote(l.Title) + ", whose list the person approved. The notes:\n\n" + notes
}

// intakeTail is dun's part of the brief, after the check: how the child
// closes its ask.
func intakeTail(id, kind string) string {
	if kind == intakeInvestigate {
		return "\n\nIt is an investigation: its result is a report, a file, with its findings in this form: " + findings.Format +
			". When it is written: dunctl asks set " + id + " --state done --report <file> --resolution \"<the findings, in a line>\"."
	}
	return "\n\nIt is the person's ask " + id + ": move it as the work goes (dunctl asks set " + id + " --state working --progress …), and set it done with its --evidence when its done when holds."
}

// completeBrief is the F22 check of a brief the person approved: the
// rewrite when it lacks a part, its blocking question taken on its
// recommendation. Nothing holds and nothing is refused: the approval was
// the person's judgment.
func (h *Harness) completeBrief(ctx context.Context, brief string) string {
	if !h.nudgeOn(nudgeCompleteAsk) {
		return brief
	}
	c, ok := h.checkComplete(ctx, "A brief from a meeting's list the person approved", brief)
	if !ok || c.Complete || c.Rewrite == "" {
		return brief
	}
	out := c.Rewrite
	if c.Blocking != "" {
		out += "\nOpen question: " + c.Blocking + "\nAssumed (the person approved the list; nothing waits on them): " + nameOr(c.Recommend, "your best reading")
	}
	return out
}

// reportFile is an investigation's report as asks set --report names it:
// the file's absolute path, or why not (none, not a file, empty).
func (h *Harness) reportFile(p string) (string, error) {
	p = expandFolder(p)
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
