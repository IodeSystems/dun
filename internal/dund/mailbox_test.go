package dund

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// recv is b's next message, as the server's listener loop takes it.
func recv(t *testing.T, b *mailbox) proto.MsgIn {
	t.Helper()
	deadline := testwait.After(t)
	for {
		b.mu.Lock()
		for i, m := range b.msgs {
			if m.Seq > b.sent {
				b.sent = m.Seq
				if !b.ack {
					b.msgs = slices.Delete(b.msgs, i, i+1)
					b.saveLocked()
				}
				b.mu.Unlock()
				return proto.MsgIn{From: m.From, Text: m.Text, Seq: m.Seq}
			}
		}
		b.mu.Unlock()
		select {
		case <-b.wake:
		case <-deadline:
			t.Fatal("nothing arrived")
		}
	}
}

func listen(t *testing.T, svc *Service, name string) (*mailbox, int) {
	t.Helper()
	b, gen, _, err := svc.Listen(alice, proto.MsgListen{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return b, gen
}

// A listener's name is its own while it listens: a second claim, a live
// session's name and another owner's sends are refused; unlistening frees
// the name and ends the token, and its file goes.
func TestListen_NameIsHeldAndFreed(t *testing.T) {
	svc, _, dir := newSvc(t)
	b, gen := listen(t, svc, "claude")
	if _, _, _, err := svc.Listen(alice, proto.MsgListen{Name: "claude"}); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("a second listener: %v", err)
	}
	s1, _ := svc.Create(alice, t.TempDir(), nil, "")
	name := svc.Peers(alice, "")[0].Name
	if _, _, _, err := svc.Listen(alice, proto.MsgListen{Name: name}); err == nil {
		t.Fatalf("a live session's name %q was taken", name)
	}
	if _, err := svc.MsgSend("bob", proto.MsgSend{Token: b.token, To: s1, Text: "x"}); err == nil {
		t.Error("another owner used alice's token")
	}
	svc.Unlisten(b, gen)
	if _, err := svc.MsgSend(alice, proto.MsgSend{Token: b.token, To: s1, Text: "x"}); err == nil {
		t.Error("a token outlived its listener")
	}
	if fs, _ := filepath.Glob(filepath.Join(dir, "mailboxes", "*")); len(fs) != 0 {
		t.Errorf("an ended listener's file is kept: %v", fs)
	}
	b2, _, resumed, err := svc.Listen(alice, proto.MsgListen{Name: "claude", Token: b.token})
	if err != nil || resumed || b2.token == b.token {
		t.Errorf("the name was not freed: %v, resumed %v", err, resumed)
	}
}

// A listener sends to a session as its name; the session's dun_list shows
// the listener, and its dun_msg reaches it, from the session's name.
func TestListen_SessionsAndListenersTalk(t *testing.T) {
	svc, sp, _ := newSvc(t)
	b, _ := listen(t, svc, "claude")
	s1, _ := svc.Create(alice, t.TempDir(), nil, "")
	sent, err := svc.MsgSend(alice, proto.MsgSend{Token: b.token, To: s1, Text: "do the thing"})
	if err != nil || !strings.Contains(sent.Detail, "woken") {
		t.Fatalf("to a session: %+v %v", sent, err)
	}
	if r := waitRecord(t, sp, "peer "+s1+":"); !strings.Contains(r, "do the thing") {
		t.Fatalf("delivered %q", r)
	}
	if _, err := svc.PeerSend(alice, s1, "claude", "done it", true); err != nil {
		t.Fatal(err)
	}
	if m := recv(t, b); m.Text != "done it" || m.From != svc.Peers(alice, "")[0].Name {
		t.Fatalf("the listener got %+v", m)
	}
	if _, err := svc.MsgSend(alice, proto.MsgSend{To: "claude", Text: "from a shell"}); err != nil {
		t.Fatal(err)
	}
	if m := recv(t, b); m.From != "cli" {
		t.Errorf("no token: from %q, want cli", m.From)
	}
	rows := svc.listenerRows(alice)
	if len(rows) != 1 || rows[0].Name != "claude" {
		t.Errorf("dun_list's listener rows: %+v", rows)
	}
}

// restart stops svc as dund does (its listeners' connections close while it
// stops) and opens a new one on its dir.
func restart(t *testing.T, svc *Service, dir string, held map[*mailbox]int) *Service {
	t.Helper()
	svc.Close()
	for b, gen := range held {
		svc.Unlisten(b, gen)
	}
	next, err := New(dir, &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(next.Close)
	return next
}

// A message queued for a listener, sent to its connection but not acked,
// survives a restart; the listener takes its name back with its token and
// gets it, and one sent while it was away, once: a restart after the ack
// sends nothing again.
func TestListen_QueuedSurvivesRestart(t *testing.T) {
	svc, _, dir := newSvc(t)
	b, gen, _, err := svc.Listen(alice, proto.MsgListen{Name: "claude", Ack: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MsgSend(alice, proto.MsgSend{To: "claude", Text: "one"}); err != nil {
		t.Fatal(err)
	}
	if ms := b.take(); len(ms) != 1 || ms[0].Text != "one" || ms[0].Seq != 1 {
		t.Fatalf("took %+v", ms) // queued to the connection, lost with it
	}

	svc = restart(t, svc, dir, map[*mailbox]int{b: gen})
	if l := svc.Listeners(alice); len(l) != 1 || l[0] != "claude" {
		t.Fatalf("listeners after the restart: %v", l)
	}
	sent, err := svc.MsgSend(alice, proto.MsgSend{Token: b.token, To: "claude", Text: "two"})
	if err != nil || !strings.Contains(sent.Detail, "away") {
		t.Fatalf("to an away listener, with its own token: %+v %v", sent, err)
	}
	b2, gen2, resumed, err := svc.Listen(alice, proto.MsgListen{Name: "claude", Token: b.token, Ack: true})
	if err != nil || !resumed || b2.token != b.token {
		t.Fatalf("taking the name back: %v, resumed %v", err, resumed)
	}
	ms := b2.take()
	if len(ms) != 2 || ms[0].Text != "one" || ms[1].Text != "two" || ms[1].From != "claude" {
		t.Fatalf("after the restart: %+v", ms)
	}
	svc.MsgAck(alice, proto.MsgAck{Name: "claude", Seq: ms[1].Seq})
	if ms := b2.take(); len(ms) != 0 {
		t.Fatalf("again: %+v", ms)
	}

	svc = restart(t, svc, dir, map[*mailbox]int{b2: gen2})
	b3, _, _, err := svc.Listen(alice, proto.MsgListen{Name: "claude", Token: b.token, After: ms[1].Seq, Ack: true})
	if err != nil {
		t.Fatal(err)
	}
	if ms := b3.take(); len(ms) != 0 {
		t.Fatalf("acked messages came back: %+v", ms)
	}
	if _, err := svc.MsgSend(alice, proto.MsgSend{To: "claude", Text: "three"}); err != nil {
		t.Fatal(err)
	}
	if ms := b3.take(); len(ms) != 1 || ms[0].Seq != 3 {
		t.Fatalf("the seq did not go on: %+v", ms)
	}
}

// A listener that comes back with After drops what it printed but did not
// get to ack.
func TestListen_AfterSkipsWhatWasRead(t *testing.T) {
	svc, _, dir := newSvc(t)
	b, gen, _, _ := svc.Listen(alice, proto.MsgListen{Name: "claude", Ack: true})
	for _, s := range []string{"a", "b", "c"} {
		_, _ = svc.MsgSend(alice, proto.MsgSend{To: "claude", Text: s})
	}
	b.take()
	svc = restart(t, svc, dir, map[*mailbox]int{b: gen})
	b2, _, _, _ := svc.Listen(alice, proto.MsgListen{Name: "claude", Token: b.token, After: 2, Ack: true})
	if ms := b2.take(); len(ms) != 1 || ms[0].Text != "c" {
		t.Fatalf("after 2: %+v", ms)
	}
}

// A full box drops its oldest and says how many.
func TestListen_FullBoxDropsTheOldest(t *testing.T) {
	svc, _, _ := newSvc(t)
	b, _ := listen(t, svc, "claude")
	dropped := 0
	for i := range mailboxCap + 5 {
		dropped += b.put(proto.MsgIn{From: "x", Text: fmt.Sprint(i)})
	}
	if dropped != 5 {
		t.Fatalf("dropped %d", dropped)
	}
	if _, err := svc.MsgSend(alice, proto.MsgSend{To: "claude", Text: "last"}); err != nil {
		t.Fatal(err)
	}
	ms := b.take()
	if len(ms) != mailboxCap {
		t.Fatalf("%d kept, want %d", len(ms), mailboxCap)
	}
	if ms[0].Text == "0" || ms[len(ms)-2].Text != "last" {
		t.Errorf("kept %q … %q", ms[0].Text, ms[len(ms)-2].Text)
	}
	if last := ms[len(ms)-1]; last.From != "dun" || !strings.Contains(last.Text, "dropped") {
		t.Errorf("no word of the drop: %+v", last)
	}
}

// A message older than mailboxAge is dropped when a dund loads it; a box a
// restart kept ends when its listener has not come back in mailboxAway.
func TestListen_AgeAndAwayBounds(t *testing.T) {
	svc, _, dir := newSvc(t)
	b, gen, _, _ := svc.Listen(alice, proto.MsgListen{Name: "claude", Ack: true})
	_, _ = svc.MsgSend(alice, proto.MsgSend{To: "claude", Text: "old"})
	_, _ = svc.MsgSend(alice, proto.MsgSend{To: "claude", Text: "new"})
	b.mu.Lock()
	b.msgs[0].At = time.Now().Add(-mailboxAge - time.Minute)
	b.saveLocked()
	b.mu.Unlock()

	svc = restart(t, svc, dir, map[*mailbox]int{b: gen})
	kept := svc.box(alice, "claude")
	kept.mu.Lock()
	if len(kept.msgs) != 1 || kept.msgs[0].Text != "new" {
		t.Errorf("after the restart: %+v", kept.msgs)
	}
	kept.mu.Unlock()

	svc.mu.Lock()
	kept.away = time.Now().Add(-mailboxAway - time.Minute)
	svc.mu.Unlock()
	if l := svc.Listeners(alice); len(l) != 0 {
		t.Errorf("an away box outlived mailboxAway: %v", l)
	}
	if fs, _ := filepath.Glob(filepath.Join(dir, "mailboxes", "*")); len(fs) != 0 {
		t.Errorf("its file is kept: %v", fs)
	}
}
