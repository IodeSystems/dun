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
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/findings"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Improve the process (docs/product.md F20; docs/notes/improve-process.md).
// dund reads an investigation's findings from its report and tells the
// investigation's session ("[dun] findings by dun"). That session lists
// them for the person on one approve ask, intake's shape: a step, its doc
// and raw artifact a file with a box per finding, which the person unticks
// or edits in place. The approval (dund's plan-answer control, with its
// copy of the version shown, its subject the investigation) starts an ask
// for each ticked finding: a request from the investigation, its done when
// the fix with its measure passing, a child in the investigation's folder.

// findingsDoneWhen is the pick step's done when.
const findingsDoneWhen = "the person approves or rejects the picks"

// pickList is one investigation's pick as dun keeps it (<plan dir>/
// findings.json): the investigation, its words and folder, the step and
// dund's ask on it, the file, its state (intake's list states), the copy
// dund made of the version approved, and each pick's outcome. The one
// record of a pick's state.
type pickList struct {
	Inv      string `json:"inv"`
	Words    string `json:"words"`
	Folder   string `json:"folder"`
	Step     string `json:"step"`
	Ask      string `json:"ask,omitempty"`
	File     string `json:"file"`
	State    string `json:"state"`
	Approved string `json:"approved,omitempty"`
	Why      string `json:"why,omitempty"`
	// Again: asked again once, its approval having no subject
	// (errReapprove).
	Again bool   `json:"again,omitempty"`
	Picks []pick `json:"picks,omitempty"`
	// Lessons are the rule changes proposed for its findings whose lesson
	// was seen in another investigation.
	Lessons []lesson `json:"lessons,omitempty"`
}

// lesson is one proposed rule change: the lesson's key, the finding here
// and the one seen before, its fix, the rule file (relative to the
// folder), the text proposed, its step and proposal, its state (intake's
// list states, then lineDone or lineSkipped) and what dun did: the rule
// line approved and the fix ask that writes it, or why not.
type lesson struct {
	Key      string `json:"key"`
	Finding  string `json:"finding"`
	Seen     string `json:"seen"`
	Fix      string `json:"fix,omitempty"`
	File     string `json:"file"`
	Text     string `json:"text"`
	Step     string `json:"step"`
	Proposal string `json:"proposal"`
	State    string `json:"state"`
	Line     string `json:"line,omitempty"`
	Item     string `json:"item,omitempty"`
	Why      string `json:"why,omitempty"`
	// Again: proposed again once, its approval having no subject
	// (errReapprove).
	Again bool `json:"again,omitempty"`
}

// pick is one finding of an approved pick: as approved (its fix and
// measure), its state (intake's line states, or skipped when not
// ticked), the ask it became, and why when it did not.
type pick struct {
	Finding string `json:"finding"`
	Fix     string `json:"fix"`
	Measure string `json:"measure"`
	Picked  bool   `json:"picked"`
	State   string `json:"state"`
	Item    string `json:"item,omitempty"`
	Why     string `json:"why,omitempty"`
}

type findingsRecord struct {
	Lists []pickList `json:"lists"`
}

func (h *Harness) findingsPath() string { return filepath.Join(h.planDir(), "findings.json") }

func (h *Harness) readFindings() findingsRecord {
	var r findingsRecord
	if b, err := os.ReadFile(h.findingsPath()); err == nil {
		_ = json.Unmarshal(b, &r)
	}
	return r
}

