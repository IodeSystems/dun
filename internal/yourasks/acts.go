package yourasks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/iodesystems/dun/proto"
)

// dund's acts (docs/notes/improve-process.md "What is trusted"): what dund
// makes of the person's decision on an ask whose subject names a kind of
// acts. Only dund writes them, through Acts, never through a session's op
// (Record): an act, the ask it makes, the child it records, the lesson
// outcome it sets. Acts runs under the store's lock and saves once; its f
// spawns nothing (dund spawns after it returns, outside every lock).

// Tx is one Acts call's view of the person's items: copies, kept only
// when f returns nil. Its pointers stay good across Add.
type Tx struct {
	owner string
	items []*proto.YourAsk
	next  int
	// At is the call's time: an act's and an ask's.
	At time.Time
}

// Find is the person's item id, nil none.
func (t *Tx) Find(id string) *proto.YourAsk {
	for _, it := range t.items {
		if it.ID == id && it.Owner == t.owner {
			return it
		}
	}
	return nil
}

// Items are the person's items.
func (t *Tx) Items() []*proto.YourAsk {
	var out []*proto.YourAsk
	for _, it := range t.items {
		if it.Owner == t.owner {
			out = append(out, it)
		}
	}
	return out
}

// Add records it as a new item of the person's, heard now, and returns
// its id: dund's ask for an act (its Kind, Words, Message, From, Fixes,
// DoneWhen and session set by the caller). Its done when is the person's:
// they approved it.
func (t *Tx) Add(it proto.YourAsk) string {
	t.next++
	it.ID, it.Owner, it.Created, it.State = "ya"+strconv.Itoa(t.next), t.owner, t.At, proto.YoursHeard
	it.DoneWhenBy = proto.YoursByYou
	it.History = []proto.YourAskChange{{At: t.At, State: proto.YoursHeard, By: proto.YoursByAgent, What: "made by dund from your approval"}}
	t.items = append(t.items, &it)
	return it.ID
}

// Lesson merges o into it's lesson outcomes, by its finding.
func (t *Tx) Lesson(it *proto.YourAsk, o proto.LessonOutcome) {
	it.Lessons = lessonInto(it.Lessons, o)
}

// Act is the act on it keyed approval and line, nil none.
func Act(it *proto.YourAsk, approval, line string) *proto.Act {
	for i := range it.Acts {
		if a := &it.Acts[i]; a.Approval == approval && a.Line == line {
			return a
		}
	}
	return nil
}

// same: a and b are the same item, as the store writes them.
func same(a, b proto.YourAsk) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// Remove takes item id out (an ask an act made, taken back with it).
func (t *Tx) Remove(id string) {
	t.items = slices.DeleteFunc(t.items, func(it *proto.YourAsk) bool { return it.ID == id && it.Owner == t.owner })
}

// Acts runs f on the owner's items under the store's lock, and keeps what
// it changed, or nothing and its error.
func (s *Store) Acts(owner string, f func(t *Tx) error) error {
	_, err := s.ActsUndo(owner, f)
	return err
}

// Undo is what one Acts call changed: each item as it was before and as
// the call left it, and the items it added; Store.Undo takes it back.
type Undo struct {
	before, after []proto.YourAsk
	added         []proto.YourAsk
}

// ActsUndo is Acts, and what it changed, to take back (Store.Undo).
func (s *Store) ActsUndo(owner string, f func(t *Tx) error) (*Undo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := &Tx{owner: owner, next: s.next, At: s.Now()}
	was := map[string]proto.YourAsk{}
	for i := range s.items {
		c := clone(s.items[i])
		t.items = append(t.items, &c)
		was[c.ID] = s.items[i]
	}
	if err := f(t); err != nil {
		return nil, err
	}
	u := &Undo{}
	items := make([]proto.YourAsk, len(t.items))
	kept := map[string]bool{}
	for i, it := range t.items {
		items[i] = *it
		kept[it.ID] = true
		switch b, ok := was[it.ID]; {
		case !ok:
			u.added = append(u.added, clone(*it))
		case !same(b, *it):
			u.before, u.after = append(u.before, clone(b)), append(u.after, clone(*it))
		}
	}
	for id, b := range was {
		if !kept[id] { // removed: put back by Undo
			u.before, u.after = append(u.before, clone(b)), append(u.after, proto.YourAsk{})
		}
	}
	prev, prevNext := s.items, s.next
	s.items, s.next = items, t.next
	if err := s.saveLocked(); err != nil {
		s.items, s.next = prev, prevNext
		return nil, fmt.Errorf("your asks: not kept: %w", err)
	}
	return u, nil
}

// Undo takes back what an Acts call changed (u), in one save: each item it
// changed as it was before, each it added gone, each it removed back. An
// item changed again since is left as it is now, but for the acts of
// approval, which go: the decision they were of was taken back.
func (s *Store) Undo(u *Undo, approval string) error {
	if u == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := slices.Clone(s.items)
	at := func(id string) int {
		return slices.IndexFunc(s.items, func(x proto.YourAsk) bool { return x.ID == id })
	}
	for _, a := range u.added {
		if i := at(a.ID); i >= 0 && same(s.items[i], a) {
			s.items = slices.Delete(s.items, i, i+1)
		}
	}
	for k, b := range u.before {
		i := at(b.ID)
		switch {
		case i < 0 && u.after[k].ID == "":
			s.items = append(s.items, clone(b))
		case i < 0:
		case same(s.items[i], u.after[k]):
			s.items[i] = clone(b)
		default:
			s.items[i].Acts = slices.DeleteFunc(slices.Clone(s.items[i].Acts), func(a proto.Act) bool { return a.Approval == approval })
		}
	}
	if err := s.saveLocked(); err != nil {
		s.items = prev
		return fmt.Errorf("your asks: not kept: %w", err)
	}
	return nil
}

// actAsk: id is an ask an act made (an act on any item names it): its
// agents are dund's to set, from the act's child.
func actAsk(items []proto.YourAsk, id string) bool {
	return slices.ContainsFunc(items, func(it proto.YourAsk) bool {
		return slices.ContainsFunc(it.Acts, func(a proto.Act) bool { return a.Ask == id })
	})
}

// WithActs are the items with an act in state, every owner's: at dund's
// start, the pending acts it refuses and the recorded ones it starts.
func (s *Store) WithActs(state string) []proto.YourAsk {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []proto.YourAsk
	for _, it := range s.items {
		if slices.ContainsFunc(it.Acts, func(a proto.Act) bool { return a.State == state }) {
			out = append(out, clone(it))
		}
	}
	return out
}
