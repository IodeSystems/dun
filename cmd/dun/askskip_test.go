package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

// The engine's ask puts a question's details and its skip on the ask
// event; an answer with skip is ErrAskSkipped, and every client is told
// the question closed.
func TestEngineAsk_DetailsAndSkip(t *testing.T) {
	evR, evW := io.Pipe()
	em := &emitter{w: evW}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	inR, inW := io.Pipe()
	in := newInputStreamFrom(inR)
	ask := engineAsk(em, in)

	events := make(chan map[string]any, 16)
	go func() {
		sc := bufio.NewScanner(evR)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				events <- ev
			}
		}
	}()
	next := func(typ string) map[string]any {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case ev := <-events:
				if ev["type"] == typ {
					return ev
				}
			case <-deadline:
				t.Fatalf("no %s event", typ)
			}
		}
	}

	errc := make(chan error, 1)
	ctx := harness.WithAskExtra(context.Background(), harness.AskExtra{Details: []string{"one file", ""}, Skip: true})
	go func() {
		_, err := ask(ctx, "Which db?", []string{"SQLite", "Postgres"}, false, false, []string{"SQLite"})
		errc <- err
	}()
	ev := next("ask")
	var a proto.Ask
	b, _ := json.Marshal(ev)
	if json.Unmarshal(b, &a) != nil || a.AskID == "" || !a.Skip || !slices.Equal(a.Details, []string{"one file", ""}) {
		t.Fatalf("ask %s", b)
	}
	cmd, _ := json.Marshal(proto.NewCommand("", &proto.Answer{AskID: a.AskID, Skip: true}))
	if _, err := inW.Write(append(cmd, '\n')); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errc:
		if !errors.Is(err, harness.ErrAskSkipped) {
			t.Fatalf("err %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the skip did not end the question")
	}
	if done := next("answered"); done["value"] != askSkipped || done["ask_id"] != a.AskID {
		t.Errorf("answered %+v", done)
	}
}

// End call on a question (harness toolend.go): the ask ends, and every
// client is told it closed, by "ended", with the result the model reads.
func TestEngineAsk_Ended(t *testing.T) {
	evR, evW := io.Pipe()
	em := &emitter{w: evW}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	inR, _ := io.Pipe()
	ask := engineAsk(em, newInputStreamFrom(inR))
	events := make(chan map[string]any, 16)
	go func() {
		sc := bufio.NewScanner(evR)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				events <- ev
			}
		}
	}()
	errc := make(chan error, 1)
	go func() {
		_, err := ask(harness.EndedContext(context.Background(), "wrong question"), "Which db?", []string{"a", "b"}, false, false, []string{"a"})
		errc <- err
	}()
	var askID string
	for deadline := time.After(10 * time.Second); ; {
		select {
		case ev := <-events:
			if ev["type"] == "ask" {
				askID, _ = ev["ask_id"].(string)
				continue
			}
			if ev["type"] != "answered" {
				continue
			}
			if ev["by"] != "ended" || ev["ask_id"] != askID || ev["value"] != "The user ended this call: wrong question" {
				t.Fatalf("answered %+v", ev)
			}
		case <-deadline:
			t.Fatal("no answered event")
		}
		break
	}
	if err := <-errc; err == nil {
		t.Error("an ended question answered")
	}
}

// A question waiting its turn behind an open one gives up with its ctx
// (a spawn's start past its deadline, agentlimits.go), and asks nothing:
// it held the engine's one-question lock for as long as the open one
// stayed open.
func TestEngineAsk_WaitingQuestionEndsWithItsCtx(t *testing.T) {
	evR, evW := io.Pipe()
	em := &emitter{w: evW}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	inR, _ := io.Pipe()
	ask := engineAsk(em, newInputStreamFrom(inR))
	asks := make(chan string, 4)
	go func() {
		sc := bufio.NewScanner(evR)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["type"] == "ask" {
				q, _ := ev["question"].(string)
				asks <- q
			}
		}
	}()
	open, stop := context.WithCancel(context.Background())
	defer stop()
	go func() { _, _ = ask(open, "the open one", nil, false, false, nil) }()
	if q := testwait.Recv(t, "the open question", 10*time.Second, asks); q != "the open one" {
		t.Fatalf("asked %q", q)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := ask(ctx, "the waiting one", nil, false, false, nil)
		errc <- err
	}()
	cancel()
	if err := testwait.Recv(t, "the waiting question's end", 10*time.Second, errc); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	select {
	case q := <-asks:
		t.Errorf("asked %q while one was open", q)
	default:
	}
}