func (h *Harness) saveFindings(r findingsRecord) error {
	if err := os.MkdirAll(h.planDir(), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(h.findingsPath(), b, 0o600)
}

// editPicks changes the pick of investigation inv under findingsMu; false
// when there is none or f says so.
func (h *Harness) editPicks(inv string, f func(l *pickList) bool) (pickList, bool) {
	h.control.findingsMu.Lock()
	defer h.control.findingsMu.Unlock()
	r := h.readFindings()
	for i := range r.Lists {
		if r.Lists[i].Inv != inv {
			continue
		}
		if !f(&r.Lists[i]) {
			return r.Lists[i], false
		}
		if h.saveFindings(r) != nil {
			return r.Lists[i], false
		}
		return r.Lists[i], true
	}
	return pickList{}, false
}

// picksOf is the pick of investigation inv, or of the pick step step.
func (h *Harness) picksOf(inv, step string) (pickList, bool) {
	for _, l := range h.readFindings().Lists {
		if (inv != "" && l.Inv == inv) || (step != "" && l.Step == step) {
			return l, true
		}
	}
	return pickList{}, false
}

// noteFindings keeps dund's findings notice (Notice: dund's frame) for
// the turn that reads it, once per text; any other notice is not kept.
func (h *Harness) noteFindings(text string) {
	text = strings.TrimSpace(text)
	if !findings.IsNotice(text) {
		return
	}
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	if slices.Contains(h.control.dundFindings, text) { // the inbox keeps one of the same text too (tell)
		return
	}
	if len(h.control.dundFindings) >= 64 { // a turn reads them; none for long
		h.control.dundFindings = h.control.dundFindings[1:]
	}
	h.control.dundFindings = append(h.control.dundFindings, text)
}

// takeFindings: block is one of dund's findings notices (noteFindings),
// taken off the list: each acts once.
func (h *Harness) takeFindings(block string) bool {
	block = strings.TrimSpace(block)
	h.control.mu.Lock()
	defer h.control.mu.Unlock()
	i := slices.Index(h.control.dundFindings, block)
	if i < 0 {
		return false
	}
	h.control.dundFindings = slices.Delete(h.control.dundFindings, i, i+1)
	return true
}

// findingsTurn is CompleteAsk's look at a turn's text after intake's. The
// text is a digest of notices, "\n\n" between them (tell), and may carry
// the person's words. dund's findings notice, as its frame brought it
// (takeFindings), lists each investigation's findings for the person;
// dun's notices of a pick step (an edit of its file, its answer's wake)
// ask again or are dropped. Those are taken out: rest is the text left,
// for the turn ("" none), note the line the person sees, handled false
// when none was findings'. A line in a peer's message that reads as dund's
// notice is the peer's words: it stays in rest and starts nothing.
func (h *Harness) findingsTurn(ctx context.Context, text string) (rest, note string, handled bool) {
	h.findingsResume()
	var dunds []string
	rest, handled = takeNotices(text, func(block, head string) bool {
		switch {
		case findings.IsNotice(head):
			if h.takeFindings(block) {
				dunds = append(dunds, block)
				return true
			}
			return false
		case !strings.HasPrefix(head, plansvc.NoticeMark):
			return false
		}
		m := noticeStep.FindStringSubmatch(head)
		if m == nil {
			return false
		}
		if h.lessonStep(m[1]) { // its answer is the control's: no turn applies it
			return true
		}
		pl, ok := h.picksOf("", m[1])
		if !ok {
			return false
		}
		if strings.Contains(head, "artifact "+filepath.Base(pl.File)+" edited") {
			h.picksEdited(ctx, pl.Inv)
		}
		return true
	})
	if !handled {
		return text, "", false
	}
	var notes []string
	for _, inv := range findings.Picks(strings.Join(dunds, "\n")) {
		if n, err := h.findingsPick(ctx, inv); err != nil {
			notes = append(notes, "Findings of ask:"+inv+": no pick list ("+err.Error()+").")
		} else if n != "" {
			notes = append(notes, n)
		}
	}
	return rest, strings.Join(notes, " "), true
}

// findingsOn: this session can list findings for the person: dund keeps
// its asks, its Your asks, and spawns its children.
func (h *Harness) findingsOn() bool {
	if h.askNodeLink() == nil {
		return false
	}
	if _, err := h.yourAsksLink(); err != nil {
		return false
	}
	_, ok := h.cfg.Peers.(PlanOwnerLink)
	return ok
}

// investigation is the person's open item id, an investigation with
// findings.
func (h *Harness) investigation(ctx context.Context, id string) (proto.YourAsk, error) {
	link, err := h.yourAsksLink()
	if err != nil {
		return proto.YourAsk{}, err
	}
	all, err := link.RecordAsks(ctx, proto.YoursRecord{List: true, All: true, Archived: true})
	if err != nil {
		return proto.YourAsk{}, err
	}
	for _, it := range all {
		if it.ID == id {
			if it.Kind != proto.YoursInvestigation || len(it.Findings) == 0 {
				return it, fmt.Errorf("ask:%s is not an investigation with findings", id)
			}
			return it, nil
		}
	}
	return proto.YourAsk{}, fmt.Errorf("no open ask:%s", id)
}

// pickText is the pick's file: the investigation and its folder (sub,
// what the approval is for), a box per finding, every one ticked, then
// the evidence.
func pickText(inv proto.YourAsk, sub proto.AskSubject) string {
	var b strings.Builder
	b.WriteString("# Pick fixes: " + inv.Words + "\n\n" + subjectLines(sub) + "\n")
	b.WriteString("Untick a finding to leave it out ([x] picked, [ ] not), or fix its words or its measure in place. Approve starts an ask for each picked finding; it is done when its measure passes.\n\n")
	for _, f := range inv.Findings {
		fmt.Fprintf(&b, "- [x] %s: %s | fix: %s | measure: `%s`\n", f.ID, f.Claim, f.Fix, f.Measure)
	}
	b.WriteString("\n## Evidence\n\n")
	for _, f := range inv.Findings {
		fmt.Fprintf(&b, "- %s: %s\n", f.ID, strings.Join(f.Evidence, "; "))
	}
	b.WriteString("\nThe report: " + inv.Report + "\n")
	return b.String()
}

// pickLine is a finding's line in the pick file.
var pickLine = regexp.MustCompile(`^\s*[-*]\s+\[([ xX])\]\s+([Ff]\d+)\s*:\s*(.*)$`)

// parsePicks is the pick file's findings, as the person left them: ticked
// or not, its fix and its measure.
func parsePicks(text string) []pick {
	var out []pick
	for _, s := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(s), "## ") {
			break
		}
		m := pickLine.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		p := pick{Finding: strings.ToLower(m[2]), Picked: m[1] != " "}
		// The measure last, a command in backticks that may hold " | "
		// itself; the fix before it.
		head, measure, ok := cutLast(m[3], " | measure:")
		if ok {
			p.Measure = findings.Command(measure)
		}
		if _, fix, ok := strings.Cut(head, " | fix:"); ok {
			p.Fix = strings.TrimSpace(fix)
		}
		out = append(out, p)
	}
	return out
}

