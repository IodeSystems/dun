package acpgw

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// fakeDundPlans serves plan_list and plan_answer on a unix
// socket as dund does: the listing l, an answer to ask "pa1" only (kept in
// answers), a fork of it.
func fakeDundPlans(t *testing.T, l proto.PlanListing, answers *[]proto.PlanAnswer, mu *sync.Mutex) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var cmd proto.Command
				if json.NewDecoder(bufio.NewReader(c)).Decode(&cmd) != nil {
					return
				}
				var ev proto.Event
				switch p := cmd.Payload.(type) {
				case *proto.PlanList:
					ev = proto.NewEvent(&l)
				case *proto.PlanAnswer:
					if p.ID != "pa1" {
						ev = proto.NewEvent(&proto.Ack{Error: "no such ask: answered, or its step moved on"})
						break
					}
					mu.Lock()
					*answers = append(*answers, *p)
					mu.Unlock()
					ev = proto.NewEvent(&proto.PlanAnswered{Sent: `step 1: you chose "B"`})
				case *proto.YourAsks: // yourasks_test.go
					it := proto.YourAsk{ID: "ya1", Owner: "carl", Session: "d-own", Name: "site", Workspace: "/w/site", Kind: proto.YoursQuestion,
						Words: "why is CI red?", State: proto.YoursAnswered, Resolution: "a second restart"}
					switch {
					case p.Op == proto.YoursList:
					case p.Item != "ya1":
						ev = proto.NewEvent(&proto.Ack{Error: "no such item of yours"})
					default:
						it.State = p.Op
					}
					if ev.Type == "" {
						ev = proto.NewEvent(&proto.YourAsksDone{Items: []proto.YourAsk{it}})
					}
				case *proto.PlanLive: // living_test.go
					switch {
					case p.Session != "d-own":
						ev = proto.NewEvent(&proto.Ack{Error: "no such session " + p.Session})
					case p.Op == proto.LiveFile:
						ev = proto.NewEvent(&proto.PlanLived{Data: []byte("flowchart TD\n"), Name: "plan.mmd"})
					case p.Op == proto.LiveRaw:
						ev = proto.NewEvent(&proto.Ack{Error: "the file changed since you opened it"})
					default:
						// The listing's first plan session rides along under
						// "plan", so a test can tell one host's dund from
						// another's (TestPlansRouteIsHostScopedAndRelayed);
						// an empty listing carries no field.
						out := struct {
							Items []map[string]string `json:"items"`
							Plan  string              `json:"plan,omitempty"`
						}{Items: []map[string]string{{"key": "plan.mmd", "kind": "artifact", "mode": "derived"}}}
						if len(l.Plans) > 0 {
							out.Plan = l.Plans[0].Session
						}
						b, _ := json.Marshal(out)
						ev = proto.NewEvent(&proto.PlanLived{JSON: b})
					}
				default:
					ev = proto.NewEvent(&proto.Ack{Error: cmd.Type + " needs a session"})
				}
				ev.Re = cmd.CID
				_ = json.NewEncoder(c).Encode(ev)
			}()
		}
	}()
	return sock
}

