package harness

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// dunctl q '<address>' (docs/notes/coordinators-and-asks.md "The
// address"): what an address reaches, by containment (depth) and needs
// (depsDepth). dund reads the plans and asks (peer op "query",
// plansvc.Query); this engine prints the answer. Read only, for any
// session, a sub-agent's too (read is open).

// QueryLink is a PeerLink that answers a query (cmd/dun's peerLink: dund).
type QueryLink interface {
	Query(ctx context.Context, addr string) (proto.QueryResult, error)
}

type queryParams struct {
	Address string `json:"address"`
	JSON    bool   `json:"json"`
}

// queryHandlers registers q.
func (h *Harness) queryHandlers(srv *ctl.Server) {
	srv.Handle("q", func(ctx context.Context, c ctl.Caller, raw json.RawMessage) (any, error) {
		ch, _ := c.Ref.(*Harness)
		if ch == nil {
			return nil, errors.New("no session for this token")
		}
		var p queryParams
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
		}
		a, err := proto.ParseAddress(p.Address)
		if err != nil {
			return nil, err
		}
		link, _ := ch.root().cfg.Peers.(QueryLink)
		if link == nil {
			return nil, plansvc.ErrNoQuery
		}
		r, err := link.Query(ctx, a.String())
		if err != nil {
			return nil, err
		}
		if p.JSON {
			b, err := json.MarshalIndent(r, "", " ")
			if err != nil {
				return nil, err
			}
			return text(string(b)), nil
		}
		return text(strings.TrimSpace(plansvc.QueryText(r))), nil
	})
}
