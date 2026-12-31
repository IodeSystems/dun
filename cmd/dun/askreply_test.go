package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"

	"github.com/iodesystems/std/testwait"
)

// askRig is engineAsk over an input stream the test writes and an
// emitter it reads.
type askRig struct {
	t      *testing.T
	ask    func(context.Context, string, []string, bool, bool, []string) (string, error)
	in     *inputStream
	inW    io.Writer
	events chan map[string]any
}

func newAskRig(t *testing.T) *askRig {
	evR, evW := io.Pipe()
	em := &emitter{w: evW}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	inR, inW := io.Pipe()
	t.Cleanup(func() { inW.Close(); evW.Close() })
	in := newInputStreamFrom(inR)
	r := &askRig{t: t, ask: engineAsk(em, in), in: in, inW: inW, events: make(chan map[string]any, 32)}
	go func() {
		sc := bufio.NewScanner(evR)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				r.events <- ev
			}
		}
	}()
	return r
}

func (r *askRig) write(cmd any) {
	r.t.Helper()
	b, _ := json.Marshal(proto.NewCommand("", cmd))
	if _, err := r.inW.Write(append(b, '\n')); err != nil {
		r.t.Fatal(err)
	}
}

func (r *askRig) next(typ string) map[string]any {
	r.t.Helper()
	deadline := testwait.After(r.t)
	for {
		select {
		case ev := <-r.events:
			if ev["type"] == typ {
				return ev
			}
		case <-deadline:
			r.t.Fatalf("no %s event", typ)
		}
	}
}

// A message the person sends while the turn waits on their question
// (ask_user's, dunctl ask's: Skip set) answers it at once with their
// words, marked as a reply: every client sees the question closed with
// it. The answer sends no user echo: the question's result
// is its line. The next message is not taken: the question is gone.
func TestEngineAsk_ChatReplyAnswers(t *testing.T) {
	r := newAskRig(t)
	type res struct {
		out string
		err error
	}
	got := make(chan res, 1)
	ctx := harness.WithAskExtra(context.Background(), harness.AskExtra{Skip: true})
	go func() {
		out, err := r.ask(ctx, "Which db?", []string{"SQLite", "Postgres"}, false, false, []string{"SQLite"})
		got <- res{out, err}
	}()
	id, _ := r.next("ask")["ask_id"].(string)
	r.write(&proto.User{Content: "  what would Postgres cost us?  "})
	select {
	case g := <-got:
		if g.err != nil || g.out != harness.AskReplied+"what would Postgres cost us?" {
			t.Fatalf("answer %q %v", g.out, g.err)
		}
	case <-testwait.After(t):
		t.Fatal("the message did not answer the question")
	}
	// No user_echo: the answer is the question's tool_result, which the
	// history shows; an echo had no user entry to match, so a reload
	// showed the message twice (the review of 216a3371).
	var a map[string]any
	for a == nil {
		select {
		case ev := <-r.events:
			switch ev["type"] {
			case "user":
				t.Fatalf("the answer was echoed: %+v", ev)
			case "answered":
				a = ev
			}
		case <-testwait.After(t):
			t.Fatal("no answered event")
		}
	}
	if a["ask_id"] != id || a["by"] != answerByChat || a["value"] != "what would Postgres cost us?" {
		t.Errorf("answered %+v", a)
	}
	if r.in.replyAsk(userMsg{content: "and another"}) {
		t.Error("a message after the question closed was taken as an answer")
	}
}

// Not every question takes a reply: one of dun's own (no Skip: the file
// access question) and a form are answered only by their answer.
func TestEngineAsk_ChatReplyOnlyThePersonsQuestion(t *testing.T) {
	r := newAskRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		_, _ = r.ask(ctx, "Allow read of /etc?", []string{"yes", "no"}, false, true, []string{"no"})
		close(done)
	}()
	r.next("ask")
	if r.in.replyAsk(userMsg{content: "yes"}) {
		t.Error("dun's own question took a message as its answer")
	}
	cancel()
	<-done
	// A command and a message with images are never an answer.
	stop := r.in.asking("a1")
	defer stop()
	if r.in.replyAsk(userMsg{content: "/model"}) || r.in.replyAsk(userMsg{content: "see", images: []proto.Image{{}}}) {
		t.Error("a command or an image was taken as an answer")
	}
}
