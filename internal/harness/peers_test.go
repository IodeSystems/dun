package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/std/testwait"
)

type fakePeers struct {
	list   []PeerSession
	sent   []string
	agents []int // each send's sending sub-agent (0 the session)
	err    error
	// loop, set, delivers what is sent as dund does for one engine
	// (loopDeliver).
	loop *Harness
}

func (f *fakePeers) List(context.Context) ([]PeerSession, error) { return f.list, f.err }

func (f *fakePeers) Send(_ context.Context, agent int, to, text string, wake bool) (PeerSent, error) {
	if f.err != nil {
		return PeerSent{}, f.err
	}
	f.agents = append(f.agents, agent)
	f.sent = append(f.sent, to+"|"+text+"|"+map[bool]string{true: "wake", false: "quiet"}[wake])
	if f.loop != nil {
		return loopDeliver(f.loop, agent, to, text, wake)
	}
	return PeerSent{ID: "20261021-222836", Name: "dun:222836", Started: wake}, nil
}

// Busy: the message is lifted into the next tool result, in dun's envelope
// naming the sender, and frees a waiting exec the way a typed message does.
func TestPeerMessage_BusyLiftsAndFreesAWait(t *testing.T) {
	h := testHarness(t)
	wait := h.userWaiting()
	h.PeerMessage("20261021-230000", "raglit:230000", "is the index rebuilt?", true)
	select {
	case <-wait:
	case <-testwait.After(t):
		t.Fatal("a peer message must free a wait")
	}
	out := h.liftQueued("", "tool output")
	for _, want := range []string{"tool output", "[dun] raglit:230000 (20261021-230000) says:\nis the index rebuilt?",
		"not your user", `dunctl msg 20261021-230000 "…"`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}

// Idle with wake: the driver is woken and the turn has the message.
func TestPeerMessage_IdleWakeStartsATurn(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	h.PeerMessage("a", "dun:1", "hello", true)
	select {
	case <-h.Wake():
	default:
		t.Fatal("no wake")
	}
	if h.Pending() != 1 {
		t.Fatalf("Pending %d", h.Pending())
	}
	if n := h.flushQueued(); n != 1 {
		t.Fatalf("flushed %d", n)
	}
}

// wake:false: nothing wakes and nothing is pending — it rides the next turn
// that runs anyway. A wait already started is freed (a running turn reads
// every notice at its next boundary), and a later one is not cut short.
func TestPeerMessage_NoWakeWaitsForTheNextTurn(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	wait := h.userWaiting()
	h.PeerMessage("a", "dun:1", "fyi", false)
	select {
	case <-h.Wake():
		t.Fatal("woken")
	default:
	}
	select {
	case <-wait:
	default:
		t.Fatal("a wait already started was not freed")
	}
	select {
	case <-h.userWaiting():
		t.Fatal("a quiet notice cut a new wait short")
	default:
	}
	if h.Pending() != 0 || h.Queued() != 0 {
		t.Fatalf("Pending %d Queued %d", h.Pending(), h.Queued())
	}
	if h.flushQueued() != 0 || h.flushSilent() != 1 {
		t.Fatal("not carried by the next turn")
	}
}

// dund's word about the service reaches the model labelled as dun's, and
// is news worth a turn.
func TestServiceNotice_QueuedAsDunsAndWakes(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	h.ServiceNotice("dun is about to be upgraded")
	h.noteMu.Lock()
	q := append([]queued(nil), h.queue...)
	h.noteMu.Unlock()
	if len(q) != 1 || q[0].kind != queuedNotice || q[0].text != "[dun] dun is about to be upgraded" || !q[0].policy().causesTurn {
		t.Fatalf("queued: %+v", q)
	}
	select {
	case <-h.wake:
	default:
		t.Error("an idle session should be woken for it")
	}
}

// A quiet service notice is dun's word too, but no news worth a turn: an
// idle session is not woken for it (a pending upgrade must not start turns).
func TestServiceNoticeQuiet_QueuedAndWakesNothing(t *testing.T) {
	parallel(t)
	h := testHarness(t)
	h.ServiceNoticeQuiet("dun is about to be upgraded")
	h.noteMu.Lock()
	q := append([]queued(nil), h.queue...)
	h.noteMu.Unlock()
	if len(q) != 1 || q[0].kind != queuedNoticeQuiet || q[0].text != "[dun] dun is about to be upgraded" || q[0].policy().causesTurn {
		t.Fatalf("queued: %+v", q)
	}
	select {
	case <-h.wake:
		t.Error("an idle session was woken")
	default:
	}
}