// /plans lists dund's plans and asks for the desk, its sessions named as
// the desk opens them; /plans/answer reaches dund (a gone ask is a 404),
// and there is no /plans/fork (discussing an ask is its session's chat);
// /plans/image serves an ask's image only from its roots.
func TestPlansRoutes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	img := filepath.Join(root, "a.png")
	if err := os.WriteFile(img, tinyPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "x.png")
	if err := os.WriteFile(outside, tinyPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	spent := 0.5
	l := proto.PlanListing{
		Plans: []proto.OpenPlan{{Session: "d-own", Name: "site · hero", Workspace: root, Goal: "launch", Closed: 1, Total: 3, Asks: 1,
			Queued: true, Paused: "budget", Spend: &spent, Budget: 2, SpendUnknown: true, WaitingOn: "Write the parser",
			Steps: []proto.OpenPlanStep{{ID: "1", Title: "Hero", Status: "blocked", BlockedBy: "you", Ask: proto.AskChoose, DoneWhen: "`true`", Files: []string{"a.png"},
				XNeeds: []proto.OpenPlanXNeed{{Plan: "d-parser", Step: "2", Title: "Write the parser", StepTitle: "Parse", State: "waiting"}}}}}},
		Asks: []proto.StepAsk{
			{ID: "pa1", Session: "d-own", Step: "1", Kind: proto.AskChoose, Question: "Which?", Why: "a is calmer", Picks: []string{img, outside}, Roots: []string{root}},
		},
	}
	var mu sync.Mutex
	var answers []proto.PlanAnswer
	srv, hs := newTestServer(t)
	sock := fakeDundPlans(t, l, &answers, &mu)
	srv.msg.dund = func() string { return sock }

	c, out := call(t, hs, "GET", "/plans", nil)
	if c != 200 || out["dund"] != true {
		t.Fatalf("/plans: %d %v", c, out)
	}
	b, _ := json.Marshal(out)
	var got struct {
		Plans []planRow `json:"plans"`
		Asks  []askRow  `json:"asks"`
	}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Plans) != 1 || got.Plans[0].Steps[0].DoneWhen != "`true`" || len(got.Plans[0].Steps[0].Files) != 1 {
		t.Fatalf("plans: %s", b)
	}
	// A need on another plan's step passes through, and what it waits on.
	if p := got.Plans[0]; p.WaitingOn != "Write the parser" || len(p.Steps[0].XNeeds) != 1 || p.Steps[0].XNeeds[0] != (planXNeedRow{Plan: "d-parser", Step: "2", Title: "Write the parser", StepTitle: "Parse", State: "waiting"}) {
		t.Fatalf("needs on other plans: %s", b)
	}
	// The owner's run passes through: queued, paused, the spend.
	if p := got.Plans[0]; !p.Queued || p.Paused != "budget" || p.Spend == nil || *p.Spend != 0.5 || p.Budget != 2 || !p.SpendUnknown {
		t.Fatalf("the run: %s", b)
	}
	a := got.Asks[0]
	if a.Why != "a is calmer" || a.Kind != proto.AskChoose || a.SessionID != "d-own" || a.Live != nil {
		t.Fatalf("ask: %s", b)
	}

	if c, out := call(t, hs, "POST", "/plans/answer", map[string]any{"id": "pa1", "pick": 0}); c != 200 || out["sent"] != `step 1: you chose "B"` {
		t.Fatalf("answer: %d %v", c, out)
	}
	mu.Lock()
	if len(answers) != 1 || answers[0].Pick == nil || *answers[0].Pick != 0 {
		t.Fatalf("dund got: %+v", answers)
	}
	mu.Unlock()
	if c, _ := call(t, hs, "POST", "/plans/answer", map[string]any{"id": "pa9", "note": "x"}); c != http.StatusNotFound {
		t.Fatalf("a gone ask: %d", c)
	}
	// The mutation answerPlan: the same answer reaches dund (apiops.go),
	// and a gone ask is the route's 404.
	answer := `mutation($b: dun_PlanAnswerInput!) { dun { v1 { answerPlan(body: $b) { sent } } } }`
	if v := mustFields(t, hs, answer, map[string]any{"b": map[string]any{"id": "pa1", "pick": 1}})["answerPlan"]; string(v) != `{"sent":"step 1: you chose \"B\""}` {
		t.Fatalf("answerPlan: %s", v)
	}
	mu.Lock()
	if len(answers) != 2 || answers[1].Pick == nil || *answers[1].Pick != 1 {
		t.Fatalf("dund got: %+v", answers)
	}
	mu.Unlock()
	if _, _, code := op(t, hs, answer, map[string]any{"b": map[string]any{"id": "pa9", "note": "x"}}, "answerPlan"); code != http.StatusNotFound {
		t.Fatalf("the mutation on a gone ask: %d", code)
	}

	if c, _ := call(t, hs, "POST", "/plans/fork", map[string]any{"id": "pa1"}); c == 200 {
		t.Fatal("an ask forked")
	}

	if c, _, body := getImage(t, hs.URL+"/plans/image?ask=pa1&n=0"); c != 200 || len(body) != len(tinyPNG) {
		t.Fatalf("image 0: %d", c)
	}
	if c, _, _ := getImage(t, hs.URL+"/plans/image?ask=pa1&n=1"); c == 200 {
		t.Fatal("an image outside the ask's roots was served")
	}
	if c, _, _ := getImage(t, hs.URL+"/plans/image?ask=pa1&n=5"); c == 200 {
		t.Fatal("no such image, served")
	}
}

