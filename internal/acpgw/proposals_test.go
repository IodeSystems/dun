package acpgw

import (
	"context"
	"encoding/json"
	"github.com/iodesystems/dun/internal/planfile"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// An ACP agent proposes through the built-in server: one id for its
// artifacts, pending at once, the proposal a step of its plan; /plans
// shows the ask with every artifact; the person's answer there (the
// desk's) approves it, and proposal_status says so from the gateway's
// record, changed for an artifact that is not the one approved.
func TestProposals_ProposeAnswerStatus(t *testing.T) {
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
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		if json.Unmarshal(body, &r) != nil || len(r.Result.Content) == 0 {
			t.Fatalf("%s: %s", name, body)
		}
		if r.Result.IsError {
			return "error: " + r.Result.Content[0].Text
		}
		return r.Result.Content[0].Text
	}
	arts := []map[string]any{{"link": "https://github.com/o/r/pull/12", "version": "3f2a9c1"}, {"text": "Friday.", "name": "reply", "mime": "text/markdown"}}
	if out := tool("propose", map[string]any{"artifacts": []any{}, "use": "u", "why": "w"}); !strings.Contains(out, "at least one artifact") {
		t.Fatalf("no artifacts: %s", out)
	}
	out := tool("propose", map[string]any{"artifacts": arts, "use": "reply to Dana in #eng", "why": "she asked", "tldr": "a reply to Dana: Friday", "risks": "none"})
	var p proto.Proposed
	if json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &p) != nil || p.ID == "" || p.Status != proto.ProposalPending || p.Step != "1" {
		t.Fatalf("propose: %s", out)
	}
	plan := "fake:" + sid
	dd, _ := s.tasks.store.Load(context.Background(), plan)
	if n := dd.Graph.Get("1"); n == nil || n.Status != taskgraph.Blocked || dd.Graph.Goal != "Proposals" {
		t.Fatalf("the plan: %+v", dd.Graph)
	}
	_, l := call(t, hs, "GET", "/plans", nil)
	b, _ := json.Marshal(l)
	var got struct {
		Asks []askRow `json:"asks"`
	}
	_ = json.Unmarshal(b, &got)
	if len(got.Asks) != 1 || len(got.Asks[0].Artifacts) != 2 || got.Asks[0].Use != "reply to Dana in #eng" ||
		got.Asks[0].Artifacts[1].Label != "reply" || got.Asks[0].Artifacts[0].Version != "3f2a9c1" {
		t.Fatalf("/plans: %s", b)
	}
	if a := got.Asks[0].Artifacts; a[0].Mime != "" || a[1].Mime != "text/markdown" {
		t.Fatalf("/plans: the text's mime: %s", b)
	}
	if br := got.Asks[0].Brief; br == nil || br.TLDR != "a reply to Dana: Friday" || br.Risks != "none" || len(br.Links) != 1 {
		t.Fatalf("the briefing: %s", b)
	}
	if out := tool("proposal_status", map[string]any{"id": p.ID}); !strings.Contains(out, `"status":"pending"`) {
		t.Fatalf("pending: %s", out)
	}
	if c, out := call(t, hs, "POST", "/plans/answer", map[string]any{"id": p.ID, "approve": true}); c != 200 {
		t.Fatalf("approve: %d %v", c, out)
	}
	testwait.Until(t, "approved", 0, func() bool {
		return strings.Contains(tool("proposal_status", map[string]any{"id": p.ID}), `"status":"approved"`)
	})
	if out := tool("proposal_status", map[string]any{"id": p.ID, "artifacts": []any{map[string]any{"text": "Thursday.", "name": "reply"}}}); !strings.Contains(out, `"status":"changed"`) {
		t.Fatalf("changed: %s", out)
	}
	testwait.Until(t, "the step closed", 0, func() bool {
		dd, _ := s.tasks.store.Load(context.Background(), plan)
		n := dd.Graph.Get("1")
		return n != nil && n.Status == taskgraph.Done
	})
	// With a plan of work, the main agent's proposal is its node all the
	// same (docs/asks.md "The main chat never blocks itself"): no refusal.
	if err := s.tasks.service(plan).Plan(plan, "").Edit(context.Background(), func(g *taskgraph.Graph) error {
		_, err := planfile.Add(g, "Draft it", "", nil, "drafted", "", "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if out := tool("propose", map[string]any{"artifacts": arts, "use": "reply", "why": "w", "tldr": "t", "risks": "none"}); !strings.Contains(out, `"status":"pending"`) ||
		!strings.Contains(out, `"step":"3"`) || strings.Contains(out, "not proposed") {
		t.Fatalf("root with a plan: %s", out)
	}
}

// The gateway's revise and withdraw take the proposal's step or its id;
// a withdrawn proposal leaves /plans' asks for its closed, with its status
// and edits (docs/decisions.md "Correcting a proposal").
func TestProposals_ReviseWithdrawByID(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	url, auth := sysServer(t, d, sid)
	tool := func(name string, args map[string]any) string {
		t.Helper()
		text, isErr := callStruct(t, url, auth, name, args)
		if isErr {
			return "error: " + text
		}
		return text
	}
	arts := []map[string]any{{"text": "Friday.", "name": "post"}}
	out := tool("propose", map[string]any{"artifacts": arts, "use": "post to #team", "why": "w", "tldr": "a post", "risks": "none"})
	var p proto.Proposed
	if json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &p) != nil || p.ID == "" {
		t.Fatalf("propose: %s", out)
	}
	arts2 := []map[string]any{{"text": "Friday: shipped the login fix.", "name": "post"}}
	if out := tool("revise", map[string]any{"id": p.ID, "artifacts": arts2, "use": "post to #team", "why": "w", "tldr": "a post", "risks": "none"}); !strings.Contains(out, "Step "+p.Step+" (proposal "+p.ID+") revised") || !strings.Contains(out, "v2") {
		t.Fatalf("revise by id: %s", out)
	}
	if out := tool("withdraw", map[string]any{"id": p.ID, "reason": " "}); !strings.HasPrefix(out, "error:") {
		t.Fatalf("withdraw with no reason: %s", out)
	}
	if out := tool("withdraw", map[string]any{"id": p.ID, "reason": "the team does not need it"}); !strings.Contains(out, "withdrawn") || strings.HasPrefix(out, "error:") {
		t.Fatalf("withdraw by id: %s", out)
	}
	plan := "fake:" + sid
	dd, _ := s.tasks.store.Load(context.Background(), plan)
	if n := dd.Graph.Get(p.Step); n == nil || n.Status != taskgraph.Dropped {
		t.Fatalf("the step: %+v", n)
	}
	_, l := call(t, hs, "GET", "/plans", nil)
	b, _ := json.Marshal(l)
	var got struct {
		Asks   []askRow `json:"asks"`
		Closed []askRow `json:"closed"`
	}
	_ = json.Unmarshal(b, &got)
	if len(got.Asks) != 0 || len(got.Closed) != 1 || got.Closed[0].ID != p.ID || got.Closed[0].Status != proto.ProposalWithdrawn ||
		got.Closed[0].Version != 2 || len(got.Closed[0].Edits) != 2 || got.Closed[0].Edits[1].Reason != "the team does not need it" {
		t.Fatalf("/plans: %s", b)
	}
}
