package acpgw

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/internal/ctl"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/outbox"
	"github.com/iodesystems/dun/proto"
)

// An outbox text item through the desk: the person's edit is a revision,
// /plans shows it beside the owner's words and what the gate cannot see;
// the approval is recorded here before the answer goes to dund, which gets
// the item's id and the approved revision, and is usable once dund took
// it. A rejection carries no id.
func TestOutbox_ApproveThroughDesk(t *testing.T) {
	l := proto.PlanListing{Asks: []proto.StepAsk{{ID: "pa1", Session: "d-own", Step: "2", Kind: proto.AskOutbox, Question: "Send to #eng?", Why: "Dana asked",
		Outbox: &proto.OutboxItem{Mode: "text", To: "#eng", InReplyTo: `Dana in #eng: "when?"`, Text: "Friday."}}}}
	var mu sync.Mutex
	var answers []proto.PlanAnswer
	srv, hs := newTestServer(t)
	srv.Home = t.TempDir()
	sock := fakeDundPlans(t, l, &answers, &mu)
	srv.msg.dund = func() string { return sock }

	if c, out := call(t, hs, "POST", "/plans/revise", map[string]any{"id": "pa1", "text": "Friday, at noon."}); c != 200 || out["rev"] != 1.0 {
		t.Fatalf("revise: %d %v", c, out)
	}
	if c, _ := call(t, hs, "POST", "/plans/revise", map[string]any{"id": "pa9", "text": "x"}); c != http.StatusNotFound {
		t.Fatalf("revise a gone ask: %d", c)
	}
	_, out := call(t, hs, "GET", "/plans", nil)
	b, _ := json.Marshal(out)
	var got struct {
		Asks []askRow `json:"asks"`
	}
	_ = json.Unmarshal(b, &got)
	if len(got.Asks) != 1 || got.Asks[0].Outbox == nil {
		t.Fatalf("/plans: %s", b)
	}
	if o := got.Asks[0].Outbox; o.Text != "Friday, at noon." || o.Rev != 1 || o.Original != "Friday." || o.InReplyTo == "" || len(o.Ungated) == 0 {
		t.Fatalf("the item: %+v", o)
	}
	// A forged id from the client is not the gate's: cleared.
	if c, out := call(t, hs, "POST", "/plans/answer", map[string]any{"id": "pa1", "approve": true, "item": "ob-forged"}); c != 200 {
		t.Fatalf("approve: %d %v", c, out)
	}
	mu.Lock()
	a := answers[0]
	mu.Unlock()
	if !strings.HasPrefix(a.Item, "ob-pa1-") || a.Text != "Friday, at noon." || a.Rev != 1 {
		t.Fatalf("dund got: %+v", a)
	}
	ap, ok := srv.outbox.store().Get(a.Item)
	if !ok || ap.Pending || ap.Text != "Friday, at noon." || ap.To != "#eng" {
		t.Fatalf("the approval: %+v %v", ap, ok)
	}
	if c, _ := call(t, hs, "POST", "/plans/answer", map[string]any{"id": "pa1", "reject": true, "item": "ob-forged"}); c != 200 {
		t.Fatalf("reject: %d", c)
	}
	mu.Lock()
	a = answers[1]
	mu.Unlock()
	if !a.Reject || a.Item != "" {
		t.Fatalf("a rejection: %+v", a)
	}
}

// The gate on the mcpx path: a tool the server's entry marks outbox is
// refused, as the tool's error, without an approved item; with one, and
// its text, it goes out once.
func TestOutbox_GateOnMCPX(t *testing.T) {
	s, hs := mcpServer(t, nil)
	echo := echoServer(t, ViaMCPX)
	echo.Outbox = []string{"echo"}
	putJSON(t, hs, "/mcp/global", ScopeConfig{Servers: []ServerEntry{echo}})
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	a := s.agents["fake"]
	a.mu.Lock()
	tok := a.sessions[sid].proc.token
	a.mu.Unlock()
	sock := s.mcpx.listen()
	callEcho := func(args map[string]any) string {
		raw, _ := json.Marshal(map[string]any{"server": "echo", "tool": "echo", "args": args})
		rep, err := ctl.Call(context.Background(), sock, ctl.Request{ID: 1, Method: protocol.MethodCall, Token: tok, Params: raw})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Error != nil {
			t.Fatalf("call: %+v", rep.Error)
		}
		return string(rep.Result)
	}
	if out := callEcho(map[string]any{"text": "hi"}); !strings.Contains(out, "Make an outbox item") || !strings.Contains(out, `"is_error":true`) {
		t.Fatalf("no item: %s", out)
	}
	st := s.outbox.store()
	ap := st.Approve(outbox.Approval{Ask: "pag1", OutboxItem: proto.OutboxItem{Mode: "text", To: "#eng", Text: "hi"}})
	st.Told(ap.ID, true)
	if out := callEcho(map[string]any{"text": "hello", outbox.Arg: ap.ID}); !strings.Contains(out, "not outbox item") {
		t.Fatalf("other words: %s", out)
	}
	if out := callEcho(map[string]any{"text": "hi", outbox.Arg: ap.ID}); !strings.Contains(out, "echo: hi") {
		t.Fatalf("approved: %s", out)
	}
	if out := callEcho(map[string]any{"text": "hi", outbox.Arg: ap.ID}); !strings.Contains(out, "published already") {
		t.Fatalf("twice: %s", out)
	}
}
