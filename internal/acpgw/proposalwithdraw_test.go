package acpgw

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// The person withdraws a pending proposal from the desk (POST
// /plans/withdraw, docs/decisions.md "Correcting a proposal"): a reason
// is needed; its step is dropped "withdrawn: <reason>", /plans no longer
// lists it (its plan is listed finished), proposal_status says withdrawn, and the session's desks are
// told the edit (live, not logged).
func TestProposals_PersonWithdraws(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	url, auth := sysServer(t, d, sid)
	tool := func(name string, args map[string]any) string {
		t.Helper()
		_, body, err := mcpCall(url, auth, "tools/call", map[string]any{"name": name, "arguments": args})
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
		if json.Unmarshal(body, &r) != nil || len(r.Result.Content) == 0 {
			t.Fatalf("%s: %s", name, body)
		}
		return r.Result.Content[0].Text
	}
	out := tool("propose", map[string]any{"artifacts": []any{map[string]any{"text": "Friday.", "name": "reply"}}, "use": "reply to Dana in #eng", "why": "she asked", "tldr": "a reply", "risks": "none"})
	var p proto.Proposed
	if json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &p) != nil || p.ID == "" {
		t.Fatalf("propose: %s", out)
	}
	if c, _ := call(t, hs, "POST", "/plans/withdraw", map[string]any{"id": p.ID, "reason": ""}); c != http.StatusBadRequest {
		t.Fatalf("no reason: %d", c)
	}
	if c, out := call(t, hs, "POST", "/plans/withdraw", map[string]any{"id": p.ID, "reason": "Dana answered it herself"}); c != 200 || !strings.Contains(out["sent"].(string), "withdrew") {
		t.Fatalf("withdraw: %d %v", c, out)
	}
	note, _ := d.until("the edit's note", isMethod(noteProposalEdit))
	var n struct {
		SessionID string             `json:"sessionId"`
		Edit      proto.ProposalEdit `json:"edit"`
	}
	if json.Unmarshal(note.Params, &n) != nil || n.SessionID != sid || n.Edit.Kind != proto.EditWithdrawn || n.Edit.By != "person" {
		t.Fatalf("the desk's note: %s", note.Params)
	}
	plan := "fake:" + sid
	testwait.Until(t, "the step dropped as withdrawn", 0, func() bool {
		dd, _ := s.tasks.store.Load(context.Background(), plan)
		x := dd.Graph.Get(p.Step)
		return x != nil && x.Status == taskgraph.Dropped && strings.HasPrefix(x.Why, plansvc.WithdrawnPrefix+"Dana answered it herself")
	})
	_, l := call(t, hs, "GET", "/plans", nil)
	if as, _ := l["asks"].([]any); len(as) != 0 {
		t.Fatalf("/plans still lists it: %v", l["asks"])
	}
	// Its plan, every step closed, is listed apart as finished, its step
	// dropped: the desk keeps the ask's checklist; nothing counts it open.
	if ps, _ := l["plans"].([]any); len(ps) != 0 {
		t.Fatalf("a finished plan listed open: %v", ps)
	}
	fin, _ := l["finished"].([]any)
	if len(fin) != 1 {
		t.Fatalf("finished: %v", l["finished"])
	}
	fp := fin[0].(map[string]any)
	steps, _ := fp["steps"].([]any)
	if fp["finished"] != true || len(steps) != 1 || steps[0].(map[string]any)["status"] != "dropped" {
		t.Fatalf("the finished plan: %v", fp)
	}
	if out := tool("proposal_status", map[string]any{"id": p.ID}); !strings.Contains(out, "withdrawn") {
		t.Fatalf("status: %s", out)
	}
	if c, _ := call(t, hs, "POST", "/plans/withdraw", map[string]any{"id": p.ID, "reason": "again"}); c != http.StatusNotFound && c != http.StatusServiceUnavailable {
		t.Fatalf("withdrawn twice: %d", c)
	}

	// The mutation withdrawPlan: the same withdrawal of another proposal
	// (apiops.go); no reason refused, as the route does.
	out = tool("propose", map[string]any{"artifacts": []any{map[string]any{"text": "Monday.", "name": "reply"}}, "use": "reply to Dana in #eng", "why": "she asked again", "tldr": "a reply", "risks": "none"})
	var p2 proto.Proposed
	if json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &p2) != nil || p2.ID == "" {
		t.Fatalf("propose: %s", out)
	}
	withdraw := `mutation($b: dun_ProposalWithdrawInput!) { dun { v1 { withdrawPlan(body: $b) { sent } } } }`
	if _, _, code := op(t, hs, withdraw, map[string]any{"b": map[string]any{"id": p2.ID, "reason": ""}}, "withdrawPlan"); code != http.StatusBadRequest {
		t.Fatalf("the mutation with no reason: %d", code)
	}
	if v := mustFields(t, hs, withdraw, map[string]any{"b": map[string]any{"id": p2.ID, "reason": "she did it"}})["withdrawPlan"]; !strings.Contains(string(v), "withdrew") {
		t.Fatalf("withdrawPlan: %s", v)
	}
	note, _ = d.until("the edit's note", isMethod(noteProposalEdit))
	if json.Unmarshal(note.Params, &n) != nil || n.Edit.Kind != proto.EditWithdrawn || n.Edit.By != "person" {
		t.Fatalf("the desk's note after the mutation: %s", note.Params)
	}
	testwait.Until(t, "the second step dropped as withdrawn", 0, func() bool {
		dd, _ := s.tasks.store.Load(context.Background(), plan)
		x := dd.Graph.Get(p2.Step)
		return x != nil && x.Status == taskgraph.Dropped && strings.HasPrefix(x.Why, plansvc.WithdrawnPrefix+"she did it")
	})
}
