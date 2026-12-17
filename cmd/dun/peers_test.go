package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

func TestUnderDundUnsetsItself(t *testing.T) {
	t.Setenv("DUN_DUND", "1")
	if !underDund() {
		t.Fatal("DUN_DUND set, not under dund")
	}
	if underDund() {
		t.Fatal("still set: a dun run in exec would think it is under dund")
	}
}

// Peer frames reach the peer handler and never the answer channel: a peer
// message cannot answer an open ask_user.
func TestInputStreamRoutesPeerFrames(t *testing.T) {
	in := `{"type":"peer","from":"a","from_name":"dun:1","text":"yes","wake":true}` + "\n" +
		`{"type":"peer_reply","rid":"p1"}` + "\n" + `{"type":"servers"}` + "\n" + `{"type":"service_notice","text":"x"}` + "\n" + `{"type":"user","content":"after"}` + "\n"
	s := newInputStreamFrom(strings.NewReader(in))
	var mu sync.Mutex
	var got []string
	s.setPeerFn(func(typ string, line []byte) {
		mu.Lock()
		got = append(got, typ)
		mu.Unlock()
	})
	select {
	case a := <-s.answers:
		t.Fatalf("a peer frame answered: %q", a)
	case u := <-s.users:
		if u.content != "after" {
			t.Fatalf("user %q", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no user message")
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(got, ",") != "peer,peer_reply,servers,service_notice" {
		t.Fatalf("peer frames %v", got)
	}
}

// A dun_list call goes out as a peer_request and returns on the reply with
// its rid.
func TestPeerLinkRoundTrip(t *testing.T) {
	var out bytes.Buffer
	var outMu sync.Mutex
	em := &emitter{w: lockedWriter{&out, &outMu}}
	link := newPeerLink(em)
	go func() {
		for {
			outMu.Lock()
			line := out.String()
			outMu.Unlock()
			if strings.Contains(line, "peer_request") {
				var ev proto.Event
				_ = json.Unmarshal([]byte(strings.TrimSpace(line)), &ev)
				req := ev.Payload.(*proto.PeerRequest)
				link.reply(proto.PeerReply{RID: "other"}) // someone else's: dropped
				link.reply(proto.PeerReply{RID: req.RID, Sessions: []proto.PeerSession{
					{ID: "20261021-222836", Name: "dun:222836", Worktree: "/w/dun-worktree-1", Branch: "dun/1", You: true,
						LastActive: "2026-10-21T22:28:36Z", Shared: true}}})
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	ps, err := link.List(context.Background())
	if err != nil || len(ps) != 1 || ps[0].Name != "dun:222836" || !ps[0].You || ps[0].Worktree == "" || ps[0].LastActive.Hour() != 22 || !ps[0].Shared {
		t.Fatalf("%+v %v", ps, err)
	}
}

func TestPeerLinkTimesOutWithoutDund(t *testing.T) {
	old := peerTimeout
	peerTimeout = 50 * time.Millisecond
	defer func() { peerTimeout = old }()
	link := newPeerLink(&emitter{w: &bytes.Buffer{}})
	if _, err := link.Send(context.Background(), "x", "y", true); err == nil || !strings.Contains(err.Error(), "dund did not answer") {
		t.Fatalf("err %v", err)
	}
}

type lockedWriter struct {
	b  *bytes.Buffer
	mu *sync.Mutex
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// answerPeer answers link's next peer_request with rep (its rid set).
func answerPeer(link *peerLink, out *bytes.Buffer, outMu *sync.Mutex, rep proto.PeerReply) {
	for {
		outMu.Lock()
		line := out.String()
		outMu.Unlock()
		if strings.Contains(line, "peer_request") {
			var ev proto.Event
			_ = json.Unmarshal([]byte(strings.TrimSpace(line)), &ev)
			rep.RID = ev.Payload.(*proto.PeerRequest).RID
			link.reply(rep)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// dunctl loop lists the asking session's loops only, not its one-shot
// messages or another session's loops.
func TestPeerLinkLoopList(t *testing.T) {
	var out bytes.Buffer
	var outMu sync.Mutex
	link := newPeerLink(&emitter{w: lockedWriter{&out, &outMu}})
	at := time.Now().Add(time.Hour)
	go answerPeer(link, &out, &outMu, proto.PeerReply{Sched: &proto.SchedReply{Self: "me", Entries: []proto.SchedEntry{
		{ID: 1, Session: "me", Every: proto.SelfPaced, Text: "watch", Iteration: 2},
		{ID: 2, Session: "me", At: at, Text: "one shot"},
		{ID: 3, Session: "other", Every: time.Hour},
		{ID: 4, Session: "me", Every: 10 * time.Minute, At: at, Text: "poll"},
	}}})
	ls, err := link.LoopList(context.Background())
	if err != nil || len(ls) != 2 || ls[0].ID != 1 || ls[0].Runs != 2 || !ls[0].Next.IsZero() || ls[1].ID != 4 || !ls[1].Next.Equal(at) {
		t.Fatalf("%+v %v", ls, err)
	}
}

// dunctl loop gate is loop_ctl carrying the gate, over the real production
// link: the wire carries Action loop_ctl with Gate and Reason, the reply's
// entry becomes the model's LoopState, and the session gets a line about
// the gate in words a person reads. If peerLink loses LoopGate, the
// compile-time assertion in schedule.go fails the build and `dunctl loop
// gate` would answer "this dund link cannot set a gate" in a real session.
func TestPeerLinkLoopGate(t *testing.T) {
	var out bytes.Buffer
	var outMu sync.Mutex
	link := newPeerLink(&emitter{w: lockedWriter{&out, &outMu}})
	done := make(chan struct{})
	var got proto.SchedReq
	go func() {
		for {
			outMu.Lock()
			line := out.String()
			outMu.Unlock()
			if strings.Contains(line, "peer_request") {
				var ev proto.Event
				_ = json.Unmarshal([]byte(strings.TrimSpace(line)), &ev)
				req := ev.Payload.(*proto.PeerRequest)
				if req.Op == "sched" && req.Sched != nil {
					got = *req.Sched
				}
				link.reply(proto.PeerReply{RID: req.RID, Sched: &proto.SchedReply{Entry: &proto.SchedEntry{ID: 7, Session: "me", Every: proto.SelfPaced, Text: "watch", Gate: "make check", GateBy: "model"}}})
				close(done)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	st, err := link.LoopGate(context.Background(), "make check", "checks before firing")
	if err != nil {
		t.Fatalf("%v", err)
	}
	<-done
	if st.ID != 7 || st.Stopped {
		t.Fatalf("st %+v", st)
	}
	if got.Action != "loop_ctl" || got.Gate == nil || *got.Gate != "make check" || got.Reason != "checks before firing" {
		t.Fatalf("wire %+v", got)
	}
	outMu.Lock()
	line := out.String()
	outMu.Unlock()
	if !strings.Contains(line, "gate set by the model") || !strings.Contains(line, "checks before firing") {
		t.Fatalf("session got no line about the gate: %q", line)
	}
}

// dunctl loop set is loop_set over the real production link: the wire
// carries Action loop_set with the trigger, text and reason, the reply's
// entry becomes the model's LoopState, and the session gets a line about
// the loop in words a person reads. If peerLink loses LoopSet, the
// compile-time assertion in schedule.go fails the build and `dunctl loop
// set` would answer "this dund link cannot set loops" in a real session.
func TestPeerLinkLoopSet(t *testing.T) {
	var out bytes.Buffer
	var outMu sync.Mutex
	link := newPeerLink(&emitter{w: lockedWriter{&out, &outMu}})
	done := make(chan struct{})
	var got proto.SchedReq
	go func() {
		for {
			outMu.Lock()
			line := out.String()
			outMu.Unlock()
			if strings.Contains(line, "peer_request") {
				var ev proto.Event
				_ = json.Unmarshal([]byte(strings.TrimSpace(line)), &ev)
				req := ev.Payload.(*proto.PeerRequest)
				if req.Op == "sched" && req.Sched != nil {
					got = *req.Sched
				}
				link.reply(proto.PeerReply{RID: req.RID, Sched: &proto.SchedReply{Entry: &proto.SchedEntry{ID: 8, Session: "me", Every: 15 * time.Minute, Text: "check the deploy", SetBy: "model"}}})
				close(done)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	st, err := link.LoopSet(context.Background(), harness.LoopSpec{Every: 15 * time.Minute, Text: "check the deploy"}, "following the build")
	if err != nil {
		t.Fatalf("%v", err)
	}
	<-done
	if st.ID != 8 || st.Stopped {
		t.Fatalf("st %+v", st)
	}
	if got.Action != "loop_set" || got.Every != 15*time.Minute || got.Text != "check the deploy" || got.Reason != "following the build" {
		t.Fatalf("wire %+v", got)
	}
	outMu.Lock()
	line := out.String()
	outMu.Unlock()
	if !strings.Contains(line, "set by the model") || !strings.Contains(line, "following the build") {
		t.Fatalf("session got no line about the loop: %q", line)
	}
}