// cutLast is strings.Cut at sep's last place.
func cutLast(s, sep string) (before, after string, found bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

// pickQuestion is the pick's ask.
func pickQuestion(text, words string) string {
	n := 0
	for _, p := range parsePicks(text) {
		if p.Picked {
			n++
		}
	}
	return fmt.Sprintf("Start a fix for these %d findings of %s?", n, words)
}

// pickWhy is the pick ask's why.
const pickWhy = "untick a finding to leave it out, or fix its words or its measure in place; approve starts an ask for each ticked one"

// findingsPick lists investigation inv's findings for the person: the
// file, a step, the ask. Once per investigation. It returns the line the
// person sees.
func (h *Harness) findingsPick(ctx context.Context, id string) (string, error) {
	if !h.findingsOn() {
		return "", errors.New("this session runs without dund's asks and spawns")
	}
	if _, ok := h.picksOf(id, ""); ok {
		return "", nil // listed already: dund's notice again
	}
	inv, err := h.investigation(ctx, id)
	if err != nil {
		return "", err
	}
	file := filepath.Join(h.sessionDir(), "findings-"+id+".md")
	sub := subjectOf(inv)
	text := pickText(inv, sub)
	if err := writePlanFile(file, text); err != nil {
		return "", err
	}
	var step string
	if err := h.planEdit(func(g *taskgraph.Graph) error {
		if g.Goal == "" {
			g.Goal = plansvc.AsksGoal
		}
		nd, err := planfile.Add(g, "Pick fixes: "+inv.Words, "", nil, findingsDoneWhen, "", "")
		if err != nil {
			return err
		}
		step = nd.ID
		return docBlock(g, step, pickQuestion(text, inv.Words), pickWhy, file)
	}); err != nil {
		return "", err
	}
	h.settlePlan()
	l := pickList{Inv: id, Words: inv.Words, Folder: sub.Folder, Step: step, File: file, State: intakeAsked}
	if l.Ask, err = h.docAsk(ctx, step, sub); err != nil {
		return "", err
	}
	if link, err := h.yourAsksLink(); err == nil {
		_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: id, Steps: []string{step}}}})
	}
	h.control.findingsMu.Lock()
	r := h.readFindings()
	r.Lists = append(r.Lists, l)
	err = h.saveFindings(r)
	h.control.findingsMu.Unlock()
	if err != nil {
		return "", err
	}
	note := fmt.Sprintf("Findings of %s: %d, listed for you to pick (%s).", inv.Words, len(inv.Findings), file)
	for _, f := range inv.Findings {
		if f.Seen == nil {
			continue
		}
		switch ok, why, err := h.lessonPropose(ctx, inv, sub, f); {
		case err != nil:
			note += " The lesson " + f.Lesson + " (found twice) was not proposed: " + err.Error() + "."
		case ok:
			note += " The lesson " + f.Lesson + " was found twice: a rule change is proposed for you to approve."
		default:
			note += " The lesson " + f.Lesson + " was found again: not proposed, " + why + "."
		}
	}
	return note, nil
}

// picksEdited is the person's edit of inv's pick file: asked again as it
// is, so the card shows it. A pick already answered is not asked again.
func (h *Harness) picksEdited(ctx context.Context, inv string) {
	l, ok := h.picksOf(inv, "")
	if !ok || l.State != intakeAsked {
		return
	}
	_ = h.planEdit(func(g *taskgraph.Graph) error {
		if nd := g.Get(l.Step); nd != nil {
			planfile.SetMeta(nd, planfile.MetaAsk, pickQuestion(readOr(l.File), l.Words))
		}
		return nil
	})
	h.settlePlan()
	if id, err := h.docAsk(ctx, l.Step, l.subject()); err == nil {
		h.editPicks(inv, func(x *pickList) bool { x.Ask = id; return x.State == intakeAsked })
	}
}

// subject is what l's ask is for: the investigation and its folder.
func (l pickList) subject() proto.AskSubject {
	return proto.AskSubject{Item: l.Inv, Folder: l.Folder}
}

// findingsAnswered is dund's plan-answer control on a pick step, as
// intake's: an approval naming the copy that is the file now starts the
// picks off the caller; another asks again; a rejection drops the step.
// False when step is no waiting pick's.
func (h *Harness) findingsAnswered(c proto.PlanAnswerCtl) bool {
	approved, copyOf, hash := answeredCopy(c)
	same, again := false, false
	if h.lessonAnswered(c) {
		return true
	}
	l, ok := h.picksOf("", c.Step)
	if !ok {
		return false
	}
	l, ok = h.editPicks(l.Inv, func(l *pickList) bool {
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
			again = true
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
			return planfile.SetStatus(g, l.Step, taskgraph.Dropped, "the person rejected the picks: no fix started")
		})
	case same:
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			return planfile.SetStatus(g, l.Step, taskgraph.Done, "the person approved the picks: dun starts their fixes")
		})
	default:
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			return docBlock(g, l.Step, pickQuestion(readOr(l.File), l.Words), pickWhy, l.File)
		})
	}
	h.settlePlan()
	switch {
	case same:
		h.offCaller(func() { h.findingsStart(context.Background(), l.Inv) })
	case approved:
		h.offCaller(func() {
			if id, err := h.docAsk(context.Background(), l.Step, l.subject()); err == nil {
				h.editPicks(l.Inv, func(x *pickList) bool { x.Ask = id; return true })
			}
			h.notify("Fixes for " + l.Words + ": nothing started, the picks changed after the version you approved: approve them again as they are now (" + l.File + ").")
		})
	}
	return true
}

// findingsResume carries on each approved pick not finished (an engine
// stopped while it ran).
func (h *Harness) findingsResume() {
	for _, l := range h.readFindings().Lists {
		if l.State == intakeApproved {
			inv := l.Inv
			h.offCaller(func() { h.findingsStart(context.Background(), inv) })
		}
		for k, x := range l.Lessons {
			if x.State == intakeApproved { // approved, its fix not yet started: an engine stopped
				inv, k := l.Inv, k
				h.offCaller(func() { h.lessonFix(context.Background(), inv, k) })
			}
		}
	}
}

