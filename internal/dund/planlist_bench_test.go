package dund

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// A host as the desk reads it on a busy box (Carl 2026-12-30: an ask
// link loaded "after a very long time"): 300 sessions, 40 of them with a
// 15-step plan, and the closed asks at their cap (2000), each with its
// document. The workspaces are 12 git repos; the last odd sessions' are
// their own directories, not repos, removed after their start when gone
// (an agent's worktree, cleaned up). benchHost is the Service and the
// plan sessions' ids.
func benchHost(b *testing.B, odd int, gone bool) (*Service, []string) {
	b.Helper()
	dir := b.TempDir()
	svc, err := New(dir, &fakeSpawner{})
	if err != nil {
		b.Fatal(err)
	}
	var repos []string
	for i := 0; i < 12; i++ {
		ws := filepath.Join(b.TempDir(), "w"+strconv.Itoa(i))
		if err := os.MkdirAll(ws, 0o700); err != nil {
			b.Fatal(err)
		}
		for _, args := range [][]string{{"-c", "init.defaultBranch=main", "init", "-q"}, {"-c", "user.name=b", "-c", "user.email=b@b", "commit", "-q", "--allow-empty", "-m", "root"}} {
			if out, err := exec.Command("git", append([]string{"-C", ws}, args...)...).CombinedOutput(); err != nil {
				b.Fatalf("git %v: %v %s", args, err, out)
			}
		}
		repos = append(repos, ws)
	}
	var planned []string
	for i := 0; i < 300; i++ {
		ws := repos[i%len(repos)]
		if i >= 300-odd {
			ws = filepath.Join(b.TempDir(), "wt"+strconv.Itoa(i))
			if err := os.MkdirAll(ws, 0o700); err != nil {
				b.Fatal(err)
			}
		}
		id, err := svc.Create(alice, ws, nil, "")
		if err != nil {
			b.Fatal(err)
		}
		if i < 40 {
			writeBenchPlan(b, ws, id)
			planned = append(planned, id)
		}
		if gone && i >= 300-odd {
			if err := os.RemoveAll(ws); err != nil {
				b.Fatal(err)
			}
		}
	}
	svc.Close()
	doc := strings.Repeat("A line of the proposal's document, as the person read it.\n", 30)
	var closed []plansvc.Rec
	for i := 0; i < 2000; i++ {
		closed = append(closed, plansvc.Rec{Owner: alice, StepAsk: proto.StepAsk{ID: "pa" + strconv.Itoa(i+1), Session: planned[i%len(planned)],
			Step: strconv.Itoa(i%15 + 1), StepTitle: "step", Goal: "launch", Kind: proto.AskApprove, Question: "Send it?", DocText: doc,
			At: "2026-12-30T10:00:00Z", Status: proto.AskAnswered, Answer: &proto.AskAnswer{At: "2026-12-30T10:01:00Z", Words: "you approved it"}}})
	}
	bs, _ := json.Marshal(map[string]any{"next": 2001, "asks": []any{}, "closed": closed})
	if err := os.WriteFile(filepath.Join(dir, plansvc.AsksState), bs, 0o600); err != nil {
		b.Fatal(err)
	}
	svc, err = New(dir, &fakeSpawner{})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(svc.Close)
	return svc, planned
}

func writeBenchPlan(b *testing.B, ws, id string) {
	f := harness.PlanFile(harness.SessionFile(ws, id))
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		b.Fatal(err)
	}
	var nodes []any
	for s := 1; s <= 15; s++ {
		nodes = append(nodes, map[string]any{"id": strconv.Itoa(s), "title": fmt.Sprintf("Step %d", s), "status": "done", "done_when": "`true`",
			"details": strings.Repeat("what the step does. ", 20), "account": "done so"})
	}
	bs, _ := json.Marshal(map[string]any{"graph": map[string]any{"goal": "launch the beta", "nodes": nodes}})
	if err := os.WriteFile(f, bs, 0o600); err != nil {
		b.Fatal(err)
	}
}

// BenchmarkPlanList times dund's listing, the dund half of GET /plans.
func BenchmarkPlanList(b *testing.B) {
	for _, c := range []struct {
		odd  int
		gone bool
	}{{0, false}, {100, true}, {100, false}} {
		b.Run(fmt.Sprintf("odd=%d,gone=%v", c.odd, c.gone), func(b *testing.B) { benchPlanList(b, c.odd, c.gone) })
	}
}

func benchPlanList(b *testing.B, odd int, gone bool) {
	svc, _ := benchHost(b, odd, gone)
	l := svc.PlanList(alice)
	if len(l.Closed) != 2000 || len(l.Plans)+len(l.Finished) != 40 {
		b.Fatalf("listing: %d plans, %d finished, %d closed", len(l.Plans), len(l.Finished), len(l.Closed))
	}
	bs, _ := json.Marshal(l)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		svc.PlanList(alice)
	}
	b.ReportMetric(float64(len(bs)), "bytes/listing")
}

// BenchmarkPlanListingCodec times the listing's trip from dund to the
// gateway: encoded by dund, decoded by the gateway (the gateway encodes
// it again for the desk, about as long). DUN_BENCH_LISTING=<file> writes
// it out, for timing the desk's parse.
func BenchmarkPlanListingCodec(b *testing.B) {
	svc, _ := benchHost(b, 0, false)
	l := svc.PlanList(alice)
	bs, _ := json.Marshal(l)
	if f := os.Getenv("DUN_BENCH_LISTING"); f != "" {
		_ = os.WriteFile(f, bs, 0o600)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out, _ := json.Marshal(l)
		var back proto.PlanListing
		if err := json.Unmarshal(out, &back); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(bs)), "bytes/listing")
}

// BenchmarkFirstLoad times dund's other answers on the desk's first load,
// on benchHost's host: the session list (the side bar), the model's
// snapshot, and Your asks.
func BenchmarkFirstLoad(b *testing.B) {
	svc, _ := benchHost(b, 100, false)
	for _, c := range []struct {
		name string
		f    func()
	}{
		{"List", func() { svc.List(alice) }},
		{"ModelSnapshot", func() { svc.ModelGet(alice, proto.ModelGet{}) }},
		{"YourAsks", func() {
			if _, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursList}); err != nil {
				b.Fatal(err)
			}
		}},
	} {
		b.Run(c.name, func(b *testing.B) {
			c.f() // the first answer may build what the next ones reuse: timed apart
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				c.f()
			}
		})
	}
}
