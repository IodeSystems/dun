package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// epochDund is fakeDund for a dund whose log has epoch epoch: its list
// carries it, the events it sends are stamped with it (seqs from first),
// and each subscribe it is sent goes to subs.
func epochDund(epoch string, last uint64, first uint64, events []any, subs chan<- proto.Subscribe) func() (net.Conn, error) {
	items := []proto.SessionSummary{{ID: "s1", Running: true, LastSeq: last, Epoch: epoch}}
	return func() (net.Conn, error) {
		cli, srv := net.Pipe()
		go func() {
			defer srv.Close()
			// The events go from their own goroutine, so a send written
			// after the subscribe is read (net.Pipe blocks each write until
			// the other side reads it); mu keeps the frames whole.
			var mu sync.Mutex
			sc, enc := bufio.NewScanner(srv), json.NewEncoder(srv)
			answer := func(ev proto.Event) {
				mu.Lock()
				defer mu.Unlock()
				_ = enc.Encode(ev)
			}
			for sc.Scan() {
				var cmd proto.Command
				if err := json.Unmarshal(sc.Bytes(), &cmd); err != nil {
					return
				}
				switch p := cmd.Payload.(type) {
				case *proto.ListSessions:
					ev := proto.NewEvent(&proto.SessionList{Items: items})
					ev.Re = cmd.CID
					answer(ev)
				case *proto.User:
					ev := proto.NewEvent(&proto.Ack{})
					ev.Re = cmd.CID
					answer(ev)
				case *proto.Subscribe:
					subs <- *p
					ev := proto.NewEvent(&proto.Ack{})
					ev.Re = cmd.CID
					answer(ev)
					go func() {
						seq := first
						for _, pl := range events {
							e := proto.NewEvent(pl)
							e.Session, e.Epoch = "s1", epoch
							if _, ok := pl.(*proto.Snapshot); !ok {
								seq++
								e.Seq = seq
							}
							answer(e)
						}
						srv.Close()
					}()
				}
			}
		}()
		return cli, nil
	}
}

// The issue's case (i_1m7k6wf45dhmy9qv08qskk): dund restarted and its new
// log grew past the caller's event. With the old epoch, the number is not
// read in the new log: the subscribe carries the epoch, dund answers with a
// snapshot, and the result names the new log's event and epoch and says dund
// restarted. A number past the new log's end is no error either.
func TestMCP_WaitAcrossRestart(t *testing.T) {
	for _, after := range []uint64{5, 999} {
		subs := make(chan proto.Subscribe, 1)
		s := &mcpServer{dial: epochDund("new", 292, 0, snapshotEvents(proto.PhaseIdle, nil), subs)}
		got, err := s.call("dun_wait", map[string]any{"session": "s1", "after": float64(after), "epoch": "old", "timeout_s": float64(5)})
		if err != nil {
			t.Fatalf("after %d: %v", after, err)
		}
		if sub := <-subs; sub.After != after || sub.Epoch != "old" {
			t.Errorf("after %d: subscribed %+v", after, sub)
		}
		for _, want := range []string{"s1 · done · event 292 · epoch new", "dund restarted", "did it"} {
			if !strings.Contains(got, want) {
				t.Errorf("after %d: lacks %q:\n%s", after, want, got)
			}
		}
	}
}

// The log's own epoch reads on from the number, and one past its end is
// still an error.
func TestMCP_WaitSameEpoch(t *testing.T) {
	subs := make(chan proto.Subscribe, 1)
	s := &mcpServer{dial: epochDund("e1", 40, 40, []any{&proto.Message{Role: "assistant", Content: "hi"}, &proto.Done{}}, subs)}
	got, err := s.wait("s1", 40, "e1", "", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if sub := <-subs; sub.After != 40 || sub.Epoch != "e1" {
		t.Errorf("subscribed %+v", sub)
	}
	if !strings.HasPrefix(got, "session s1 · done · event 42 · epoch e1\n") || strings.Contains(got, "restarted") {
		t.Errorf("same epoch:\n%s", got)
	}
	if _, err := s.wait("s1", 99, "e1", "", time.Second); err == nil || !strings.Contains(err.Error(), "past the session's log") {
		t.Errorf("past end in the same epoch: %v", err)
	}
}

// A send subscribes from the log's end in the log's epoch, and its result
// gives the epoch to wait on with.
func TestMCP_SendCarriesEpoch(t *testing.T) {
	subs := make(chan proto.Subscribe, 1)
	s := &mcpServer{dial: epochDund("e1", 40, 40, []any{&proto.UserEcho{Content: "go"}, &proto.Done{}}, subs)}
	got, err := s.call("dun_send", map[string]any{"session": "s1", "text": "go", "timeout_s": float64(5)})
	if err != nil {
		t.Fatal(err)
	}
	if sub := <-subs; sub.After != 40 || sub.Epoch != "e1" {
		t.Errorf("subscribed %+v", sub)
	}
	if !strings.Contains(got, "· done · event 42 · epoch e1") {
		t.Errorf("send:\n%s", got)
	}

	s.dial = epochDund("e1", 7, 0, nil, subs)
	if got, _ := s.sessions(); !strings.Contains(got, "last event 7 · epoch e1") {
		t.Errorf("sessions: %q", got)
	}
}

// dun watch takes --epoch with --after; an old epoch reads from the
// snapshot, and each line names the event's epoch.
func TestWatch_Epoch(t *testing.T) {
	subs := make(chan proto.Subscribe, 1)
	var out, errw bytes.Buffer
	dial := epochDund("new", 292, 0, snapshotEvents(proto.PhaseIdle, nil), subs)
	if code := watchWith([]string{"s1", "--after", "999", "--epoch=old", "--once"}, &out, &errw, dial); code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errw.String())
	}
	if sub := <-subs; sub.After != 999 || sub.Epoch != "old" {
		t.Errorf("subscribed %+v", sub)
	}
	if out.String() != "s1 · done · event 292 · epoch new · did it\n" {
		t.Errorf("watch: %q", out.String())
	}

	out.Reset()
	dial = epochDund("e1", 40, 40, []any{&proto.Done{}}, subs)
	if code := watchWith([]string{"s1", "--once"}, &out, &errw, dial); code != 0 || out.String() != "s1 · done · event 41 · epoch e1\n" {
		t.Errorf("from the end: exit %d %q", code, out.String())
	}
	if sub := <-subs; sub.After != 40 || sub.Epoch != "e1" {
		t.Errorf("from the end subscribed %+v", sub)
	}

	errw.Reset()
	if code := watchWith([]string{"s1", "--epoch", "e1"}, &out, &errw, dial); code != 2 || !strings.Contains(errw.String(), "give both") {
		t.Errorf("--epoch without --after: exit %d %q", code, errw.String())
	}
}

// An event of another epoch moves the position to the new log's number,
// also a smaller one.
func TestMCPReply_SeeNewEpoch(t *testing.T) {
	r := mcpReply{seq: 500, epoch: "a"}
	r.see(proto.Event{Epoch: "a", Seq: 501})
	if r.seq != 501 || r.restarted {
		t.Fatalf("same epoch: %+v", r)
	}
	r.see(proto.Event{Epoch: "b", Seq: 12})
	if r.seq != 12 || r.epoch != "b" || !r.restarted {
		t.Fatalf("new epoch: %+v", r)
	}
	r = mcpReply{seq: 30}
	r.see(proto.Event{Epoch: "c", Seq: 31})
	if r.seq != 31 || r.epoch != "c" || r.restarted {
		t.Fatalf("first epoch named: %+v", r)
	}
}