// findingsStart carries out inv's approved pick, one finding at a time,
// each one's state written before and after its act. What drives each act
// is dund's (trusted.go): the approval, the version approved and its
// picks, and its subject, the investigation and its folder (pickTrusted),
// and whether a fix exists (dundFrom); findings.json only says where this
// engine got to.
func (h *Harness) findingsStart(ctx context.Context, inv string) {
	h.control.mu.Lock()
	if h.control.findingsRunning == nil {
		h.control.findingsRunning = map[string]bool{}
	}
	if h.control.findingsRunning[inv] {
		h.control.mu.Unlock()
		return
	}
	h.control.findingsRunning[inv] = true
	h.control.mu.Unlock()
	defer func() {
		h.control.mu.Lock()
		delete(h.control.findingsRunning, inv)
		h.control.mu.Unlock()
	}()
	l, ok := h.picksOf(inv, "")
	if !ok || l.State != intakeApproved {
		return
	}
	t, err := h.pickTrusted(ctx, l)
	if errors.Is(err, errReapprove) && !l.Again {
		h.editPicks(inv, func(x *pickList) bool { x.State, x.Again = intakeAsked, true; return true })
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			reopen(g, l.Step, err.Error())
			return docBlock(g, l.Step, pickQuestion(readOr(l.File), l.Words), pickWhy, l.File)
		})
		h.settlePlan()
		if id, err := h.docAsk(ctx, l.Step, l.subject()); err == nil {
			h.editPicks(inv, func(x *pickList) bool { x.Ask = id; return true })
		}
		h.notify("Fixes for " + l.Words + ": nothing started, " + err.Error() + " (" + l.File + ").")
		return
	}
	if errors.Is(err, errReapprove) {
		err = rollbackWhy(true)
	}
	if errors.Is(err, errNotApproved) {
		h.editPicks(inv, func(x *pickList) bool { x.State, x.Why = intakeRefused, err.Error(); return true })
		h.refusedOn(ctx, inv, "nothing started: "+err.Error())
		h.notify("Fixes for " + l.Words + ": nothing started, " + err.Error() + ".")
		return
	}
	if err != nil {
		h.notify("Fixes for " + l.Words + ": nothing started yet, " + err.Error() + "; they start at this session's next turn.")
		return
	}
	h.editPicks(inv, func(x *pickList) bool { x.Picks = t.Picks; return true })
	for k, p := range t.Picks {
		if p.State == lineDone || p.State == lineSkipped || p.State == lineUnknown {
			continue
		}
		if !p.Picked {
			h.setPick(inv, k, func(p *pick) { p.State, p.Why = lineSkipped, "not picked" })
			continue
		}
		// A fix in dund's record already (a restart, or a record reset):
		// never a second child.
		if state, item, why, found := h.pickExisting(ctx, t, p); found {
			h.setPick(inv, k, func(p *pick) { p.State, p.Item, p.Why = state, item, why })
			continue
		}
		h.setPick(inv, k, func(p *pick) { p.State = lineStarting })
		item, why := h.pickAct(ctx, t, p, func(id string) { h.setPick(inv, k, func(p *pick) { p.Item = proto.KindAsk + ":" + id }) })
		h.setPick(inv, k, func(p *pick) {
			if why != "" {
				p.State, p.Why = lineSkipped, why
			} else {
				p.State, p.Item = lineDone, item
			}
		})
	}
	h.editPicks(inv, func(x *pickList) bool { x.State = intakeStarted; return true })
	if x, ok := h.picksOf(inv, ""); ok {
		h.notify(picksOutcome(x))
	}
}

// trustedPick is an approved pick as dund's record has it now: the
// investigation, its folder, the version approved and its picks.
type trustedPick struct {
	Inv    proto.YourAsk
	Folder string
	Text   string
	Picks  []pick
}

// pickTrusted reads l's pick from dund's decision (trusted.go): the
// version approved on l's step, its hash dund's, and its subject, the
// investigation (this session's, with findings, the one l is of) and its
// folder. The picks are parsed from that version; each keeps this
// engine's progress from findings.json where it is of the same finding
// (progress only: pickExisting asks dund before any act).
func (h *Harness) pickTrusted(ctx context.Context, l pickList) (trustedPick, error) {
	text, it, folder, err := h.dundApproved(ctx, l.Step, l.Approved, proto.YoursInvestigation)
	t := trustedPick{Inv: it, Folder: folder, Text: text}
	switch {
	case err != nil:
		return t, err
	case it.ID != l.Inv:
		return t, fmt.Errorf("%w: the approval is for ask:%s, not ask:%s", errNotApproved, it.ID, l.Inv)
	case len(it.Findings) == 0:
		return t, fmt.Errorf("%w: ask:%s has no findings", errNotApproved, it.ID)
	}
	t.Picks = parsePicks(t.Text)
	for i := range t.Picks {
		if j := slices.IndexFunc(l.Picks, func(p pick) bool { return p.Finding == t.Picks[i].Finding }); j >= 0 {
			was := l.Picks[j]
			t.Picks[i].State, t.Picks[i].Item, t.Picks[i].Why = was.State, was.Item, was.Why
		}
	}
	return t, nil
}

// pickExisting is p's fix in dund's record (an ask from the investigation
// fixing p's finding), found or not. With its child on it: done. Without:
// unknown, as its spawn may or may not have gone. dund not read: unknown,
// so nothing starts twice.
func (h *Harness) pickExisting(ctx context.Context, t trustedPick, p pick) (state, item, why string, found bool) {
	fix, ok, err := h.dundFrom(ctx, t.Inv.ID, func(it proto.YourAsk) bool { return it.Fixes == p.Finding })
	switch {
	case err != nil:
		return lineUnknown, p.Item, "not started, " + err.Error() + ": see whether it did", true
	case !ok:
		return "", "", "", false
	case len(fix.Agents) > 0:
		return lineDone, proto.KindAsk + ":" + fix.ID, "", true
	}
	return lineUnknown, proto.KindAsk + ":" + fix.ID, "its ask was recorded and its child was not: see whether it started", true
}

