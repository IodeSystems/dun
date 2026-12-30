package harness

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// What drives an act is dund's (docs/notes/improve-process.md "What is
// trusted"). No session op makes an act: dund makes each one from the
// person's decision on an ask whose subject names a kind of acts
// (internal/dund/acts.go). This engine proposes (the pick, a lesson, an
// intake list) and shows the acts it reads from dund. findings.json is
// gone; intake.json and the plan dir's answers/ copies are the session's
// own: its model can write them, and nothing starts from them.

// errNoActs: dund made no acts of an approval (a dund before acts).
var errNoActs = errors.New("dund made no acts of your approval: update dund to start these, then approve again")

// dundItems is the person's items in dund's record now, every session's,
// archived included.
func (h *Harness) dundItems(ctx context.Context) ([]proto.YourAsk, error) {
	link, err := h.yourAsksLink()
	if err != nil {
		return nil, err
	}
	all, err := link.RecordAsks(ctx, proto.YoursRecord{List: true, All: true, Archived: true})
	if err != nil {
		return nil, fmt.Errorf("dund's record was not read: %v", err)
	}
	return all, nil
}

// subjectOf is item it's subject: it and its folder (Folder, else its
// session's).
func subjectOf(it proto.YourAsk) proto.AskSubject {
	return proto.AskSubject{Item: it.ID, Folder: nameOr(it.Folder, it.Workspace)}
}

// dund's plan-answer control's line for an approval (plansvc
// AnswerCommands, AnswerWords, AnswerCopy), whole: `(asked "<question>"):
// you approved <file>[, with a note: <note>] (the version answered:
// <plan dir>/answers/<ask>-r0-<file> sha256:<hex>).`, or `(asked
// "<question>"): you approved proposal <ask> (<use>): <artifacts>.`
var (
	docApproved = regexp.MustCompile(`^\(asked "(?:[^"\\]|\\.)*"\): ` + regexp.QuoteMeta(plansvc.ApprovedWords) +
		`\S+(?:, with a note: .*)? \(the version answered: \S+/answers/([a-z]+[0-9]+)-r0-\S+ sha256:[0-9a-f]{64}\)\.$`)
	proposalApproved = regexp.MustCompile(`^\(asked "(?:[^"\\]|\\.)*"\): ` + regexp.QuoteMeta(plansvc.ApprovedWords) + `proposal ([a-z]+[0-9]+) \(`)
)

// rejectedLine is dund's control's line for a rejection, its start.
var rejectedLine = regexp.MustCompile(`^\(asked "(?:[^"\\]|\\.)*"\): ` + regexp.QuoteMeta(plansvc.RejectedWords))

// approvalOf reads dund's plan-answer control: ok when its line is dund's
// approval or rejection, whole; approved or not; and the ask approved, the
// key of dund's acts of it. Any other line is neither (ok false).
func approvalOf(c proto.PlanAnswerCtl) (approved bool, ask string, ok bool) {
	line := strings.TrimSpace(c.Line)
	if m := docApproved.FindStringSubmatch(line); m != nil {
		return true, m[1], true
	}
	if m := proposalApproved.FindStringSubmatch(line); m != nil {
		return true, m[1], true
	}
	return false, "", rejectedLine.MatchString(line)
}

// errNotDunds: a plan-answer control whose line is not dund's approval or
// rejection: the step stays as it is.
var errNotDunds = errors.New("the answer's line is not dund's approval or rejection: nothing changed, answer it again")

// showActs tells the person what dund made of approval (its acts, on the
// item they are on, dund's record): false when dund made none (a dund
// before acts), or its record was not read.
func (h *Harness) showActs(ctx context.Context, approval, what string) bool {
	if approval == "" {
		return false
	}
	all, err := h.dundItems(ctx)
	if err != nil {
		return false
	}
	for _, it := range all {
		var acts []proto.Act
		for _, a := range it.Acts {
			if a.Approval == approval {
				acts = append(acts, a)
			}
		}
		if len(acts) > 0 {
			h.notify(actsOutcome(what, it.ID, acts))
			return true
		}
	}
	return false
}

// actsOutcome is the line the person sees of dund's acts on item id.
func actsOutcome(what, id string, acts []proto.Act) string {
	var on, off []string
	for _, a := range acts {
		line := nameOr(a.Line, "the text")
		switch {
		case a.State == proto.ActRefused || a.State == proto.ActUnknown:
			off = append(off, line+" ("+a.Why+")")
		case a.Ask != "":
			on = append(on, line+" "+proto.KindAsk+":"+a.Ask)
		default:
			on = append(on, line)
		}
	}
	s := what + ": dund starts " + orNone(strings.Join(on, ", "))
	if len(off) > 0 {
		s += "; not started " + strings.Join(off, ", ")
	}
	return s + ". Your asks shows each one under " + proto.KindAsk + ":" + id + "."
}
