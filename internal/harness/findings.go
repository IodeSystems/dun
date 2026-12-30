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
// copy of the version shown) starts an ask for each ticked finding: a
// request from the investigation, its done when the finding's measure
// passing with the fix, a child in the investigation's folder.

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
	Picks    []pick `json:"picks,omitempty"`
	// Lessons are the rule changes proposed for its findings whose lesson
	// was seen in another investigation.
	Lessons []lesson `json:"lessons,omitempty"`
}

// lesson is one proposed rule change: the lesson's key, the finding here
// and the one seen before, its fix, the rule file (relative to the
// folder), the text proposed, its step and proposal, its state (intake's
// list states, then lineDone or lineSkipped) and what dun did: the line
// it wrote into the rule file, or why not.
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
	Why      string `json:"why,omitempty"`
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
	// Before and After are its measure's readings at the approval and at
	// its fix's done; Measured, the after ran (once).
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
	Pass     bool   `json:"pass,omitempty"`
	Measured bool   `json:"measured,omitempty"`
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
	if !strings.Contains(text, plansvc.NoticeMark) {
		return text, "", false
	}
	var left, dunds []string
	for _, block := range strings.Split(text, "\n\n") {
		head, _, _ := strings.Cut(strings.TrimSpace(block), "\n")
		head = strings.TrimSpace(head)
		switch {
		case findings.IsNotice(head) && h.takeFindings(block):
			handled = true
			dunds = append(dunds, block)
			continue
		case strings.HasPrefix(head, plansvc.NoticeMark) && !findings.IsNotice(head):
			if m := noticeStep.FindStringSubmatch(head); m != nil {
				if h.lessonStep(m[1]) { // its answer is the control's: no turn applies it
					handled = true
					continue
				}
				if pl, ok := h.picksOf("", m[1]); ok {
					handled = true
					if strings.Contains(head, "artifact "+filepath.Base(pl.File)+" edited") {
						h.picksEdited(ctx, pl.Inv)
					}
					continue
				}
			}
		}
		left = append(left, block)
	}
	if !handled {
		return text, "", false
	}
	var notes []string
	for _, fix := range findings.Dones(strings.Join(dunds, "\n")) {
		h.findingsRerun(ctx, fix)
	}
	for _, inv := range findings.Picks(strings.Join(dunds, "\n")) {
		if n, err := h.findingsPick(ctx, inv); err != nil {
			notes = append(notes, "Findings of ask:"+inv+": no pick list ("+err.Error()+").")
		} else if n != "" {
			notes = append(notes, n)
		}
	}
	return strings.TrimSpace(strings.Join(left, "\n\n")), strings.Join(notes, " "), true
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
	all, err := link.RecordAsks(ctx, proto.YoursRecord{List: true, All: true})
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