// setPick changes pick k of inv's pick.
func (h *Harness) setPick(inv string, k int, f func(p *pick)) {
	h.editPicks(inv, func(x *pickList) bool {
		if k >= len(x.Picks) {
			return false
		}
		f(&x.Picks[k])
		return true
	})
}

// picksOutcome is the line the person sees when a pick has started.
func picksOutcome(l pickList) string {
	var started, left []string
	for _, p := range l.Picks {
		switch {
		case p.State == lineDone:
			started = append(started, p.Finding+" "+p.Item)
		case p.Picked:
			left = append(left, p.Finding+" ("+p.Why+")")
		}
	}
	s := "Fixes for " + l.Words + ": started " + orNone(strings.Join(started, ", "))
	if len(left) > 0 {
		s += "; not started " + strings.Join(left, ", ")
	}
	return s + ". Your asks has them under " + proto.KindAsk + ":" + l.Inv + "."
}

// fixDoneWhen is a picked finding's ask's done when: the fix, then its
// measure in backticks, so the existing done check runs it
// (planfile.CheckCommand reads the first span in backticks: the fix's
// own backticks become ').
func fixDoneWhen(p pick) string {
	return strings.ReplaceAll(p.Fix, "`", "'") + "; `" + p.Measure + "` passes"
}

// pickAct starts one picked finding: a request from the investigation, a
// child in its folder (dund's) with the finding as its brief, completed
// by the F22 check. The address it made, or why it did not start.
func (h *Harness) pickAct(ctx context.Context, t trustedPick, p pick, recorded func(id string)) (string, string) {
	switch {
	case p.Measure == "":
		return "", "no measure: a command in backticks"
	case p.Fix == "":
		return "", "no fix"
	}
	link, err := h.yourAsksLink()
	if err != nil {
		return "", err.Error()
	}
	spawn, _ := h.cfg.Peers.(PlanOwnerLink)
	if spawn == nil {
		return "", "no dund to start it"
	}
	f := proto.Finding{ID: p.Finding}
	if i := slices.IndexFunc(t.Inv.Findings, func(f proto.Finding) bool { return f.ID == p.Finding }); i >= 0 {
		f = t.Inv.Findings[i]
	}
	words := p.Finding + " of " + t.Inv.Words + ": " + p.Fix
	if len(words) > 300 {
		words = words[:300]
	}
	got, err := link.RecordAsks(ctx, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: words,
		Message: proto.YourQuote{Text: t.Text}, From: t.Inv.ID, Fixes: p.Finding, DoneWhen: fixDoneWhen(p)}}})
	if err != nil || len(got) == 0 {
		return "", fmt.Sprintf("not recorded: %v", err)
	}
	id := got[0].ID
	recorded(id) // before the spawn: a restart finds the ask (pickExisting)
	brief := h.completeBrief(ctx, fixBrief(t, f, p)) + intakeTail(id, intakeNew)
	b := 0.0
	kid, err := spawn.SpawnOwner(ctx, PlanSpawnRequest{Brief: brief + rulesNoticeIn(t.Folder), Folder: t.Folder, Budget: &b})
	if err != nil {
		return "", "not started: " + err.Error()
	}
	_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: id, State: proto.YoursWorking, Agents: []string{kid.ID}}}})
	return proto.KindAsk + ":" + id, ""
}

// fixBrief is a picked finding's task: the fix and its measure as the
// person approved them, with the finding's claim and evidence.
func fixBrief(t trustedPick, f proto.Finding, p pick) string {
	return p.Fix + "\n\nDone when: " + fixDoneWhen(p) + "\nFolder: " + t.Folder +
		"\n\nThe finding (" + p.Finding + " of the investigation " + proto.KindAsk + ":" + t.Inv.ID + ", " + t.Inv.Words + "): " + nameOr(f.Claim, "see the report") +
		"\nIts evidence:\n- " + nameOr(strings.Join(f.Evidence, "\n- "), "the report's") +
		"\n\nThe person picked it for a fix. Its measure, `" + p.Measure + "`, is the ask's done check: done is refused until it passes."
}

// lessonStep: step is a lesson's proposal.
func (h *Harness) lessonStep(step string) bool {
	for _, l := range h.readFindings().Lists {
		if slices.ContainsFunc(l.Lessons, func(x lesson) bool { return x.Step == step }) {
			return true
		}
	}
	return false
}

// ruleFile is the rule file a lesson's change is proposed for, relative
// to folder: the folder's AGENTS.md, else its docs/nudges.md, else
// AGENTS.md (made by the change).
func ruleFile(folder string) string {
	for _, f := range []string{"AGENTS.md", filepath.Join("docs", "nudges.md")} {
		if st, err := os.Stat(filepath.Join(folder, f)); err == nil && st.Mode().IsRegular() {
			return f
		}
	}
	return "AGENTS.md"
}

// lessonText is the proposal's text: the investigation and its folder
// (what the approval is for), the lesson, both findings, the rule file and
// the rule.
func lessonText(inv proto.YourAsk, sub proto.AskSubject, file string, f proto.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# A lesson found twice: %s\n\n%s\n", f.Lesson, subjectLines(sub))
	fmt.Fprintf(&b, "- %s %s: %s (fix: %s)\n", f.Seen.Item, f.Seen.Finding, f.Seen.Claim, f.Seen.Fix)
	fmt.Fprintf(&b, "- %s:%s %s: %s (fix: %s)\n\n", proto.KindAsk, inv.ID, f.ID, f.Claim, f.Fix)
	fmt.Fprintf(&b, "The rule file: %s\n\n", filepath.Join(sub.Folder, file))
	fmt.Fprintf(&b, "The rule, added to it:\n\n- %s: %s. Found twice (%s %s, %s:%s %s).\n", f.Lesson, f.Fix, f.Seen.Item, f.Seen.Finding, proto.KindAsk, inv.ID, f.ID)
	return b.String()
}

