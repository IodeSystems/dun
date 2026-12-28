package harness

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// queryPeers answers a query as dund would: the address it was asked,
// written out, and one step.
type queryPeers struct {
	fakePeers
	asked []string
}

func (q *queryPeers) Query(_ context.Context, addr string) (proto.QueryResult, error) {
	q.asked = append(q.asked, addr)
	return proto.QueryResult{Address: addr, Nodes: []proto.QueryNode{{Address: "S#1", Kind: proto.QueryStep, Title: "Write it", State: "todo"}}}, nil
}

// dunctl q: the address read here (refused when it does not parse, never
// sent), dund's answer printed as text or JSON; no dund, no query.
func TestQuery_Ctl(t *testing.T) {
	parallel(t)
	peers := &queryPeers{}
	h, _ := harness(t, func(c *Config) { c.Peers = peers })
	tok := h.control.token
	if out, msg := ctlCall(t, h, tok, "q", map[string]any{"address": "dun#S#1?depsDepth=1"}); msg != "" || out != "S#1 · todo · Write it" {
		t.Fatalf("text: %q %q", out, msg)
	}
	out, msg := ctlCall(t, h, tok, "q", map[string]any{"address": "ya3", "json": true})
	var r proto.QueryResult
	if msg != "" || json.Unmarshal([]byte(out), &r) != nil || r.Address != "ask:ya3" || len(r.Nodes) != 1 {
		t.Fatalf("json: %q %q", out, msg)
	}
	if _, msg := ctlCall(t, h, tok, "q", map[string]any{"address": "S?filter=x"}); !strings.Contains(msg, "only depth and depsDepth") {
		t.Fatalf("a bad address: %q", msg)
	}
	if len(peers.asked) != 2 || peers.asked[0] != "S#1?depsDepth=1" {
		t.Fatalf("asked dund: %v", peers.asked)
	}
	bare, _ := harness(t)
	if _, msg := ctlCall(t, bare, bare.control.token, "q", map[string]any{"address": "S"}); !strings.Contains(msg, "needs dund") {
		t.Fatalf("no dund: %q", msg)
	}
}
