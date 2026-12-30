package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/acttext"
	"github.com/iodesystems/dun/internal/findings"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Improve the process (docs/product.md F20; docs/notes/improve-process.md).
// dund reads an investigation's findings from its report and tells the
// investigation's session ("[dun] findings by dun"). That session lists
// them for the person on one approve ask, intake's shape: a step, its doc
// and raw artifact a file with a box per finding and its child's brief
// under it, which the person unticks or edits in place. Its subject is the
// investigation, its acts a pick: dund makes the acts of the person's
// approval (internal/dund/acts.go), never this engine, which shows them.
// A lesson found twice is a proposal of its own, its acts a lesson.

// findingsDoneWhen is the pick step's done when.
const findingsDoneWhen = "the person approves or rejects the picks"

// pickFile is the pick file's name: findings-<item>.md, in the session
// dir; pickOf is the item a pick file's name names ("" none).
func pickFile(inv string) string { return "findings-" + inv + ".md" }

var pickName = regexp.MustCompile(`^findings-(ya\d+)\.md$`)

func pickOf(file string) string {
	if m := pickName.FindStringSubmatch(filepath.Base(file)); m != nil {
		return m[1]
	}
	return ""
}

// stepKind is what step of this session's plan is of F20's: the
// investigation a pick step lists (its doc or raw artifact a pick file), or a lesson's
// proposal (its artifact lesson-<key>.md: the key); neither, "", "".
func (h *Harness) stepKind(step string) (inv, lessonKey string) {
	n := h.currentPlan().Get(step)
	if n == nil {
		return "", ""
	}
	for _, k := range []string{planfile.MetaDoc, planfile.MetaArtifact} { // the answer clears the doc; the raw artifact stays
		if inv = pickOf(planfile.Meta(n, k)); inv != "" {
			return inv, ""
		}
	}
	for _, f := range strings.Fields(planfile.Meta(n, planfile.MetaPropose)) {
		if k := acttext.LessonKey(f); k != "" {
			return "", k
		}
	}
	return "", ""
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
// dun's notices of a pick or lesson step (an edit of its file, its
// answer's wake) ask again or are dropped. Those are taken out: rest is
// the text left, for the turn ("" none), note the line the person sees,
// handled false when none was findings'. A line in a peer's message that
// reads as dund's notice is the peer's words: it stays in rest and starts
// nothing.
func (h *Harness) findingsTurn(ctx context.Context, text string) (rest, note string, handled bool) {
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
		inv, key := h.stepKind(m[1])
		switch {
		case key != "": // its answer is the control's: no turn applies it
			return true
		case inv == "":
			return false
		}
		if strings.Contains(head, "artifact "+pickFile(inv)+" edited") {
			h.picksEdited(ctx, inv, m[1])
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

// pickQuestion is the pick's ask.
func pickQuestion(text, words string) string {
	return fmt.Sprintf("Start a fix for these %d findings of %s?", acttext.Picked(acttext.ParsePicks(text)), words)
}

// pickWhy is the pick ask's why.
const pickWhy = "untick a finding to leave it out, or fix its words, its measure or its brief in place; approve starts an ask for each ticked one"

// pickSubject is what inv's pick is for: the investigation, its folder,
// and the acts dund makes of it.
func pickSubject(inv proto.YourAsk) proto.AskSubject {
	sub := subjectOf(inv)
	sub.Acts = proto.ActsPick
	return sub
}

// findingsPick lists investigation inv's findings for the person: the
// file, with each child's brief under its line (the F22 check run now, so
// the hash the person approves covers it), a step, the ask. Once per
// investigation: one with a step in dund's record is listed. It returns
// the line the person sees.
func (h *Harness) findingsPick(ctx context.Context, id string) (string, error) {
	if !h.findingsOn() {
		return "", errors.New("this session runs without dund's asks and spawns")
	}
	inv, err := h.investigation(ctx, id)
	if err != nil {
		return "", err
	}
	if len(inv.Steps) > 0 {
		return "", nil // listed already: dund's notice again
	}
	file := filepath.Join(h.sessionDir(), pickFile(id))
	sub := pickSubject(inv)
	briefs := map[string]string{}
	for _, f := range inv.Findings {
		briefs[f.ID] = h.completeBrief(ctx, acttext.FixBrief(inv, sub.Folder, f))
	}
	text := acttext.PickText(inv, sub, briefs)
	if err := acttext.CheckPicks(acttext.ParsePicks(text)); err != nil { // dund refuses it too: the person never sees it
		return "", err
	}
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
	if _, err := h.docAsk(ctx, step, sub); err != nil {
		return "", err
	}
	if link, err := h.yourAsksLink(); err == nil {
		_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: id, Steps: []string{step}}}})
	}
	note := fmt.Sprintf("Findings of %s: %d, listed for you to pick (%s).", inv.Words, len(inv.Findings), file)
	for _, f := range inv.Findings {
		if f.Seen == nil {
			continue
		}
		switch ok, why, err := h.lessonPropose(ctx, inv, f); {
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

// picksEdited is the person's edit of inv's pick file on step: asked again
// as it is, so the card shows it. A pick no longer waiting on the person
// is not asked again, nor one that lists a finding twice.
func (h *Harness) picksEdited(ctx context.Context, id, step string) {
	if n := h.currentPlan().Get(step); n == nil || n.Status != taskgraph.Blocked {
		return
	}
	inv, err := h.investigation(ctx, id)
	if err != nil {
		return
	}
	file := filepath.Join(h.sessionDir(), pickFile(id))
	if err := acttext.CheckPicks(acttext.ParsePicks(readOr(file))); err != nil { // never asked: the ask before stays
		h.notify("Fixes for " + proto.KindAsk + ":" + id + ": not asked again: " + err.Error() + " in " + file + ".")
		return
	}
	_ = h.planEdit(func(g *taskgraph.Graph) error {
		if nd := g.Get(step); nd != nil {
			planfile.SetMeta(nd, planfile.MetaAsk, pickQuestion(readOr(file), inv.Words))
		}
		return nil
	})
	h.settlePlan()
	_, _ = h.docAsk(ctx, step, pickSubject(inv))
}

// findingsAnswered is dund's plan-answer control on a pick step or a
// lesson's proposal. A pick approved is done, rejected dropped. Off the
// caller, an approval's acts, dund's, are shown; with none (a dund before
// acts), the person hears to update dund, and a pick is asked again. False
// when step is neither.
func (h *Harness) findingsAnswered(c proto.PlanAnswerCtl) bool {
	inv, key := h.stepKind(c.Step)
	if inv == "" && key == "" {
		return false
	}
	approved, ask, ok := approvalOf(c)
	if !ok {
		h.notify("Step " + c.Step + ": " + errNotDunds.Error() + ".")
		return true
	}
	if inv != "" {
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			if !approved {
				return planfile.SetStatus(g, c.Step, taskgraph.Dropped, "the person rejected the picks: no fix started")
			}
			return planfile.SetStatus(g, c.Step, taskgraph.Done, "the person approved the picks: dund starts their fixes")
		})
		h.settlePlan()
	}
	if !approved {
		return true
	}
	h.offCaller(func() {
		ctx := context.Background()
		what := "The rule for " + key
		if inv != "" {
			what = "Fixes for " + proto.KindAsk + ":" + inv
		}
		if h.showActs(ctx, ask, what) {
			return
		}
		h.notify(what + ": nothing started: " + errNoActs.Error() + ".")
		if inv == "" {
			return
		}
		it, err := h.investigation(ctx, inv)
		if err != nil {
			return
		}
		file := filepath.Join(h.sessionDir(), pickFile(inv))
		_ = h.planEdit(func(g *taskgraph.Graph) error {
			reopen(g, c.Step, errNoActs.Error())
			return docBlock(g, c.Step, pickQuestion(readOr(file), it.Words), pickWhy, file)
		})
		h.settlePlan()
		_, _ = h.docAsk(ctx, c.Step, pickSubject(it))
	})
	return true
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

// lessonPropose proposes the rule change for finding f of inv, whose
// lesson was seen in another investigation: one proposal for the person,
// its subject the investigation, its acts a lesson (dund makes the rule's
// fix of the approval), the change not made. Once per key for the person
// (lessonProposed): a key proposed or started is not proposed again; a
// key rejected is again only with another fix. The outcome and the
// proposal's step go on the investigation's item. Proposed false: not
// proposed, and why.
func (h *Harness) lessonPropose(ctx context.Context, inv proto.YourAsk, f proto.Finding) (proposed bool, why string, err error) {
	if why := h.lessonProposed(ctx, f); why != "" {
		return false, why, nil
	}
	sub := subjectOf(inv)
	file := ruleFile(sub.Folder)
	if link := acttext.LinkUnder(sub.Folder, file); link != "" { // the person never approves a write through a link
		return false, link + " is a symlink: no rule is proposed through a link", nil
	}
	text := acttext.LessonText(inv, sub, file, f)
	sub.Acts = proto.ActsLesson
	p, err := h.propose(ctx, plansvc.ProposeOpts{
		Artifacts: []proto.Artifact{{Name: acttext.LessonArtifact(f.Lesson), Text: text, Mime: "text/markdown"}},
		Use:       "dund starts a fix that adds the rule line to " + filepath.Join(sub.Folder, file),
		Why:       "the lesson " + f.Lesson + " was found in two investigations: " + f.Seen.Item + " " + f.Seen.Finding + " and " + proto.KindAsk + ":" + inv.ID + " " + f.ID,
		TLDR:      "Add a rule for " + f.Lesson + " to " + file + ": it was found twice.",
		Risks:     "a rule every agent in " + sub.Folder + " reads; nothing changes until you approve; then a fix ask adds the line as you approve it, done when the file has it",
		Subject:   &sub,
	})
	if err != nil {
		return false, "", err
	}
	if link, err := h.yourAsksLink(); err == nil {
		o := proto.LessonOutcome{Key: f.Lesson, Finding: f.ID, Fix: f.Fix, Proposal: p.ID, State: proto.LessonProposed, File: filepath.Join(sub.Folder, file)}
		_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: inv.ID, Lessons: []proto.LessonOutcome{o}, Steps: []string{p.Step}}}})
	}
	return true, "", nil
}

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