// lessonPropose proposes the rule change for finding f, whose lesson was
// seen in another investigation: one proposal for the person, its subject
// the investigation, the change not made. Once per key for the person
// (lessonProposed): a key proposed or started is not proposed again; a
// key rejected is again only with another fix. The outcome goes on the
// investigation's item (Lessons). Proposed false: not proposed, and why.
func (h *Harness) lessonPropose(ctx context.Context, inv proto.YourAsk, sub proto.AskSubject, f proto.Finding) (proposed bool, why string, err error) {
	if l, ok := h.picksOf(inv.ID, ""); ok && slices.ContainsFunc(l.Lessons, func(x lesson) bool { return x.Finding == f.ID }) {
		return false, "proposed already", nil
	}
	if why := h.lessonProposed(ctx, f); why != "" {
		return false, why, nil
	}
	file := ruleFile(sub.Folder)
	if link := linkUnder(sub.Folder, file); link != "" { // the person never approves a write through a link
		return false, link + " is a symlink: no rule is proposed through a link", nil
	}
	text := lessonText(inv, sub, file, f)
	p, err := h.propose(ctx, plansvc.ProposeOpts{
		Artifacts: []proto.Artifact{{Name: lessonArtifact(f.Lesson), Text: text, Mime: "text/markdown"}},
		Use:       "dun starts a fix that adds the rule line to " + filepath.Join(sub.Folder, file),
		Why:       "the lesson " + f.Lesson + " was found in two investigations: " + f.Seen.Item + " " + f.Seen.Finding + " and " + proto.KindAsk + ":" + inv.ID + " " + f.ID,
		TLDR:      "Add a rule for " + f.Lesson + " to " + file + ": it was found twice.",
		Risks:     "a rule every agent in " + sub.Folder + " reads; nothing changes until you approve; then a fix ask adds the line as you approve it, done when the file has it",
		Subject:   &sub,
	})
	if err != nil {
		return false, "", err
	}
	h.editPicks(inv.ID, func(x *pickList) bool {
		x.Lessons = append(x.Lessons, lesson{Key: f.Lesson, Finding: f.ID, Seen: f.Seen.Item + " " + f.Seen.Finding, Fix: f.Fix, File: file, Text: text,
			Step: p.Step, Proposal: p.ID, State: intakeAsked})
		return true
	})
	h.lessonOutcome(ctx, inv.ID, proto.LessonOutcome{Key: f.Lesson, Finding: f.ID, Fix: f.Fix, Proposal: p.ID, State: proto.LessonProposed, File: filepath.Join(sub.Folder, file)})
	return true, "", nil
}

// linkUnder is the first part of rel's path under folder that is a
// symlink (Lstat each; a part not there yet is none), "" none.
func linkUnder(folder, rel string) string {
	cur := folder
	for _, part := range strings.Split(filepath.Clean(rel), string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			return ""
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return cur
		}
	}
	return ""
}

// lessonArtifact is a lesson's proposal's artifact name.
func lessonArtifact(key string) string { return "lesson-" + key + ".md" }

// lessonProposed is why f's lesson is not proposed again, from the
// person's investigations in dund's record (any session's): proposed or
// started there, or rejected with the same fix ("" propose it).
func (h *Harness) lessonProposed(ctx context.Context, f proto.Finding) string {
	all, err := h.dundItems(ctx)
	if err != nil {
		return ""
	}
	for _, it := range all {
		for _, o := range it.Lessons {
			switch {
			case o.Key != f.Lesson:
			case o.State == proto.LessonStarted:
				return "its rule's fix started already (" + proto.KindAsk + ":" + it.ID + " " + o.Finding + ")"
			case o.State == proto.LessonProposed:
				return "its rule is proposed already (" + proto.KindAsk + ":" + it.ID + " " + o.Finding + ")"
			case o.State == proto.LessonRejected && strings.EqualFold(strings.TrimSpace(o.Fix), strings.TrimSpace(f.Fix)):
				return "you rejected its rule with this fix (" + proto.KindAsk + ":" + it.ID + " " + o.Finding + ")"
			}
		}
	}
	return ""
}

// lessonOutcome puts o on investigation inv's item.
func (h *Harness) lessonOutcome(ctx context.Context, inv string, o proto.LessonOutcome) {
	if link, err := h.yourAsksLink(); err == nil {
		_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: inv, Lessons: []proto.LessonOutcome{o}}}})
	}
}

// lessonAnswered is dund's plan-answer control on a lesson's proposal
// (answeredCopy's words): approved, its fix starts (lessonFix); rejected,
// nothing changes. False when step is no waiting lesson's.
func (h *Harness) lessonAnswered(c proto.PlanAnswerCtl) bool {
	var inv string
	k := -1
	for _, l := range h.readFindings().Lists {
		for i, x := range l.Lessons {
			if x.Step == c.Step && x.State == intakeAsked {
				inv, k = l.Inv, i
			}
		}
	}
	if k < 0 {
		return false
	}
	approved, _, _ := answeredCopy(c)
	l, ok := h.editPicks(inv, func(x *pickList) bool {
		if x.Lessons[k].State != intakeAsked {
			return false
		}
		x.Lessons[k].State = map[bool]string{true: intakeApproved, false: intakeRejected}[approved]
		return true
	})
	if !ok {
		return true
	}
	x := l.Lessons[k]
	if !approved {
		h.offCaller(func() {
			h.lessonOutcome(context.Background(), inv, proto.LessonOutcome{Key: x.Key, Finding: x.Finding, State: proto.LessonRejected})
		})
		return true
	}
	h.offCaller(func() { h.lessonFix(context.Background(), inv, k) })
	return true
}

