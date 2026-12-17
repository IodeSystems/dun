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