// pickText is the pick's file: a box per finding, every one ticked, then
// the evidence.
func pickText(inv proto.YourAsk) string {
	var b strings.Builder
	b.WriteString("# Pick fixes: " + inv.Words + "\n\n")
	b.WriteString("Untick a finding to leave it out ([x] picked, [ ] not), or fix its words or its measure in place. Approve starts an ask for each picked finding; its measure runs then, and again when the fix is done.\n\n")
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
	text := pickText(inv)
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
	l := pickList{Inv: id, Words: inv.Words, Folder: nameOr(inv.Folder, inv.Workspace), Step: step, File: file, State: intakeAsked}
	if l.Ask, err = h.docAsk(ctx, step); err != nil {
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
		switch ok, why, err := h.lessonPropose(ctx, inv, l.Folder, f); {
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
	if id, err := h.docAsk(ctx, l.Step); err == nil {
		h.editPicks(inv, func(x *pickList) bool { x.Ask = id; return x.State == intakeAsked })
	}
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
			if id, err := h.docAsk(context.Background(), l.Step); err == nil {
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
			if x.State == intakeApproved { // approved, the line not yet written: an engine stopped
				inv, k := l.Inv, k
				h.offCaller(func() { h.lessonStart(context.Background(), inv, k) })
			}
		}
	}
}

// findingsStart carries out inv's approved pick, one finding at a time,
// each one's state written before and after its act. The picks are read
// from dund's copy of the version approved, never the file now.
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
	picks, err := h.approvedPicks(ctx, l)
	if errors.Is(err, errNotApproved) {
		h.editPicks(inv, func(x *pickList) bool { x.State = intakeRefused; return true })
		h.notify("Fixes for " + l.Words + ": nothing started, " + err.Error() + ".")
		return
	}
	if err != nil {
		h.notify("Fixes for " + l.Words + ": nothing started yet, " + err.Error() + "; they start at this session's next turn.")
		return
	}
	h.editPicks(inv, func(x *pickList) bool { x.Picks = picks; return true })
	l.Picks = picks
	for k, p := range l.Picks {
		switch p.State {
		case lineDone, lineSkipped, lineUnknown:
			continue
		case lineStarting: // the engine stopped mid-act: dund's records say how far it got
			state, item, why := h.pickResumed(ctx, l, p)
			if state == "" {
				break // nothing of it was recorded: it starts again, below
			}
			h.setPick(inv, k, func(p *pick) { p.State, p.Item, p.Why = state, item, why })
			continue
		}
		if !p.Picked {
			h.setPick(inv, k, func(p *pick) { p.State, p.Why = lineSkipped, "not picked" })
			continue
		}
		h.setPick(inv, k, func(p *pick) { p.State = lineStarting })
		before := ""
		if p.Measure != "" {
			before, _ = h.measure(ctx, l.Folder, p.Measure)
		}
		item, why := h.pickAct(ctx, l, p, func(id string) { h.setPick(inv, k, func(p *pick) { p.Item = proto.KindAsk + ":" + id }) })
		h.setPick(inv, k, func(p *pick) {
			p.Before = before
			if why != "" {
				p.State, p.Why = lineSkipped, why
			} else {
				p.State, p.Item = lineDone, item
			}
		})
		if why == "" {
			h.recordMove(ctx, inv, proto.FindingMove{Finding: p.Finding, Fix: item, Measure: p.Measure, Before: before})
		}
	}
	h.editPicks(inv, func(x *pickList) bool { x.State = intakeStarted; return true })
	if x, ok := h.picksOf(inv, ""); ok {
		h.notify(picksOutcome(x))
	}
}

// approvedPicks are l's picks as the person approved them: parsed from
// the version approved, as dund's record of the approval has it
// (approvedText), never from the file now or findings.json, which the
// model can write. Each keeps its state from findings.json where it is of
// the same finding.
func (h *Harness) approvedPicks(ctx context.Context, l pickList) ([]pick, error) {
	text, err := h.approvedText(ctx, l.Step, l.Approved)
	if err != nil {
		return nil, err
	}
	picks := parsePicks(text)
	for i := range picks {
		if j := slices.IndexFunc(l.Picks, func(p pick) bool { return p.Finding == picks[i].Finding }); j >= 0 {
			was := l.Picks[j]
			picks[i].State, picks[i].Item, picks[i].Why = was.State, was.Item, was.Why
		}
	}
	return picks, nil
}