// lessonFix starts an approved rule change as a fix ask: a request from
// the investigation, its brief the rule line and file approved, its done
// when the line in the file (ruleDoneWhen), a child in the folder. dun
// writes no file: the child does, through its own tools, and the grep is
// the check. The line, the file and the investigation are dund's
// (lessonApproved); dund's record of an ask from the investigation with
// the same words stops a second one. The outcome goes on the item and to
// the person.
func (h *Harness) lessonFix(ctx context.Context, inv string, k int) {
	key := fmt.Sprintf("lesson %s %d", inv, k)
	h.control.mu.Lock()
	if h.control.findingsRunning == nil {
		h.control.findingsRunning = map[string]bool{}
	}
	if h.control.findingsRunning[key] {
		h.control.mu.Unlock()
		return
	}
	h.control.findingsRunning[key] = true
	h.control.mu.Unlock()
	defer func() {
		h.control.mu.Lock()
		delete(h.control.findingsRunning, key)
		h.control.mu.Unlock()
	}()
	l, ok := h.picksOf(inv, "")
	if !ok || k >= len(l.Lessons) || l.Lessons[k].State != intakeApproved {
		return
	}
	x := l.Lessons[k]
	set := func(state, line, item, why string) {
		h.editPicks(inv, func(p *pickList) bool {
			p.Lessons[k].State, p.Lessons[k].Line, p.Lessons[k].Item, p.Lessons[k].Why = state, line, item, why
			return true
		})
	}
	a, err := h.lessonApproved(ctx, inv, x)
	if errors.Is(err, errReapprove) && !x.Again {
		h.lessonAgain(ctx, l, k, err)
		return
	}
	if errors.Is(err, errReapprove) {
		err = rollbackWhy(true)
	}
	if errors.Is(err, errNotApproved) {
		set(lineSkipped, "", "", err.Error())
		h.notify("The rule for " + x.Key + ": not started, " + err.Error() + ".")
		return
	}
	if err != nil {
		h.notify("The rule for " + x.Key + ": not started yet, " + err.Error() + "; dun tries again at this session's next turn.")
		return
	}
	words := "rule " + x.Key + ": " + a.line
	if len(words) > 300 {
		words = words[:300]
	}
	if fix, found, err := h.dundFrom(ctx, a.inv.ID, func(it proto.YourAsk) bool { return it.Words == words }); err != nil {
		h.notify("The rule for " + x.Key + ": not started yet, " + err.Error() + "; dun tries again at this session's next turn.")
		return
	} else if found && len(fix.Agents) == 0 { // recorded, its child maybe not: never twice
		set(lineUnknown, a.line, proto.KindAsk+":"+fix.ID, "its ask was recorded and its child was not: see whether it started")
		h.notify("The rule for " + x.Key + ": " + proto.KindAsk + ":" + fix.ID + " was recorded and its child was not: see whether it started.")
		return
	} else if found { // started already, by dund's record: never twice
		item := proto.KindAsk + ":" + fix.ID
		h.lessonOutcome(ctx, inv, proto.LessonOutcome{Key: x.Key, Finding: a.finding, State: proto.LessonStarted, File: a.file, Line: a.line, Item: item})
		set(lineDone, a.line, item, "")
		return
	}
	item, why := h.lessonAct(ctx, a, words)
	if why != "" {
		set(lineSkipped, a.line, item, why)
		h.notify("The rule for " + x.Key + ": not started, " + why + ".")
		return
	}
	h.lessonOutcome(ctx, inv, proto.LessonOutcome{Key: x.Key, Finding: a.finding, State: proto.LessonStarted, File: a.file, Line: a.line, Item: item})
	set(lineDone, a.line, item, "")
	h.notify("The rule for " + x.Key + ": " + item + " adds it to " + a.file + ", done when the file has the line: " + a.line)
}

// lessonAgain proposes lesson k of l again, once, the text as first
// proposed, its subject the investigation: its approval had no subject
// (errReapprove, a dund rolled back).
func (h *Harness) lessonAgain(ctx context.Context, l pickList, k int, why error) {
	x := l.Lessons[k]
	sub := l.subject()
	p, err := h.propose(ctx, plansvc.ProposeOpts{
		Artifacts: []proto.Artifact{{Name: lessonArtifact(x.Key), Text: x.Text, Mime: "text/markdown"}},
		Use:       "dun starts a fix that adds the rule line to " + filepath.Join(sub.Folder, x.File),
		Why:       why.Error() + ": the lesson " + x.Key + " was found in two investigations",
		TLDR:      "Add a rule for " + x.Key + " to " + x.File + ": approve again.",
		Risks:     "a rule every agent in " + sub.Folder + " reads; nothing changes until you approve",
		Subject:   &sub,
	})
	if err != nil {
		h.notify("The rule for " + x.Key + ": not started, " + why.Error() + "; it was not asked again: " + err.Error() + ".")
		return
	}
	h.editPicks(l.Inv, func(y *pickList) bool {
		y.Lessons[k].Step, y.Lessons[k].Proposal, y.Lessons[k].State, y.Lessons[k].Again = p.Step, p.ID, intakeAsked, true
		return true
	})
	h.lessonOutcome(ctx, l.Inv, proto.LessonOutcome{Key: x.Key, Finding: x.Finding, Proposal: p.ID, State: proto.LessonProposed})
	h.notify("The rule for " + x.Key + ": not started, " + why.Error() + ".")
}

