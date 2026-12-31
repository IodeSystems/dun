package acpgw

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// /asks/yours lists dund's items with how the desk opens each one's
// session, and passes the person's operations on: a gone item is a 404.
// With no dund the gateway is in setup mode (setup.go), which answers
// first: the route is refused, list and operation alike. (Before setup
// mode a gateway with no dund served the route with an empty list; the
// handler's own guard, for a dund that goes between the gate and it, still
// refuses an operation, and a gateway that does not require dund shows it.)
func TestYourAsksRoutes(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var answers []proto.PlanAnswer
	srv, hs := newTestServer(t)
	srv.msg.dund = func() string { return "" }
	if c, _ := call(t, hs, "POST", "/asks/yours", map[string]any{"op": "accept", "item": "ya1"}); c != 503 {
		t.Fatalf("no dund, an operation: %d", c)
	}
	srv.requireDund()
	for _, m := range []string{"GET", "POST"} {
		if c, out := call(t, hs, m, "/asks/yours", map[string]any{"op": "accept", "item": "ya1"}); c != 503 || !strings.Contains(fmt.Sprint(out["text"]), "setup mode") {
			t.Fatalf("no dund, setup mode, %s: %d %v", m, c, out)
		}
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
