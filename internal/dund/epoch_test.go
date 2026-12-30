package dund

import (
	"errors"
	"testing"

	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/proto"
)

// Increment 3 of docs/notes/work-queue-pull.md "One start owner, write
// first": a write goes first and state changes after, so a refusal has
// nothing to undo.

// refusing makes ses's writer refuse every put from now (an engine not
// reading, or gone), and gives back the writer it had.
func refusing(t *testing.T, ses *session) {
	t.Helper()
	ses.mu.Lock()
	ew := ses.writer()
	refused := newEngWriter(ses.eng.Stdin(), ses.id)
	refused.close(errors.New("refused"))
	ses.ew = refused
	ses.mu.Unlock()
	t.Cleanup(func() {
		ses.mu.Lock()
		ses.ew = ew
		ses.mu.Unlock()
	})
}

// A refused answer to a Next leaves the Next open, as it was: nothing is
// marked handed, and the item stays queued for a later answer.
func TestPull_ARefusedAnswerLeavesTheNextOpen(t *testing.T) {
	svc, _, _ := pullSvc(t, 1, 0)
	root := pullRoot(t, svc)
	root.actMu.Lock()
	n := root.next
	root.actMu.Unlock()
	if n == nil {
		t.Fatal("the root is not in its Next")
	}
	refusing(t, root)
	if err := root.send(proto.NewCommand("", &proto.PeerMsg{From: "s0", Text: "work", Wake: true})); err != nil {
		t.Fatal(err)
	}
	svc.answerNext(root)
	root.actMu.Lock()
	defer root.actMu.Unlock()
	if root.next != n || root.handed != "" || len(root.queued) != 1 {
		t.Fatalf("next %v (was %v), handed %q, queued %d: want the Next open, nothing handed, the item queued", root.next, n, root.handed, len(root.queued))
	}
}

// The person's raw word refused leaves the Next open too (pullPerson
// voids it only once the word is put), and takes no slot.
func TestPull_ARefusedPersonsWriteVoidsNothingAndHoldsNoSlot(t *testing.T) {
	svc, sp, root := pullSvc(t, 1, 0)
	a := idle(t, svc, sp, root, "one")[0]
	testwait.Until(t, "a in its Next", 0, func() bool {
		a.actMu.Lock()
		defer a.actMu.Unlock()
		return a.next != nil
	})
	a.actMu.Lock()
	n := a.next
	a.actMu.Unlock()
	holds := svc.plans.Holds(a.id)
	refusing(t, a)
	a.mu.Lock()
	err := a.write(proto.NewCommand("", &proto.User{Content: "hi"}))
	a.mu.Unlock()
	if err == nil {
		t.Fatal("the write was not refused")
	}
	a.actMu.Lock()
	next := a.next
	a.actMu.Unlock()
	if next != n {
		t.Fatal("a refused write voided the Next")
	}
	if svc.plans.Holds(a.id) != holds {
		t.Fatalf("a refused write changed the slot: %v, was %v", svc.plans.Holds(a.id), holds)
	}
}
