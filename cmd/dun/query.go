package main

import (
	"context"
	"errors"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// The engine's half of dunctl q (harness/query.go): dund answers it (peer
// op "query").

var _ harness.QueryLink = (*peerLink)(nil)

// Query asks dund what addr reaches.
func (p *peerLink) Query(ctx context.Context, addr string) (proto.QueryResult, error) {
	rep, err := p.call(ctx, proto.PeerRequest{Op: "query", Text: addr})
	if err != nil {
		return proto.QueryResult{}, err
	}
	if rep.Query == nil {
		return proto.QueryResult{}, errors.New("dund answered without a result (an older dund? restart it: /upgrade)")
	}
	return *rep.Query, nil
}
