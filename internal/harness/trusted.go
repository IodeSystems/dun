package harness

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/iodesystems/dun/proto"
)

// What drives an act is dund's (docs/notes/improve-process.md "What is
// trusted"). findings.json, intake.json and the plan dir's answers/
// copies are the session's: its model can write them. They are a cache
// for the engine's own reading and hold nothing trusted. Every field that
// drives an act (which item, which step, the folder, the picks, approved
// or not, whether a fix exists) is read from dund's record at the act:
// the item (dundItem), the item's steps and the approval (dundApproval),
// the asks made from it (dundFrom).

// errDundOld: dund's record has no step or hash on its approvals (a dund
// before them). Nothing starts; it is tried again at the next turn, after
// dund's update.
var errDundOld = errors.New("dund is too old to check this approval; update dund")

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

// dundApproval is the version the person approved on step of item it:
// step must be one of it's steps in dund's record, and the approval
// dund's (approvedText). copyOf names dund's copy; its hash is checked
// against dund's decision, so a copy of another step's, or one written
// since, starts nothing.
func (h *Harness) dundApproval(ctx context.Context, it proto.YourAsk, step, copyOf string) (string, error) {
	if step == "" || !slices.Contains(it.Steps, step) {
		return "", fmt.Errorf("%w: dund's ask:%s has no step %s", errNotApproved, it.ID, step)
	}
	return h.approvedText(ctx, step, copyOf)
}

// refusedOn puts why dun refused to start an approved act on item id in
// dund's record (YourAsk.Refused), where the desk shows it.
func (h *Harness) refusedOn(ctx context.Context, id, why string) {
	if link, err := h.yourAsksLink(); err == nil && id != "" {
		_, _ = link.RecordAsks(ctx, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: id, Refused: why}}})
	}
}