// pickResumed is a pick found starting after a restart, from dund's
// records: the fix's ask, recorded before its child is spawned (p.Item,
// else the one from the investigation for its finding). None: state "",
// it starts again. Its child on it (the ask's agents): done. None on it:
// unknown, the spawn may or may not have gone.
func (h *Harness) pickResumed(ctx context.Context, l pickList, p pick) (state, item, why string) {
	link, err := h.yourAsksLink()
	if err != nil {
		return lineUnknown, p.Item, "it was starting when the engine stopped, and dund was not reached: see whether it did"
	}
	all, err := link.RecordAsks(ctx, proto.YoursRecord{List: true, All: true})
	if err != nil {
		return lineUnknown, p.Item, "it was starting when the engine stopped, and dund was not read: see whether it did"
	}
	id := strings.TrimPrefix(p.Item, proto.KindAsk+":")
	i := slices.IndexFunc(all, func(it proto.YourAsk) bool {
		if id != "" {
			return it.ID == id
		}
		return it.From == l.Inv && it.Fixes == p.Finding
	})
	switch {
	case i < 0:
		return "", "", ""
	case len(all[i].Agents) > 0:
		return lineDone, proto.KindAsk + ":" + all[i].ID, ""
	}
	return lineUnknown, proto.KindAsk + ":" + all[i].ID, "its ask was recorded and the engine stopped before its child was: see whether it started"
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

// fixDoneWhen is a picked finding's ask's done when: its measure first,
// in backticks, so the done check runs it (planfile.CheckCommand).
func fixDoneWhen(p pick) string {
	return "`" + p.Measure + "` passes, with the fix: " + p.Fix
}

// pickAct starts one picked finding: a request from the investigation, a
// child in its folder with the finding as its brief, completed by the
// F22 check. The address it made, or why it did not start.
func (h *Harness) pickAct(ctx context.Context, l pickList, p pick, recorded func(id string)) (string, string) {
	switch {
	case p.Measure == "":
		return "", "no measure: a command in backticks"
	case p.Fix == "":
		return "", "no fix"
	case !filepath.IsAbs(l.Folder):
		return "", "no folder for the investigation"
	}
	link, err := h.yourAsksLink()
	if err != nil {
		return "", err.Error()
	}
	spawn, _ := h.cfg.Peers.(PlanOwnerLink)
	if spawn == nil {
		return "", "no dund to start it"
	}
	// The brief's claim and evidence are the item's; the fix and measure the
	// pick's. An item archived since the pick: the pick's words alone.
	f := proto.Finding{ID: p.Finding}
	if inv, err := h.investigation(ctx, l.Inv); err == nil {
		if i := slices.IndexFunc(inv.Findings, func(f proto.Finding) bool { return f.ID == p.Finding }); i >= 0 {
			f = inv.Findings[i]
		}
	}
	words := p.Finding + " of " + l.Words + ": " + p.Fix
	if len(words) > 300 {
		words = words[:300]
	}
	got, err := link.RecordAsks(ctx, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: words,
		Message: proto.YourQuote{Text: readOr(l.Approved)}, From: l.Inv, Fixes: p.Finding, DoneWhen: fixDoneWhen(p)}}})
	if err != nil || len(got) == 0 {
		return "", fmt.Sprintf("not recorded: %v", err)
	}
	id := got[0].ID
	recorded(id) // before the spawn: a restart finds the ask (pickResumed)
	brief := h.completeBrief(ctx, fixBrief(l, f, p)) + intakeTail(id, intakeNew)
	b := 0.0
	kid, err := spawn.SpawnOwner(ctx, PlanSpawnRequest{Brief: brief + rulesNoticeIn(l.Folder), Folder: l.Folder, Budget: &b})
	if err != nil {
		return "", "not started: " + err.Error()
	}
	_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: id, State: proto.YoursWorking, Agents: []string{kid.ID}}}})
	return proto.KindAsk + ":" + id, ""
}

// fixBrief is a picked finding's task: the fix and its measure as the
// person approved them, with the finding's claim and evidence.
func fixBrief(l pickList, f proto.Finding, p pick) string {
	return p.Fix + "\n\nDone when: " + fixDoneWhen(p) + "\nFolder: " + l.Folder +
		"\n\nThe finding (" + p.Finding + " of the investigation " + proto.KindAsk + ":" + l.Inv + ", " + l.Words + "): " + nameOr(f.Claim, "see the report") +
		"\nIts evidence:\n- " + nameOr(strings.Join(f.Evidence, "\n- "), "the report's") +
		"\n\nThe person picked it for a fix. Its measure, `" + p.Measure + "`, runs again when you set the ask done."
}

// measure runs a picked finding's measure in folder on the session's
// check runner (measureRunner): its reading (findings.Reading) and
// whether it passed; "not run: …" when it could not run.
func (h *Harness) measure(ctx context.Context, folder, cmd string) (string, bool) {
	r, err := h.measureRunner(folder)
	if err != nil {
		return "not run: " + err.Error(), false
	}
	c := plansvc.RunCheck(ctx, r, &taskgraph.Node{DoneWhen: "`" + cmd + "`"}, checkTimeoutDefault())
	if c.Command == "" {
		return "not run: no command", false
	}
	pass := c.Problem == ""
	if c.TimedOut {
		return "not run: timed out", false
	}
	return findings.Reading(c.Output, pass), pass
}