// The plans routes are host-scoped and relayed, not merely served: this
// host's at /h/<this host>/, another host's at /h/<host>/ answered by
// THAT host's dund — its listing, its answers — the relay carrying the
// body and the query, and the absences: an unknown host 404, a request
// already relayed refused (one hop). Two gateways, each with its own fake
// dund carrying a different plan, so a crossed wire fails.
func TestPlansRouteIsHostScopedAndRelayed(t *testing.T) {
	t.Parallel()
	desk, deskHS, remoteSrv, _, _ := twoHosts(t)
	var mu sync.Mutex
	var deskAnswers, remoteAnswers []proto.PlanAnswer
	desk.msg.dund = func() string {
		return fakeDundPlans(t, proto.PlanListing{Plans: []proto.OpenPlan{{Session: "d-own", Name: "desk · hero", Workspace: "/w", Goal: "ship the desk"}}}, &deskAnswers, &mu)
	}
	remoteSrv.msg.dund = func() string {
		return fakeDundPlans(t, proto.PlanListing{Plans: []proto.OpenPlan{{Session: "r-own", Name: "remote · hero", Workspace: "/w", Goal: "ship the remote"}}}, &remoteAnswers, &mu)
	}
	plan := func(t *testing.T, path, wantHost string) planRow {
		t.Helper()
		c, out := call(t, deskHS, "GET", path, nil)
		b, _ := json.Marshal(out)
		var got struct {
			Host  string    `json:"host"`
			Dund  bool      `json:"dund"`
			Plans []planRow `json:"plans"`
		}
		if c != 200 || json.Unmarshal(b, &got) != nil || got.Host != wantHost || !got.Dund || len(got.Plans) != 1 {
			t.Fatalf("%s: %d %s", path, c, b)
		}
		return got.Plans[0]
	}
	// This host's own, bare and at /h/<this host>/: its dund's plan.
	for _, p := range []string{"/plans", "/h/desk/plans"} {
		if row := plan(t, p, "desk"); row.Session != "d-own" || row.Goal != "ship the desk" {
			t.Fatalf("%s: %+v", p, row)
		}
	}
	// Another host's: relayed there, answered by ITS dund — the remote's
	// plan, not this host's, so a crossed wire fails.
	if row := plan(t, "/h/remote/plans", "remote"); row.Session != "r-own" || row.Goal != "ship the remote" {
		t.Fatalf("/h/remote/plans: %+v", row)
	}
	// The body crosses too: the answer arrives at the remote's dund, and
	// not at this host's.
	if c, out := call(t, deskHS, "POST", "/h/remote/plans/answer", map[string]any{"id": "pa1", "choice": "A"}); c != 200 {
		t.Fatalf("the answer through the relay: %d %v", c, out)
	}
	mu.Lock()
	if len(remoteAnswers) != 1 || remoteAnswers[0].ID != "pa1" || remoteAnswers[0].Choice != "A" {
		t.Fatalf("the remote's dund got: %+v", remoteAnswers)
	}
	if len(deskAnswers) != 0 {
		t.Fatalf("this host's dund got an answer meant for the remote: %+v", deskAnswers)
	}
	mu.Unlock()
	// The mutation answerPlan through the relay: the remote's dund too.
	b, _ := json.Marshal(map[string]any{"query": `mutation($b: dun_PlanAnswerInput!) { dun { v1 { answerPlan(body: $b) { sent } } } }`,
		"variables": map[string]any{"b": map[string]any{"id": "pa1", "choice": "B"}}})
	if a := gql(t, deskHS, "/h/remote/api/graphql", string(b))[0]; len(a.Errors) > 0 {
		t.Fatalf("the mutation through the relay: %+v", a.Errors)
	}
	mu.Lock()
	if len(remoteAnswers) != 2 || remoteAnswers[1].Choice != "B" || len(deskAnswers) != 0 {
		t.Fatalf("after the mutation through the relay: remote %+v, here %+v", remoteAnswers, deskAnswers)
	}
	mu.Unlock()
	// The absences: an unknown host, and a request already relayed (one
	// hop only, hosts.go).
	if c, _, _ := get(t, deskHS, "/h/nosuchhost/plans", nil); c != http.StatusNotFound {
		t.Errorf("an unknown host: %d", c)
	}
	if c, _, _ := get(t, deskHS, "/h/desk/plans", http.Header{RelayHeader: {"somewhere"}}); c != http.StatusForbidden {
		t.Errorf("an already-relayed request: %d", c)
	}
	// The last check lives in /plans/living (living.go), host-scoped and
	// relayed the same way: each host's dund answers from its own listing
	// — the plan session it marks is which one answered.
	for _, host := range []struct{ path, want string }{{"/h/desk/", "d-own"}, {"/h/remote/", "r-own"}} {
		c, out := call(t, deskHS, "GET", host.path+"plans/living?session=d-own", nil)
		if c != 200 || out["plan"] != host.want {
			t.Errorf("%splans/living: %d %v", host.path, c, out)
		}
	}
}

