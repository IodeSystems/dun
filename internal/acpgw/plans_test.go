package acpgw

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// fakeDundPlans serves plan_list, plan_answer and plan_fork on a unix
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
				case *proto.PlanFork:
					if p.ID != "pa1" {
						ev = proto.NewEvent(&proto.Ack{Error: "no such ask: answered, or its step moved on"})
						break
					}
					ev = proto.NewEvent(&proto.PlanForked{Session: "d-fork", Name: "hero · discuss", Workspace: "/dund/asks/pa1"})
				case *proto.PlanLive: // living_test.go
					switch {
					case p.Session != "d-own":
						ev = proto.NewEvent(&proto.Ack{Error: "no such session " + p.Session})
					case p.Op == proto.LiveFile:
						ev = proto.NewEvent(&proto.PlanLived{Data: []byte("flowchart TD\n"), Name: "plan.mmd"})
					case p.Op == proto.LiveRaw:
						ev = proto.NewEvent(&proto.Ack{Error: "the file changed since you opened it"})
					default:
						ev = proto.NewEvent(&proto.PlanLived{JSON: []byte(`{"items":[{"key":"plan.mmd","kind":"artifact","mode":"derived"}]}`)})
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
// the desk opens them; /plans/answer and /plans/fork reach dund (a gone
// ask is a 404); /plans/image serves an ask's image only from its roots.
func TestPlansRoutes(t *testing.T) {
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
			{ID: "pa1", Session: "d-own", Step: "1", Kind: proto.AskChoose, Question: "Which?", Why: "a is calmer", Picks: []string{img, outside}, Roots: []string{root},
				Rev: 2, OriginalPicks: []string{"a.png"}, Fork: "d-fork", Work: "/dund/asks/pa1"},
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
	if a.Why != "a is calmer" || a.Rev != 2 || len(a.OriginalPicks) != 1 || a.Fork == nil || a.Fork.SessionID != "d-fork" || a.Fork.Cwd != "/dund/asks/pa1" {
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

	if c, out := call(t, hs, "POST", "/plans/fork", map[string]any{"id": "pa1"}); c != 200 || out["sessionId"] != "d-fork" || out["cwd"] != "/dund/asks/pa1" {
		t.Fatalf("fork: %d %v", c, out)
	}
	if c, _ := call(t, hs, "POST", "/plans/fork", map[string]any{"id": "pa9"}); c != http.StatusNotFound {
		t.Fatalf("fork of a gone ask: %d", c)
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
