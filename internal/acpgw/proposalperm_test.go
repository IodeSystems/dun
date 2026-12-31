package acpgw

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// proposalAsked is the gateway's proposal request on a desk.
func proposalAsked(d *desk) got {
	d.t.Helper()
	g, _ := d.until("the proposal request", func(g got) bool {
		return g.Method == methodPermission && strings.Contains(string(g.Params), metaProposal)
	})
	return g
}

// withdrawnOn reads d until request id is withdrawn.
func withdrawnOn(d *desk, id json.RawMessage) {
	d.t.Helper()
	d.until("the request withdrawn", func(g got) bool {
		return g.Method == methodCancelRequest && strings.Contains(string(g.Params), string(id))
	})
}

// A pending proposal reaches every ACP client on its session as a
// session/request_permission of the gateway's own (aw4
// i_1ma2a71c4ey30gej46tpcq): the title names the artifacts and the use,
// _meta the proposal. A client's approve is the person's answer on the
// kept ask (the step closes, proposal_status says approved) and the other
// client's copy is withdrawn; an answer from the desk's card withdraws it
// from both; an ask that goes withdraws its request, and a sync raises no
// second request for one ask. /plans lists the kept ask, not the request.
func TestProposalRequest(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d1 := dial(t, hs)
	d1.init()
	sid := d1.newSessionIn(t.TempDir())
	url, auth := sysServer(t, d1, sid)
	d2 := dial(t, hs)
	d2.init()
	lid := d2.request("session/load", map[string]any{"sessionId": sid, "cwd": "/tmp", "mcpServers": []any{}})
	d2.until("session/load answer", isResponse(lid))
	propose := func(use string) string {
		t.Helper()
		_, body, err := mcpCall(url, auth, "tools/call", map[string]any{"name": "propose", "arguments": map[string]any{
			"artifacts": []any{map[string]any{"link": "https://github.com/o/r/pull/12", "version": "3f2a9c1"}, map[string]any{"text": "Friday.", "name": "reply"}},
			"use":       use, "why": "she asked", "tldr": "t", "risks": "none"}})
		if err != nil {
			t.Fatal(err)
		}
		var r struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		var p proto.Proposed
		if json.Unmarshal(body, &r) != nil || len(r.Result.Content) == 0 || json.Unmarshal([]byte(r.Result.Content[0].Text), &p) != nil || p.ID == "" {
			t.Fatalf("propose: %s", body)
		}
		return p.ID
	}
	status := func(id string) string {
		return s.tasks.asks.Status("fake:"+sid, id, nil).Status
	}

	// Approved from a client.
	id := propose("reply to Dana")
	q1, q2 := proposalAsked(d1), proposalAsked(d2)
	if string(q1.ID) != string(q2.ID) {
		t.Fatalf("two requests for one proposal: %s %s", q1.ID, q2.ID)
	}
	var pp struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			Title string `json:"title"`
		} `json:"toolCall"`
		Meta map[string]struct {
			ID string `json:"id"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(q1.Params, &pp)
	if pp.SessionID != sid || pp.Meta[metaProposal].ID != id ||
		!strings.Contains(pp.ToolCall.Title, "https://github.com/o/r/pull/12, reply") || !strings.Contains(pp.ToolCall.Title, "for reply to Dana") {
		t.Fatalf("the request: %s", q1.Params)
	}
	_, l := call(t, hs, "GET", "/plans", nil)
	b, _ := json.Marshal(l)
	var listed struct {
		Asks []askRow `json:"asks"`
	}
	_ = json.Unmarshal(b, &listed)
	if len(listed.Asks) != 1 || listed.Asks[0].ID != id || listed.Asks[0].Live != nil {
		t.Fatalf("/plans lists the kept ask once: %s", b)
	}
	pick(d2, q2, "approve")
	withdrawnOn(d1, q1.ID)
	testwait.Until(t, "approved", 0, func() bool { return status(id) == proto.ProposalApproved })
	testwait.Until(t, "the step closed", 0, func() bool {
		dd, _ := s.tasks.store.Load(context.Background(), "fake:"+sid)
		n := dd.Graph.Get("1")
		return n != nil && n.Status == taskgraph.Done
	})

	// Rejected from the desk's card: withdrawn from both clients.
	id = propose("reply to Lee")
	q1, q2 = proposalAsked(d1), proposalAsked(d2)
	if c, out := call(t, hs, "POST", "/plans/answer", map[string]any{"id": id, "reject": true}); c != 200 {
		t.Fatalf("reject: %d %v", c, out)
	}
	withdrawnOn(d1, q1.ID)
	withdrawnOn(d2, q2.ID)
	if st := status(id); st != proto.ProposalRejected {
		t.Fatalf("rejected from the card: %s", st)
	}
	// A late answer to the withdrawn request records nothing more.
	pick(d1, q1, "approve")
	rejected := id

	// Its ask gone: withdrawn, settled, and not asked again.
	id = propose("reply to Kim")
	q1, q2 = proposalAsked(d1), proposalAsked(d2)
	s.tasks.asks.Drop(func(r plansvc.Rec) bool { return r.ID == id })
	s.syncProposals()
	withdrawnOn(d1, q1.ID)
	withdrawnOn(d2, q2.ID)
	s.syncProposals()
	if st := status(rejected); st != proto.ProposalRejected {
		t.Fatalf("the late answer changed the record: %s", st)
	}
	noProposalRequest(t, d2)
}

// noProposalRequest asserts no proposal request arrives at d within a
// short window. The session's other traffic may (aw4
// i_1ma5gwcyy8pzrxa22wt3em: the fake agent's "hi" to a message the hub
// sent the session failed noMore, which takes any message for the second
// request). Like noMore, it leaves d's connection unreadable after.
func noProposalRequest(t *testing.T, d *desk) {
	t.Helper()
	_ = d.ws.SetReadDeadline(time.Now().Add(300 * time.Millisecond)) // testlint:timer a window: no proposal request within it
	defer d.ws.SetReadDeadline(time.Time{})
	for {
		var g got
		if err := d.ws.ReadJSON(&g); err != nil {
			return
		}
		if g.Method == methodPermission && strings.Contains(string(g.Params), metaProposal) {
			t.Fatalf("a second request: %s", g.Params)
		}
	}
}

// An agent's own request that carries the proposal marker has it taken
// out: only the gateway's request stands for a proposal.
func TestProposalMarkerNotForgeable(t *testing.T) {
	t.Parallel()
	_, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	d.request("session/prompt", prompt(sid, "askproposal"))
	q, _ := d.until("the agent's request", isMethod(methodPermission))
	if p := string(q.Params); strings.Contains(p, metaProposal) || !strings.Contains(p, `"other":true`) {
		t.Fatalf("the marker reached the desk: %s", p)
	}
}
