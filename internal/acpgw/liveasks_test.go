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
}
