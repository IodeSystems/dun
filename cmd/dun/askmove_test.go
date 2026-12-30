package main

import (
	"context"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/modelperm"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

type askResult struct {
	v   string
	err error
}

func (r *askRig) start(ctx context.Context, q string, opts, rec []string) chan askResult {
	out := make(chan askResult, 1)
	go func() {
		v, err := r.ask(ctx, q, opts, false, false, rec)
		out <- askResult{v, err}
	}()
	return out
}

// A model approval open past its turn takes no question slot: the next
// turn's ask_user asks and is answered beside it, and each answer goes to
// its own question.
func TestEngineAsk_ModelApprovalBesideAnAsk(t *testing.T) {
	r := newAskRig(t)
	opts, rec := modelperm.Options()
	move := r.start(context.Background(), "The main agent wants a sub-agent on gem …", opts, rec)
	moveID := r.next("ask")["ask_id"].(string)
	other := r.start(context.Background(), "Which db?", []string{"SQLite", "Postgres"}, []string{"SQLite"})
	otherID := r.next("ask")["ask_id"].(string)
	r.write(&proto.Answer{AskID: otherID, Value: "Postgres"})
	if got := testwait.Recv(t, "the ask_user's answer", 0, other); got.err != nil || got.v != "Postgres" {
		t.Fatalf("ask_user: %+v", got)
	}
	r.write(&proto.Answer{AskID: moveID, Value: modelperm.AllowOnce})
	if got := testwait.Recv(t, "the approval's answer", 0, move); got.err != nil || got.v != modelperm.AllowOnce {
		t.Fatalf("approval: %+v", got)
	}
}

// The engine's stop ends a model approval, which no next engine asks
// again: every client is told it closed.
func TestEngineAsk_ModelApprovalClosedAtStop(t *testing.T) {
	r := newAskRig(t)
	opts, rec := modelperm.Options()
	move := r.start(context.Background(), "The main agent wants a sub-agent on gem …", opts, rec)
	id := r.next("ask")["ask_id"].(string)
	close(r.in.quit)
	done := r.next("answered")
	if done["ask_id"] != id || done["by"] != "ended" || !strings.Contains(done["value"].(string), "closed without an answer") {
		t.Fatalf("answered %+v", done)
	}
	if got := testwait.Recv(t, "the approval's end", 0, move); got.err == nil {
		t.Fatalf("approval: %+v", got)
	}
}
