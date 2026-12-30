package dund

import (
	"io"
	"strings"
	"testing"

	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/proto"
)

// Increment 4 of docs/notes/work-queue-pull.md: a push cursor. An item
// pushed to an older engine stays queued until its line is written.

// stalled gives ses a writer whose lines wait until the returned reader
// is read or closed (an engine not reading yet).
func stalled(t *testing.T, ses *session) *io.PipeReader {
	t.Helper()
	pr, pw := io.Pipe()
	ses.mu.Lock()
	ew := ses.ew
	ses.ew = newEngWriter(pw, ses.id)
	ses.mu.Unlock()
	t.Cleanup(func() {
		_ = pr.Close()
		ses.mu.Lock()
		ses.ew = ew
		ses.mu.Unlock()
	})
	return pr
}

func pushingN(ses *session) (pushing, queued int) {
	ses.actMu.Lock()
	defer ses.actMu.Unlock()
	return len(ses.pushing), len(ses.queued)
}

// Put to the writer, an item is still queued (under the cursor, so not
// pushed twice); written, it leaves the queue.
func TestPush_AnItemLeavesTheQueueOnceWritten(t *testing.T) {
	svc, _, _ := newSvc(t)
	b, _ := svc.Create(alice, t.TempDir(), nil, "")
	ses, _ := svc.Get(alice, b)
	readyRead(t, ses) // an older engine, on push
	pr := stalled(t, ses)
	if err := svc.enqueue(ses, proto.NewCommand("", &proto.User{Content: "one", Auto: true}), false); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the item under the cursor", 0, func() bool { p, q := pushingN(ses); return p == 1 && q == 1 })
	ses.actMu.Lock()
	owed := ses.owedNow()
	ses.actMu.Unlock()
	if owed {
		t.Fatal("an item being written is owed again: it would be pushed twice")
	}
	go func() { _, _ = io.Copy(io.Discard, pr) }() // the engine reads
	testwait.Until(t, "the item written and gone", 0, func() bool { p, q := pushingN(ses); return p == 0 && q == 0 })
}

// A message being pushed when its session is forgotten is still queued:
// forget tells its sender it was not read (before, it was out of the
// queue until a late put-back, which told no one).
func TestForget_TellsTheSenderOfAMessageBeingPushed(t *testing.T) {
	svc, sp, _ := newSvc(t)
	b, _ := svc.Create(alice, t.TempDir(), nil, "")
	to, _ := svc.Get(alice, b)
	readyRead(t, to)
	f, _ := svc.Create(alice, t.TempDir(), nil, "")
	from, _ := svc.Get(alice, f)
	readyRead(t, from)
	stalled(t, to)
	// Queued, as a message that waited for its start or a flush: a root on
	// push writes one sent to it now at once, not through the queue.
	if err := svc.enqueue(to, proto.NewCommand("", &proto.PeerMsg{From: from.id, FromName: "from", Text: "please look"}), false); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the message under the cursor", 0, func() bool { p, q := pushingN(to); return p == 1 && q == 1 })
	if err := svc.Forget(alice, to.id); err != nil {
		t.Fatal(err)
	}
	if got := waitRecord(t, sp, "waking notice "+from.id+": "); !strings.Contains(got, "was not read") || !strings.Contains(got, "please look") {
		t.Errorf("the sender's notice: %q", got)
	}
}
