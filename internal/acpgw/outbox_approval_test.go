package acpgw

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/proto"
)

// fakeDundGate is dund on a unix socket: plan_list serves l; a
// plan_answer is handed to seen, waits for release, then answers — with
// fail's Ack error when fail is set (the answer did not reach the
// owner), else PlanAnswered. release nil: answer at once.
func fakeDundGate(t *testing.T, l proto.PlanListing, seen chan proto.PlanAnswer, release chan struct{}, fail string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var cmd proto.Command
				if json.NewDecoder(bufio.NewReader(c)).Decode(&cmd) != nil {
					return
				}
				var ev proto.Event
				switch p := cmd.Payload.(type) {
				case *proto.PlanList:
					ev = proto.NewEvent(&l)
				case *proto.PlanAnswer:
					select {
					case seen <- *p:
					default: // a second answer with nobody reading: dropped
					}
					if release != nil {
						<-release
					}
					if fail != "" {
						ev = proto.NewEvent(&proto.Ack{Error: fail})
					} else {
						ev = proto.NewEvent(&proto.PlanAnswered{Sent: "step 2: you approved outbox item " + p.Item})
					}
				default:
					ev = proto.NewEvent(&proto.Ack{Error: cmd.Type + " needs a session"})
				}
				ev.Re = cmd.CID
				_ = json.NewEncoder(c).Encode(ev)
			}()
		}
	}()
	return sock
}

// An approval wakes the owner with the item's id, and is dropped when the
// host did not take it: the approval is recorded pending before the
// answer goes out (no publishing call can use it while it is on its way),
// the host's answer carries the item's id, and the approval is usable
// once the host took it. When the host did not take it, the approval is
// gone: its id goes nowhere, and the ask stays open for another answer.
func TestOutbox_ApprovalToldCycle(t *testing.T) {
	l := proto.PlanListing{Asks: []proto.StepAsk{{ID: "pa1", Session: "d-own", Step: "2", Kind: proto.AskOutbox, Question: "Send to #eng?", Why: "Dana asked",
		Outbox: &proto.OutboxItem{Mode: "text", To: "#eng", InReplyTo: `Dana in #eng: "when?"`, Text: "Friday."}}}}
	ctx := context.Background()
	srv, hs := newTestServer(t)
	srv.Home = t.TempDir()
	g := srv.outbox.get()
	st := g.Store
	check := func(id string) error {
		_, done, err := g.Check(ctx, "slack", "slack_post_message", map[string]any{"channel_id": "C1", "text": "Friday.", outbox.Arg: id}, nil, nil)
		if done != nil {
			done(false) // no call went out; the approval is free
		}
		return err
	}

	// The cycle: the answer is held by dund while it is on its way.
	seen := make(chan proto.PlanAnswer, 4)
	release := make(chan struct{})
	srv.msg.dund = func() string { return fakeDundGate(t, l, seen, release, "") }

	done := make(chan int, 1)
	go func() {
		c, _ := call(t, hs, "POST", "/plans/answer", map[string]any{"id": "pa1", "approve": true})
		done <- c
	}()
	var got proto.PlanAnswer
	select {
	case got = <-seen:
	case <-time.After(10 * time.Second):
		t.Fatal("dund never got the answer")
	}
	// On its way: the approval is recorded, pending — its id is the
	// host's to carry, and no call may use it yet.
	ap, ok := st.Get(got.Item)
	if !ok || !ap.Pending || !strings.HasPrefix(got.Item, "ob-pa1-") {
		t.Fatalf("pending: %+v %v %q", ap, ok, got.Item)
	}
	if got.Text != "Friday." || got.Rev != 0 {
		t.Fatalf("the owner is woken with the item's id and its words: %+v", got)
	}
	if err := check(got.Item); err == nil || !strings.Contains(err.Error(), "being delivered") {
		t.Fatalf("while the answer is on its way: %v", err)
	}

	close(release) // the host took it: the approval is usable
	if c := <-done; c != 200 {
		t.Fatalf("answer: %d", c)
	}
	ap, ok = st.Get(got.Item)
	if !ok || ap.Pending {
		t.Fatalf("usable once dund took it: %+v %v", ap, ok)
	}
	if err := check(got.Item); err != nil {
		t.Fatalf("usable at the approved text: %v", err)
	}

	// The host did not take it: the approval is dropped and its id goes
	// nowhere, so a call at that id is refused as an unknown id is.
	failSeen := make(chan proto.PlanAnswer, 4)
	srv.msg.dund = func() string { return fakeDundGate(t, l, failSeen, nil, "dund did not reach the owner") }
	if c, _ := call(t, hs, "POST", "/plans/answer", map[string]any{"id": "pa1", "approve": true}); c != 502 {
		t.Fatalf("an answer dund did not take: %d", c)
	}
	var got2 proto.PlanAnswer
	select {
	case got2 = <-failSeen:
	case <-time.After(10 * time.Second):
		t.Fatal("dund never got the answer")
	}
	if got2.Item == "" || !strings.HasPrefix(got2.Item, "ob-pa1-") {
		t.Fatalf("the failed answer still carried an id: %+v", got2)
	}
	if _, ok := st.Get(got2.Item); ok {
		t.Fatal("an approval the host did not take was kept")
	}
	if err := check(got2.Item); err == nil || !strings.Contains(err.Error(), "not an approved outbox item") {
		t.Fatalf("dropped: %v", err)
	}
}