// dund past dundPlansWait: GET /plans is a 503 that says so, not a
// listing without dund's asks (which the desk would read as all gone).
func TestPlans_SlowDundIsAnErrorNotAnEmptyListing(t *testing.T) {
	was := dundPlansWait
	dundPlansWait = 50 * time.Millisecond // the wait under test: dund never answers
	t.Cleanup(func() { dundPlansWait = was })
	dir, err := os.MkdirTemp("", "dund")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "dund.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var held []net.Conn // read, never answered
	var mu sync.Mutex
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			held = append(held, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			c.Close()
		}
	})
	srv, hs := newTestServer(t)
	srv.msg.dund = func() string { return sock }
	req, _ := http.NewRequest("GET", hs.URL+"/plans", nil)
	req.Header.Set("Authorization", "Bearer tok")
	resp, err := hs.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), "dund did not answer within") {
		t.Fatalf("/plans with dund slow: %d %q", resp.StatusCode, body)
	}
}

// A closed ask is listed without its document; GET /plans/ask has it,
// and an open ask, one by one.
func TestPlans_ClosedAskDocumentIsReadByItself(t *testing.T) {
	t.Parallel()
	l := proto.PlanListing{
		Plans: []proto.OpenPlan{{Session: "d-own", Name: "site", Workspace: "/w/site", Goal: "launch", Total: 1,
			Steps: []proto.OpenPlanStep{{ID: "1", Title: "Mail", Status: "blocked", BlockedBy: "you", Ask: proto.AskApprove}}}},
		Asks:   []proto.StepAsk{{ID: "pa2", Session: "d-own", Step: "1", Kind: proto.AskApprove, Question: "Send?", DocText: "Hi, the beta"}},
		Closed: []proto.StepAsk{{ID: "pa1", Session: "d-own", Step: "1", Kind: proto.AskApprove, Question: "Send?", DocText: "Hi, the alpha", Status: proto.AskAnswered}},
	}
	var mu sync.Mutex
	var answers []proto.PlanAnswer
	srv, hs := newTestServer(t)
	sock := fakeDundPlans(t, l, &answers, &mu)
	srv.msg.dund = func() string { return sock }

	_, out := call(t, hs, "GET", "/plans", nil)
	closed, _ := out["closed"].([]any)
	asks, _ := out["asks"].([]any)
	if len(closed) != 1 || closed[0].(map[string]any)["docText"] != nil || closed[0].(map[string]any)["trimmed"] != true {
		t.Fatalf("closed in the listing: %v", closed)
	}
	if len(asks) != 1 || asks[0].(map[string]any)["docText"] != "Hi, the beta" {
		t.Fatalf("an open ask keeps its document: %v", asks)
	}
	for id, doc := range map[string]string{"pa1": "Hi, the alpha", "pa2": "Hi, the beta"} {
		c, out := call(t, hs, "GET", "/plans/ask?id="+id, nil)
		a, _ := out["ask"].(map[string]any)
		if c != 200 || a["docText"] != doc || a["trimmed"] != nil {
			t.Fatalf("/plans/ask?id=%s: %d %v", id, c, out)
		}
	}
	if c, _ := call(t, hs, "GET", "/plans/ask?id=pa9", nil); c != 404 {
		t.Fatalf("/plans/ask of none: %d", c)
	}
}
