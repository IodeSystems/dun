package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// The engine hosts its sub-agents' sessions (childhost.go): a child's
// events go out on the session's stdio tagged with its id <session>.<n>,
// and a command dund sends for that id reaches it, its answer included,
// never the session's own input.
func TestChildHost_TagsEventsAndRoutesCommands(t *testing.T) {
	evR, evW := io.Pipe()
	em := &emitter{w: evW, session: "s"}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	inR, inW := io.Pipe()
	in := newInputStreamFrom(inR)
	var host harness.ChildHost = newChildHost(em, in, true)

	events := make(chan proto.Event, 64)
	go func() {
		sc := bufio.NewScanner(evR)
		for sc.Scan() {
			var ev proto.Event
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				events <- ev
			}
		}
	}()
	next := func(typ string) proto.Event {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case ev := <-events:
				if ev.Type == typ {
					return ev
				}
			case <-deadline:
				t.Fatalf("no %s event", typ)
			}
		}
	}

	var cfg harness.Config
	host.Wire("s.2", &cfg)
	if cfg.OnToken == nil || cfg.OnToolStart == nil || cfg.Ask == nil || cfg.OnJobs == nil {
		t.Fatal("Wire left the child's callbacks unset")
	}
	cfg.OnJobs([]harness.JobInfo{{ID: 1, Command: "sleep 1", State: "running"}})
	if ev := next(proto.TypeOf(&proto.Jobs{})); ev.Session != "s.2" {
		t.Errorf("the child's jobs: session %q", ev.Session)
	} else if j, _ := ev.Payload.(*proto.Jobs); len(j.Jobs) != 1 || j.Jobs[0].Command != "sleep 1" || j.Jobs[0].Agent != 0 {
		t.Errorf("the child's jobs: %+v", j)
	}
	host.QueuedEcho("s.2", "m-queued", "steer it")
	if ev := next(proto.TypeOf(&proto.UserEcho{})); ev.Session != "s.2" {
		t.Errorf("the queued tell: session %q", ev.Session)
	} else if echo, _ := ev.Payload.(*proto.UserEcho); echo.ID != "m-queued" || echo.Content != "steer it" || !echo.Queued {
		t.Errorf("the queued tell: %+v", echo)
	}
	host.TurnBegan("s.2", "fix the build")
	if ev := next(proto.TypeOf(&proto.UserEcho{})); ev.Session != "s.2" {
		t.Errorf("the child's message: session %q", ev.Session)
	}
	if ev := next(proto.TypeOf(&proto.Turn{})); ev.Session != "s.2" {
		t.Errorf("the child's turn state: session %q", ev.Session)
	}
	cfg.OnToken("hel")
	if ev := next(proto.TypeOf(&proto.Token{})); ev.Session != "s.2" {
		t.Errorf("the child's token: session %q", ev.Session)
	}
	cfg.OnMetaNote("idle_check", "the turn is idle")
	if ev := next(proto.TypeOf(&proto.Notification{})); ev.Session != "s.2" {
		t.Errorf("the child's meta note: session %q", ev.Session)
	} else if n, _ := ev.Payload.(*proto.Notification); n.Kind != "meta" || n.Tag != "idle_check" {
		t.Errorf("the child's meta note: kind %q tag %q", n.Kind, n.Tag)
	}
	host.TurnEnded("s.2", agent.TurnResult{Reply: "built"}, nil)
	if ev := next(proto.TypeOf(&proto.Message{})); ev.Session != "s.2" || ev.Payload.(*proto.Message).Content != "built" {
		t.Errorf("the child's reply: %+v", ev)
	}
	next(proto.TypeOf(&proto.Done{}))
	em.emit(&proto.Notification{Text: "the parent's"})
	if ev := next(proto.TypeOf(&proto.Notification{})); ev.Session != "s" {
		t.Errorf("the parent's event: session %q", ev.Session)
	}

	// A command for the child's id goes to the child handler, not to the
	// session's users; its question is answered there.
	frames := make(chan childFrame, 4)
	in.setChildFn(func(f childFrame) {
		if f.typ == "answer" {
			host.(*childHost).command(nil, f.id, f.n, f.typ, f.msg, f.ans)
			return
		}
		frames <- f
	})
	write := func(c proto.Command) {
		t.Helper()
		b, _ := json.Marshal(c)
		if _, err := inW.Write(append(b, '\n')); err != nil {
			t.Fatal(err)
		}
	}
	c := proto.NewCommand("", &proto.User{Content: "go on"})
	c.Session = "s.2"
	write(c)
	select {
	case f := <-frames:
		if f.id != "s.2" || f.n != 2 || f.typ != "user" || f.msg.content != "go on" {
			t.Errorf("frame %+v", f)
		}
	case m := <-in.users:
		t.Fatalf("the child's message reached the session's input: %+v", m)
	case <-time.After(10 * time.Second):
		t.Fatal("no frame")
	}

	got := make(chan string, 1)
	go func() {
		v, _ := cfg.Ask(context.Background(), "Which?", []string{"a", "b"}, false, true, nil)
		got <- v
	}()
	ask := next(proto.TypeOf(&proto.Ask{}))
	if ask.Session != "s.2" {
		t.Errorf("the child's question: session %q", ask.Session)
	}
	a := proto.NewCommand("", &proto.Answer{Value: "b", AskID: ask.Payload.(*proto.Ask).AskID})
	a.Session = "s.2"
	write(a)
	select {
	case v := <-got:
		if v != "b" {
			t.Errorf("answer %q", v)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the child's question got no answer")
	}
}
