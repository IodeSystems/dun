package harness

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/iodesystems/dun/internal/acttext"
	"github.com/iodesystems/dun/proto"
)

// What drives an act is dund's (docs/notes/improve-process.md "What is
// trusted"). findings.json, intake.json and the plan dir's answers/
// copies are the session's: its model can write them. They are a cache
// for the engine's own reading and hold nothing trusted. What an approval
// is for is its subject, on dund's decision (dundApproved): the item and
// its folder, checked by dund at the ask; never the item's steps or the
// session's files. Whether an act happened is the asks made from the item
// in dund's record (dundFrom).

// errDundOld: dund's record has no step, hash or subject on its approvals
// (a dund before them). Nothing starts; it is tried again at the next turn, after
// dund's update.
var errDundOld = errors.New("dund is too old to check this approval; update dund")

// errReapprove: dund's decision has its step and hash and no subject: it
// was recorded by a dund before subjects, or one rolled back to it. The
// person is asked again, once (approveAgain); a second time is errDundOld.
var errReapprove = errors.New("dund was rolled back; approve again")

// rollbackWhy is why an approval is asked again, once: errReapprove's
// words, or errDundOld when it was asked again already.
func rollbackWhy(again bool) error {
	if again {
		return errDundOld
	}
	return errReapprove
}

// dundItem is this session's item id of kind, as dund's record has it
// now, archived included. errNotApproved when dund has none.
func (h *Harness) dundItem(ctx context.Context, id string, kind string) (proto.YourAsk, error) {
	all, err := h.dundItems(ctx)
	if err != nil {
		return proto.YourAsk{}, err
	}
	i := slices.IndexFunc(all, func(it proto.YourAsk) bool { return it.ID == id })
	switch {
	case i < 0 || id == "":
		return proto.YourAsk{}, fmt.Errorf("%w: dund has no ask:%s", errNotApproved, id)
	case all[i].Kind != kind:
		return proto.YourAsk{}, fmt.Errorf("%w: ask:%s is a %s, not a %s", errNotApproved, id, all[i].Kind, kind)
	case all[i].Session != h.SessionID():
		return proto.YourAsk{}, fmt.Errorf("%w: ask:%s is another session's", errNotApproved, id)
	}
	return all[i], nil
}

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

// dundFrom is the ask in dund's record now made from item from that
// matches (a fix of its finding, a line of its list): ok false when none.
func (h *Harness) dundFrom(ctx context.Context, from string, match func(proto.YourAsk) bool) (proto.YourAsk, bool, error) {
	all, err := h.dundItems(ctx)
	if err != nil {
		return proto.YourAsk{}, false, err
	}
	i := slices.IndexFunc(all, func(it proto.YourAsk) bool { return it.From == from && match(it) })
	if i < 0 {
		return proto.YourAsk{}, false, nil
	}
	return all[i], true, nil
}

// dundApproved is the version the person approved on step (dund's copy
// copyOf, approvedText) and what for, by dund's decision: its subject's
// item, this session's, of kind (dundItem), and its folder. The text names
// both (subjectLines), so the hash the person approved covers them.
func (h *Harness) dundApproved(ctx context.Context, step, copyOf, kind string) (string, proto.YourAsk, string, error) {
	text, sub, err := h.approvedText(ctx, step, copyOf)
	if err != nil {
		return "", proto.YourAsk{}, "", err
	}
	it, err := h.dundItem(ctx, sub.Item, kind)
	switch {
	case err != nil:
		return "", it, "", err
	case !filepath.IsAbs(sub.Folder):
		return "", it, "", fmt.Errorf("%w: the approval of ask:%s names no folder", errNotApproved, sub.Item)
	case !strings.Contains(text, acttext.SubjectLines(sub)):
		return "", it, "", fmt.Errorf("%w: the version approved does not name ask:%s in %s", errNotApproved, sub.Item, sub.Folder)
	}
	return text, it, sub.Folder, nil
}

// subjectOf is item it's subject: it and its folder (Folder, else its
// session's).
func subjectOf(it proto.YourAsk) proto.AskSubject {
	return proto.AskSubject{Item: it.ID, Folder: nameOr(it.Folder, it.Workspace)}
}

// refusedOn puts why dun refused to start an approved act on item id in
// dund's record (YourAsk.Refused), where the desk shows it.
func (h *Harness) refusedOn(ctx context.Context, id, why string) {
	if link, err := h.yourAsksLink(); err == nil && id != "" {
		_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: id, Refused: why}}})
	}
}

// showActs tells the person what dund made of approval on item id (its
// acts, dund's record): false when dund made none (a dund before acts).
func (h *Harness) showActs(ctx context.Context, id, approval, what string) bool {
	all, err := h.dundItems(ctx)
	if err != nil {
		return false
	}
	i := slices.IndexFunc(all, func(it proto.YourAsk) bool { return it.ID == id })
	if i < 0 {
		return false
	}
	var acts []proto.Act
	for _, a := range all[i].Acts {
		if a.Approval == approval {
			acts = append(acts, a)
		}
	}
	if len(acts) == 0 {
		return false
	}
	h.notify(actsOutcome(what, id, acts))
	return true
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
