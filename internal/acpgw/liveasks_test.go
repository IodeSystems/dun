package acpgw

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A permission the agent holds open is an ask in /plans, of its session:
// answered there (the Asks, the phone), it is the request's answer and is
// withdrawn from the chat's desk; answered once, it is gone.
func TestLiveAsk_ListedAndAnsweredFromTheList(t *testing.T) {
	_, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	d.request("session/prompt", prompt(sid, "askedit /tmp/x.txt"))
	q, _ := d.until("the question", isMethod("session/request_permission"))

	list := func() []askRow {
		c, out := call(t, hs, "GET", "/plans", nil)
		b, _ := json.Marshal(out)
		var got struct {
			Asks []askRow `json:"asks"`
		}
		if c != 200 || json.Unmarshal(b, &got) != nil {
			t.Fatalf("/plans: %d %s", c, b)
		}
		return got.Asks
	}
	asks := list()
	if len(asks) != 1 || !isLive(asks[0].ID) || asks[0].Kind != proto.AskApprove || asks[0].SessionID != sid || asks[0].Agent != "fake" ||
		asks[0].Live == nil || asks[0].Live.Method != methodPermission || asks[0].At == "" {
		t.Fatalf("the live ask: %+v", asks)
	}
	id := asks[0].ID
	if c, out := call(t, hs, "POST", "/plans/answer", map[string]any{"id": id, "reject": true}); c != 200 || out["sent"] != "you chose Reject" {
		t.Fatalf("answer: %d %v", c, out)
	}
	d.until("the chat's copy withdrawn", isFormFor(q.ID))
	c, _ := d.until("the agent's answer", isMethod("session/update"))
	if got := chunkText(c); got != "agent_message_chunk:answer:no" {
		t.Fatalf("the agent got: %s", got)
	}
	if asks := list(); len(asks) != 0 {
		t.Fatalf("after the answer: %+v", asks)
	}
	if c, _ := call(t, hs, "POST", "/plans/answer", map[string]any{"id": id, "approve": true}); c != http.StatusNotFound {
		t.Fatalf("answered twice: %d", c)
	}
	if _, _, code := op(t, hs, `mutation($b: dun_PlanAnswerInput!) { dun { v1 { answerPlan(body: $b) { sent } } } }`, map[string]any{"b": map[string]any{"id": id, "approve": true}}, "answerPlan"); code != http.StatusNotFound {
		t.Fatalf("the mutation, answered twice: %d", code)
	}
}

// dun's question as a form carries its briefing and owner in _meta.dun
// (internal/acp askMeta): the live ask row has them for the queue.
func TestLiveAsk_FormBrief(t *testing.T) {
	params := json.RawMessage(`{"sessionId":"s","message":"Which db?","_meta":{"dun":{"question":"Which db?",` +
		`"brief":{"tldr":"the cache needs a store","options":[{"label":"SQLite","pros":"one file","cons":"one writer","risks":"none"}],"recommend":"SQLite","why":"one writer","files":["store.go"]},` +
		`"owner":{"session":"o1","plan":"/p/plan.md","step":"1","parent":"m1","parent_step":"4"}}}}`)
	b, o := elicitBrief(params)
	if b == nil || b.TLDR != "the cache needs a store" || len(b.Options) != 1 || b.Options[0].Cons != "one writer" || b.Files[0] != "store.go" {
		t.Fatalf("brief %+v", b)
	}
	if o == nil || o.Session != "o1" || o.Parent != "m1" || o.ParentStep != "4" || o.Plan != "/p/plan.md" {
		t.Fatalf("owner %+v", o)
	}
	if b, o := elicitBrief(json.RawMessage(`{"message":"q"}`)); b != nil || o != nil {
		t.Fatalf("none: %+v %+v", b, o)
	}
}

// The mutation answerPlan takes result as a JSON value (not
// json.RawMessage: apiguard_test.go), and the agent gets it as the
// route's result would reach it.
func TestLiveAsk_AnswerPlanResult(t *testing.T) {
	_, hs := newTestServer(t)
	d := dial(t, hs)
	d.init()
	sid := d.newSession()
	d.request("session/prompt", prompt(sid, "askedit /tmp/x.txt"))
	q, _ := d.until("the question", isMethod("session/request_permission"))
	c, out := call(t, hs, "GET", "/plans", nil)
	b, _ := json.Marshal(out)
	var got struct {
		Asks []askRow `json:"asks"`
	}
	if c != 200 || json.Unmarshal(b, &got) != nil || len(got.Asks) != 1 {
		t.Fatalf("/plans: %d %s", c, b)
	}
	res := map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "allow"}}
	v := mustOp(t, hs, `mutation($b: dun_PlanAnswerInput!) { dun { v1 { answerPlan(body: $b) { sent } } } }`,
		map[string]any{"b": map[string]any{"id": got.Asks[0].ID, "result": res}}, "answerPlan")
	if string(v) != `{"sent":"answered"}` {
		t.Fatalf("answerPlan: %s", v)
	}
	d.until("the chat's copy withdrawn", isFormFor(q.ID))
	u, _ := d.until("the agent's answer", isMethod("session/update"))
	if got := chunkText(u); got != "agent_message_chunk:answer:allow" {
		t.Fatalf("the agent got: %s", got)
	}
}