// measureRunner runs a measure in folder: the session's check runner (its
// backend, never its shell) in its own folder; on the host, in folder; a
// sandboxed backend runs nothing outside its own folder.
func (h *Harness) measureRunner(folder string) (plansvc.Runner, error) {
	if filepath.Clean(folder) == filepath.Clean(h.Workspace()) {
		return h.checkRunner(), nil
	}
	switch b := h.ExecBackend().(type) {
	case *HostShell:
		return execRunner{HostExec{Dir: folder, Env: b.Env, Live: b.Live}}, nil
	case nil:
		return execRunner{HostExec{Dir: folder}}, nil
	}
	return nil, errors.New("this session's sandbox runs commands in its own folder only (" + h.Workspace() + ")")
}

// recordMove puts m on investigation inv's item.
func (h *Harness) recordMove(ctx context.Context, inv string, m proto.FindingMove) {
	if link, err := h.yourAsksLink(); err == nil {
		_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: inv, Moved: []proto.FindingMove{m}}}})
	}
}

// findingsRerun is dund's notice that fix, a picked finding's ask, is
// done: its measure, the one in the version the person approved (as dund
// recorded the approval, approvedPicks; never the report's, the file's
// now or findings.json's), runs again, once; the investigation's item and
// the person get what moved. It runs only when dund's record has the fix's
// ask done, fixing that finding, from that investigation.
func (h *Harness) findingsRerun(ctx context.Context, fix string) {
	addr := proto.KindAsk + ":" + fix
	var l pickList
	k := -1
	for _, x := range h.readFindings().Lists {
		for i, p := range x.Picks {
			if p.Item == addr && !p.Measured {
				l, k = x, i
			}
		}
	}
	if k < 0 {
		return
	}
	finding := l.Picks[k].Finding
	if why := h.fixDone(ctx, fix, l.Inv, finding); why != "" {
		h.notify("What moved, " + l.Words + ": " + finding + "'s measure not run again, " + why + ".")
		return
	}
	picks, err := h.approvedPicks(ctx, l)
	i := slices.IndexFunc(picks, func(p pick) bool { return p.Finding == finding })
	if err == nil && (i < 0 || picks[i].Measure == "") {
		err = errors.New("the version approved has no measure for it")
	}
	if err != nil {
		h.notify("What moved, " + l.Words + ": " + finding + "'s measure not run again, " + err.Error() + ".")
		return
	}
	measure := picks[i].Measure
	claimed := false
	h.editPicks(l.Inv, func(x *pickList) bool { // claimed before it runs: a second notice runs nothing
		if k >= len(x.Picks) || x.Picks[k].Item != addr || x.Picks[k].Measured {
			return false
		}
		x.Picks[k].Measured, claimed = true, true
		return true
	})
	if !claimed {
		return
	}
	p := l.Picks[k]
	after, pass := h.measure(ctx, l.Folder, measure)
	h.setPick(l.Inv, k, func(x *pick) { x.After, x.Pass = after, pass })
	m := proto.FindingMove{Finding: p.Finding, Fix: addr, Measure: measure, Before: p.Before, After: after, Pass: pass}
	h.recordMove(ctx, l.Inv, m)
	h.notify("What moved, " + l.Words + ": " + findings.MoveLine(m) + " (`" + measure + "`, after " + addr + ").")
}