// lessonAct records and spawns a lesson's fix ask: the address, or why
// it did not start.
func (h *Harness) lessonAct(ctx context.Context, a approvedLesson, words string) (string, string) {
	link, err := h.yourAsksLink()
	if err != nil {
		return "", err.Error()
	}
	spawn, _ := h.cfg.Peers.(PlanOwnerLink)
	if spawn == nil {
		return "", "no dund to start it"
	}
	got, err := link.RecordAsks(ctx, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: words,
		Message: proto.YourQuote{Text: a.text}, From: a.inv.ID, DoneWhen: ruleDoneWhen(a.file, a.line)}}})
	if err != nil || len(got) == 0 {
		return "", fmt.Sprintf("not recorded: %v", err)
	}
	id := got[0].ID
	brief := "Add this line, exactly, as its own line, to " + a.file + ":\n\n" + a.line +
		"\n\nDone when: " + ruleDoneWhen(a.file, a.line) + "\nFolder: " + a.folder +
		"\n\nThe person approved this rule (the lesson " + a.key + ", found twice; " + proto.KindAsk + ":" + a.inv.ID + "). Change nothing else in the file." +
		intakeTail(id, intakeNew)
	b := 0.0
	kid, err := spawn.SpawnOwner(ctx, PlanSpawnRequest{Brief: brief + rulesNoticeIn(a.folder), Folder: a.folder, Budget: &b})
	if err != nil {
		return proto.KindAsk + ":" + id, "not started: " + err.Error()
	}
	_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: id, State: proto.YoursWorking, Agents: []string{kid.ID}}}})
	return proto.KindAsk + ":" + id, ""
}

// ruleDoneWhen is a lesson's fix's done when: the line in the file, by
// grep, in backticks so the existing done check runs it.
func ruleDoneWhen(file, line string) string {
	return "`grep -qxF " + shQuote(line) + " " + shQuote(file) + "`"
}

// shQuote is s in single quotes for a shell.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// approvedLesson is a lesson's facts as dund's decision has them: the
// investigation (its subject), its folder, the finding whose lesson it
// is, the key, the text approved, the rule file and line.
type approvedLesson struct {
	inv                                    proto.YourAsk
	folder, finding, key, text, file, line string
}

// lessonApproved is lesson x as the person approved it, all from dund's
// decision on its proposal (trusted.go): approved, its subject the
// investigation inv (this session's) and its folder; the artifact named
// for the lesson key, a key of one of its findings, naming the subject;
// the file under the folder; a line with no backtick (it would end the
// check's command). errNotApproved: dund's record says no.
func (h *Harness) lessonApproved(ctx context.Context, inv string, x lesson) (approvedLesson, error) {
	var a approvedLesson
	st, err := h.proposalStatus(ctx, x.Proposal, nil)
	switch {
	case err != nil:
		return a, fmt.Errorf("dund's record of the approval was not read: %v", err)
	case st.Status == proto.ProposalApproved && st.Subject == nil:
		return a, errReapprove
	case st.Status != proto.ProposalApproved:
		return a, fmt.Errorf("%w: dund has no approval of proposal %s (%s)", errNotApproved, x.Proposal, st.Status)
	case st.Subject.Item != inv:
		return a, fmt.Errorf("%w: proposal %s is for ask:%s, not ask:%s", errNotApproved, x.Proposal, st.Subject.Item, inv)
	}
	if a.inv, err = h.dundItem(ctx, st.Subject.Item, proto.YoursInvestigation); err != nil {
		return a, err
	}
	a.folder, a.key = filepath.Clean(st.Subject.Folder), x.Key
	fi := slices.IndexFunc(a.inv.Findings, func(f proto.Finding) bool { return f.Lesson == x.Key })
	if fi < 0 {
		return a, fmt.Errorf("%w: ask:%s has no finding with the lesson %s", errNotApproved, a.inv.ID, x.Key)
	}
	a.finding = a.inv.Findings[fi].ID
	i := slices.IndexFunc(st.Artifacts, func(ar proto.Artifact) bool { return ar.Name == lessonArtifact(x.Key) })
	if i < 0 {
		return a, fmt.Errorf("%w: the proposal approved has no %s", errNotApproved, lessonArtifact(x.Key))
	}
	a.text = st.Artifacts[i].Text
	if !strings.Contains(a.text, subjectLines(*st.Subject)) {
		return a, fmt.Errorf("%w: the text approved does not name ask:%s in %s", errNotApproved, a.inv.ID, st.Subject.Folder)
	}
	a.file, a.line = lessonParts(a.text)
	rel, err := filepath.Rel(a.folder, a.file)
	switch {
	case a.line == "":
		return a, fmt.Errorf("%w: the text approved has no rule line", errNotApproved)
	case strings.Contains(a.line, "`"):
		return a, fmt.Errorf("%w: the rule line has a backtick: a check in backticks cannot hold it", errNotApproved)
	case !filepath.IsAbs(a.file) || err != nil || rel == "." || strings.HasPrefix(rel, ".."):
		return a, fmt.Errorf("%w: %s is not under %s", errNotApproved, a.file, a.folder)
	}
	return a, nil
}

// lessonParts reads a lesson's text (lessonText, as the person left it):
// the rule file and the rule line, the first line after "The rule, added
// to it:".
func lessonParts(text string) (file, line string) {
	after := false
	for _, s := range strings.Split(text, "\n") {
		t := strings.TrimSpace(s)
		switch {
		case strings.HasPrefix(t, "The rule file:"):
			file = filepath.Clean(strings.TrimSpace(strings.TrimPrefix(t, "The rule file:")))
		case strings.HasPrefix(t, "The rule, added to it:"):
			after = true
		case after && t != "":
			return file, t
		}
	}
	return file, ""
}
