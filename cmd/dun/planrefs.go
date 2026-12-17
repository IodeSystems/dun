package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// The engine's half of needs on other plans' steps (harness/xneeds.go,
// docs/sessions.md "Plans that need other plans"): dund resolves them
// (peer op plan_refs) and, when the other step moves, sends the control
// plan-xneed and a message.

// The production link resolves them: the assertion fails to compile if
// the method goes away.
var _ harness.PlanRefsLink = (*peerLink)(nil)

// ResolveRefs asks dund to resolve g's needs on other plans' steps: g as
// dund gives it back, each need made its plan's id and its state set.
func (p *peerLink) ResolveRefs(ctx context.Context, g *taskgraph.Graph) (*taskgraph.Graph, error) {
	b, err := json.Marshal(g)
	if err != nil {
		return nil, err
	}
	rep, err := p.call(ctx, proto.PeerRequest{Op: "plan_refs", Refs: &proto.PlanRefsReq{Graph: b}})
	if err != nil {
		return nil, err
	}
	if len(rep.Graph) == 0 {
		return nil, errors.New("dund answered without the plan (an older dund? restart it: /upgrade)")
	}
	var out taskgraph.Graph
	if err := json.Unmarshal(rep.Graph, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