// fixDone is why dund's record does not have ask fix done, from
// investigation inv, fixing finding ("" it does).
func (h *Harness) fixDone(ctx context.Context, fix, inv, finding string) string {
	link, err := h.yourAsksLink()
	if err != nil {
		return err.Error()
	}
	all, err := link.RecordAsks(ctx, proto.YoursRecord{List: true, All: true})
	if err != nil {
		return "dund was not read: " + err.Error()
	}
	i := slices.IndexFunc(all, func(it proto.YourAsk) bool { return it.ID == fix })
	switch {
	case i < 0:
		return "dund has no ask:" + fix
	case all[i].State != proto.YoursDone:
		return "ask:" + fix + " is " + string(all[i].State) + ", not done"
	case all[i].From != inv || all[i].Fixes != finding:
		return "ask:" + fix + " is not the fix of " + finding + " of ask:" + inv
	}
	return ""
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

// lessonText is the proposal's text: the lesson, both findings, the rule
// file and the rule.
func lessonText(inv proto.YourAsk, folder, file string, f proto.Finding) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# A lesson found twice: %s\n\n", f.Lesson)
	fmt.Fprintf(&b, "- %s %s: %s (fix: %s)\n", f.Seen.Item, f.Seen.Finding, f.Seen.Claim, f.Seen.Fix)
	fmt.Fprintf(&b, "- %s:%s %s: %s (fix: %s)\n\n", proto.KindAsk, inv.ID, f.ID, f.Claim, f.Fix)
	fmt.Fprintf(&b, "The rule file: %s\n\n", filepath.Join(folder, file))
	fmt.Fprintf(&b, "The rule, added to it:\n\n- %s: %s. Found twice (%s %s, %s:%s %s).\n", f.Lesson, f.Fix, f.Seen.Item, f.Seen.Finding, proto.KindAsk, inv.ID, f.ID)
	return b.String()
}

// lessonPropose proposes the rule change for finding f, whose lesson was
// seen in another investigation: one proposal for the person, the change
// not made. Once per key for the person (lessonProposed): a key proposed
// or applied is not proposed again; a key rejected is again only with
// another fix. The outcome goes on the investigation's item (Lessons).
// Proposed false: not proposed, and why.
func (h *Harness) lessonPropose(ctx context.Context, inv proto.YourAsk, folder string, f proto.Finding) (proposed bool, why string, err error) {
	if l, ok := h.picksOf(inv.ID, ""); ok && slices.ContainsFunc(l.Lessons, func(x lesson) bool { return x.Finding == f.ID }) {
		return false, "proposed already", nil
	}
	if why := h.lessonProposed(ctx, f); why != "" {
		return false, why, nil
	}
	file := ruleFile(folder)
	text := lessonText(inv, folder, file, f)
	p, err := h.propose(ctx, plansvc.ProposeOpts{
		Artifacts: []proto.Artifact{{Name: lessonArtifact(f.Lesson), Text: text, Mime: "text/markdown"}},
		Use:       "dun adds the rule line to " + filepath.Join(folder, file),
		Why:       "the lesson " + f.Lesson + " was found in two investigations: " + f.Seen.Item + " " + f.Seen.Finding + " and " + proto.KindAsk + ":" + inv.ID + " " + f.ID,
		TLDR:      "Add a rule for " + f.Lesson + " to " + file + ": it was found twice.",
		Risks:     "a rule every agent in " + folder + " reads; nothing changes until you approve; dun writes the rule line as you approve it, and nothing else",
	})
	if err != nil {
		return false, "", err
	}
	h.editPicks(inv.ID, func(x *pickList) bool {
		x.Lessons = append(x.Lessons, lesson{Key: f.Lesson, Finding: f.ID, Seen: f.Seen.Item + " " + f.Seen.Finding, Fix: f.Fix, File: file, Text: text,
			Step: p.Step, Proposal: p.ID, State: intakeAsked})
		return true
	})
	h.lessonOutcome(ctx, inv.ID, proto.LessonOutcome{Key: f.Lesson, Finding: f.ID, Fix: f.Fix, Proposal: p.ID, State: proto.LessonProposed, File: filepath.Join(folder, file)})
	return true, "", nil
}

// lessonArtifact is a lesson's proposal's artifact name.
func lessonArtifact(key string) string { return "lesson-" + key + ".md" }

