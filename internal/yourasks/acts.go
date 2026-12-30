package yourasks

import (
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

// Acts runs f on the owner's items under the store's lock, and keeps what
// it changed, or nothing and its error.
func (s *Store) Acts(owner string, f func(t *Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := &Tx{owner: owner, next: s.next, At: s.Now()}
	for i := range s.items {
		c := clone(s.items[i])
		t.items = append(t.items, &c)
	}
	if err := f(t); err != nil {
		return err
	}
	items := make([]proto.YourAsk, len(t.items))
	for i, it := range t.items {
		items[i] = *it
	}
	prev, prevNext := s.items, s.next
	s.items, s.next = items, t.next
	if err := s.saveLocked(); err != nil {
		s.items, s.next = prev, prevNext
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

// Recorded are the items with an act still recorded (its child not yet
// spawned), every owner's: what dund starts at its start.
func (s *Store) Recorded() []proto.YourAsk {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []proto.YourAsk
	for _, it := range s.items {
		if slices.ContainsFunc(it.Acts, func(a proto.Act) bool { return a.State == proto.ActRecorded }) {
			out = append(out, clone(it))
		}
	}
	return out
}
