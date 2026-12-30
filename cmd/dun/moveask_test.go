package main

import (
	"context"
	"errors"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// The engine's move_ask: dund's verdict, and an older dund's unknown op
// read as harness.ErrNoMoveAsk (the engine then asks itself).
func TestPeerLinkMoveAsk(t *testing.T) {
	m := proto.ModelMove{Asker: "brief:aa", From: "/picked", To: "/gem", Question: "Allow gem?"}
	for _, c := range []struct {
		name          string
		rep           proto.PeerReply
		verdict, id   string
		noOp, isError bool
	}{
		{name: "wait", rep: proto.PeerReply{Move: proto.ModelWait, ID: "pa7"}, verdict: proto.ModelWait, id: "pa7"},
		{name: "allow", rep: proto.PeerReply{Move: proto.ModelAllow}, verdict: proto.ModelAllow},
		{name: "an older dund", rep: proto.PeerReply{Error: `unknown peer op "move_ask"`}, noOp: true},
		{name: "no verdict", rep: proto.PeerReply{}, noOp: true},
		{name: "a wait with no ask", rep: proto.PeerReply{Move: proto.ModelWait}, isError: true},
	} {
		wire := newPeerWire()
		link := newPeerLink(&emitter{w: wire})
		go func() {
			req := <-wire.reqs
			if req.Op != "move_ask" || req.Move == nil || req.Move.Asker != m.Asker {
				c.rep = proto.PeerReply{Error: "the request: " + req.Op}
			}
			c.rep.RID = req.RID
			link.reply(c.rep)
		}()
		v, id, _, err := link.MoveAsk(context.Background(), m)
		switch {
		case c.noOp:
			if !errors.Is(err, harness.ErrNoMoveAsk) {
				t.Errorf("%s: %v", c.name, err)
			}
		case c.isError:
			if err == nil || errors.Is(err, harness.ErrNoMoveAsk) {
				t.Errorf("%s: %v", c.name, err)
			}
		case err != nil || v != c.verdict || id != c.id:
			t.Errorf("%s: %q %q %v", c.name, v, id, err)
		}
	}
}