// lessonProposed is why f's lesson is not proposed again, from the
// person's investigations in dund's record (any session's): proposed or
// applied there, or rejected with the same fix ("" propose it).
func (h *Harness) lessonProposed(ctx context.Context, f proto.Finding) string {
	link, err := h.yourAsksLink()
	if err != nil {
		return ""
	}
	all, err := link.RecordAsks(ctx, proto.YoursRecord{List: true, All: true})
	if err != nil {
		return ""
	}
	for _, it := range all {
		for _, o := range it.Lessons {
			switch {
			case o.Key != f.Lesson:
			case o.State == proto.LessonApplied:
				return "its rule was applied already (" + proto.KindAsk + ":" + it.ID + " " + o.Finding + ")"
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
// (answeredCopy's words): approved, dun writes the rule line approved
// (lessonStart); rejected, nothing changes. False when step is no waiting
// lesson's.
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
	h.offCaller(func() { h.lessonStart(context.Background(), inv, k) })
	return true
}

// lessonStart writes an approved rule change: dun appends the rule line
// itself, no child. The line and the file are read from dund's record of
// the approval (the proposal's artifact as approved, its revision
// included), never from findings.json or the first text; the file must
// be a rule file (AGENTS.md, docs/nudges.md) under the investigation's
// folder, as dund's record has it. A line the file has already is not
// written again (a resume). The outcome goes on the item and to the
// person.
func (h *Harness) lessonStart(ctx context.Context, inv string, k int) {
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
	set := func(state, line, why string) {
		h.editPicks(inv, func(p *pickList) bool {
			p.Lessons[k].State, p.Lessons[k].Line, p.Lessons[k].Why = state, line, why
			return true
		})
	}
	file, line, err := h.lessonApproved(ctx, inv, x)
	if errors.Is(err, errNotApproved) {
		set(lineSkipped, "", err.Error())
		h.notify("The rule for " + x.Key + ": not written, " + err.Error() + ".")
		return
	}
	if err != nil {
		h.notify("The rule for " + x.Key + ": not written yet, " + err.Error() + "; dun tries again at this session's next turn.")
		return
	}
	if err := appendRule(file, line); err != nil {
		h.notify("The rule for " + x.Key + ": not written yet, " + err.Error() + "; dun tries again at this session's next turn.")
		return
	}
	set(lineDone, line, "")
	h.lessonOutcome(ctx, inv, proto.LessonOutcome{Key: x.Key, Finding: x.Finding, State: proto.LessonApplied, File: file, Line: line})
	h.notify("The rule for " + x.Key + ": written to " + file + ": " + line)
}

// lessonApproved is the rule file and line of lesson x as the person
// approved them: the proposal's artifact in dund's record of the
// decision. errNotApproved: dund has no approval of it, or its file is
// not a rule file under the investigation's folder.
func (h *Harness) lessonApproved(ctx context.Context, inv string, x lesson) (file, line string, err error) {
	st, err := h.proposalStatus(ctx, x.Proposal, nil)
	if err != nil {
		return "", "", fmt.Errorf("dund's record of the approval was not read: %v", err)
	}
	if st.Status != proto.ProposalApproved {
		return "", "", fmt.Errorf("%w: dund has no approval of proposal %s (%s)", errNotApproved, x.Proposal, st.Status)
	}
	i := slices.IndexFunc(st.Artifacts, func(a proto.Artifact) bool { return a.Name == lessonArtifact(x.Key) })
	if i < 0 {
		return "", "", fmt.Errorf("%w: the proposal approved has no %s", errNotApproved, lessonArtifact(x.Key))
	}
	file, line = lessonParts(st.Artifacts[i].Text)
	if line == "" {
		return "", "", fmt.Errorf("%w: the text approved has no rule line", errNotApproved)
	}
	it, err := h.investigation(ctx, inv)
	if err != nil {
		return "", "", err
	}
	folder := filepath.Clean(nameOr(it.Folder, it.Workspace))
	rel, err := filepath.Rel(folder, file)
	if !filepath.IsAbs(file) || err != nil || (rel != "AGENTS.md" && rel != filepath.Join("docs", "nudges.md")) {
		return "", "", fmt.Errorf("%w: %s is not AGENTS.md or docs/nudges.md in %s", errNotApproved, file, folder)
	}
	return filepath.Join(folder, rel), line, nil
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

// appendRule adds line to the end of file (made when there is none),
// once: a file with that line already is left as it is.
func appendRule(file, line string) error {
	b, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if slices.Contains(strings.Split(string(b), "\n"), line) {
		return nil
	}
	s := string(b)
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return fsutil.WriteAtomic(file, []byte(s+line+"\n"), 0o644)
}
