package acpgw

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// /asks/yours lists dund's items with how the desk opens each one's
// session, and passes the person's operations on: a gone item is a 404;
// with no dund the list is empty and an operation is refused.
func TestYourAsksRoutes(t *testing.T) {
	var mu sync.Mutex
	var answers []proto.PlanAnswer
	srv, hs := newTestServer(t)
	srv.msg.dund = func() string { return "" }
	if c, out := call(t, hs, "GET", "/asks/yours", nil); c != 200 || len(out["items"].([]any)) != 0 {
		t.Fatalf("no dund: %d %v", c, out)
	}
	if c, _ := call(t, hs, "POST", "/asks/yours", map[string]any{"op": "accept", "item": "ya1"}); c != 503 {
		t.Fatalf("no dund, an operation: %d", c)
	}
	sock := fakeDundPlans(t, proto.PlanListing{}, &answers, &mu)
	srv.msg.dund = func() string { return sock }
	for _, p := range []string{"/asks/yours"} {
		c, out := call(t, hs, "GET", p, nil)
		b, _ := json.Marshal(out)
		var got struct{ Items []yourAskRow }
		_ = json.Unmarshal(b, &got)
		if c != 200 || len(got.Items) != 1 {
			t.Fatalf("%s: %d %v", p, c, out)
		}
		it := got.Items[0]
		if it.ID != "ya1" || it.Words != "why is CI red?" || it.Owner != "" || it.Open.SessionID != "d-own" || it.Open.Cwd != "/w/site" {
			t.Fatalf("%s: %+v", p, it)
		}
	}
	c, out := call(t, hs, "POST", "/asks/yours", map[string]any{"op": "accept", "item": "ya1"})
	if c != 200 || out["items"].([]any)[0].(map[string]any)["state"] != "accept" {
		t.Fatalf("accept: %d %v", c, out)
	}
	if c, _ := call(t, hs, "POST", "/asks/yours", map[string]any{"op": "accept", "item": "ya9"}); c != 404 {
		t.Fatalf("a gone item: %d", c)
	}
	if c, _ := call(t, hs, "POST", "/asks/yours", map[string]any{"op": "list"}); c != 400 {
		t.Fatalf("list by POST: %d", c)
	}
}
