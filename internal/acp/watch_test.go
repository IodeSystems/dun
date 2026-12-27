package acp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"

	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/dun/internal/testwait"
)

// nextClient is the next client_state the bridge sent dund.
func (f *fakeDund) nextClient() proto.ClientState {
	f.t.Helper()
	select {
	case c := <-f.clients:
		return c
	case <-testwait.After(f.t):
		f.t.Fatal("no client_state from the bridge")
	}
	return proto.ClientState{}
}

// The bridge tells dund it is an ACP client and how many prompts wait,
// at the session's open and at each change.
func TestClientStateReportsPending(t *testing.T) {
	r := newRig(t)
	sid := r.newSession()
	if c := r.d.nextClient(); c.Kind != proto.ClientACP || c.Pending != 0 {
		t.Fatalf("open: %+v", c)
	}
	ch := r.prompt(sid, "fix it")
	r.d.next()
	c := r.d.nextClient()
	if c.Pending != 1 || c.PendingSince == "" {
		t.Fatalf("pending: %+v", c)
	}
	if at, err := time.Parse(time.RFC3339, c.PendingSince); err != nil || time.Since(at) > time.Minute {
		t.Fatalf("since: %q %v", c.PendingSince, err)
	}
	r.d.emit(&proto.UserEcho{ID: "m1", Content: "fix it"}, &proto.Turn{Kind: "user"}, &proto.Done{})
	waitPrompt(t, ch)
	if c := r.d.nextClient(); c.Pending != 0 || c.PendingSince != "" {
		t.Fatalf("answered: %+v", c)
	}
}

func traceSession(t *testing.T) (*session, *bytes.Buffer) {
	var b bytes.Buffer
	s := newSession(context.Background(), "s1", t.TempDir(), &fakeEditor{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, false)
	s.trace = &tracer{w: &b, pid: 1}
	return s, &b
}

// Each prompt's answer is a trace line with its number, stop and error;
// never its text.
func TestTraceResolvedLines(t *testing.T) {
	s, b := traceSession(t)
	p1 := &prompt{text: "SECRET one", n: 1, at: time.Now(), inTurn: true, done: make(chan outcome, 1)}
	p2 := &prompt{text: "SECRET two", n: 2, at: time.Now(), done: make(chan outcome, 1)}
	s.prompts = []*prompt{p1, p2}
	s.endTurn(sdk.StopReasonEndTurn, nil)
	s.failAll(errors.New("lost dund"))
	got := b.String()
	for _, want := range []string{"prompt resolved id=1 stop=end_turn err=- ", `prompt resolved id=2 stop=- err="lost dund"`} {
		if !strings.Contains(got, want) {
			t.Errorf("trace lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "SECRET") {
		t.Errorf("trace holds prompt text:\n%s", got)
	}
}

// A prompt older than stuckAfter while dun is idle is STUCK, once, with
// the bridge's state for it; not while dun is busy.
func TestTraceStuck(t *testing.T) {
	s, b := traceSession(t)
	now := time.Now()
	p := &prompt{text: "SECRET", n: 3, at: now.Add(-2 * stuckAfter), echoed: true, inTurn: true, gap: true, done: make(chan outcome, 1)}
	young := &prompt{n: 4, at: now, done: make(chan outcome, 1)}
	s.prompts = []*prompt{p, young}
	s.untilHeld = true
	s.checkStuck(now) // no turn_state yet: not idle
	if b.Len() != 0 {
		t.Fatalf("busy, yet: %s", b)
	}
	s.noteTurnState(&proto.TurnState{Phase: proto.PhaseIdle})
	s.checkStuck(now)
	s.checkStuck(now.Add(stuckAfter / 2)) // id=3 again: not logged twice; id=4 still young
	got := b.String()
	want := "STUCK id=3 echoed=true inTurn=true gap=true slash=false age=2m0s untilHeld=true suspended=false ask=false cancel=false"
	if strings.Count(got, "STUCK") != 1 || !strings.Contains(got, want) {
		t.Fatalf("want one %q:\n%s", want, got)
	}
	if strings.Contains(got, "SECRET") {
		t.Errorf("trace holds prompt text:\n%s", got)
	}
}

// submit says how many prompts the new one queues behind.
func TestTraceSubmitQueuedBehind(t *testing.T) {
	s, b := traceSession(t)
	c, d := net.Pipe()
	defer c.Close()
	go io.Copy(io.Discard, d)
	s.link = newLink(c)
	for _, text := range []string{"one", "two"} {
		if _, err := s.submit(text); err != nil {
			t.Fatal(err)
		}
	}
	got := b.String()
	if !strings.Contains(got, "prompt id=1 queued_behind=0") || !strings.Contains(got, "prompt id=2 queued_behind=1") {
		t.Fatalf("trace:\n%s", got)
	}
}
