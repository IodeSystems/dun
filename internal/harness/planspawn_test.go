package harness

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/isoprofile"
	"github.com/iodesystems/dun/internal/testwait"
)

// ownerLink is a PeerLink that starts plan owners (cmd/dun's peerLink).
type ownerLink struct {
	fakePeers
	mu      sync.Mutex
	spawns  []PlanSpawnRequest
	reports []string
}

func (l *ownerLink) SpawnOwner(_ context.Context, req PlanSpawnRequest) (PlanSpawned, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.spawns = append(l.spawns, req)
	return PlanSpawned{ID: "20261216-120000", Name: "site:120000"}, nil
}

func (l *ownerLink) ReportOwner(_ context.Context, text string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reports = append(l.reports, text)
	return "dun:110000", nil
}

func (l *ownerLink) got() ([]PlanSpawnRequest, []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.spawns), slices.Clone(l.reports)
}

const spawnPlan = `# Plan: ship the site

## 1 [ ] Build it
done when: ` + "`true`" + `

## 2 [ ] Publish it
needs: 1
done when: ` + "`true`" + `
`

// dunctl plan spawn: the plan is checked here, the owner runs in this
// session's folder at this session's isolation profile (or a stricter one,
// never a looser one), under /until plan, and agents.owners is the cap
// dund holds it to. The person's /plan spawn says so (Person).
func TestPlanSpawn_ChecksAndNarrowsOnly(t *testing.T) {
	balanced, err := isoprofile.Lookup("balanced")
	if err != nil {
		t.Fatal(err)
	}
	link := &ownerLink{}
	h, ws := harness(t, func(c *Config) { c.Peers = link; c.BoxProfile = balanced })
	tok := h.control.token

	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": "# Plan: x\n\n## 1 [ ] no check\n"}); !strings.Contains(msg, "nothing spawned") {
		t.Fatalf("a bad plan: %q", msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "profile": "open"}); !strings.Contains(msg, "only narrows") {
		t.Fatalf("a looser profile: %q", msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "folder": "nope"}); !strings.Contains(msg, "not a directory") {
		t.Fatalf("a missing folder: %q", msg)
	}
	if spawns, _ := link.got(); len(spawns) != 0 {
		t.Fatalf("refused spawns reached dund: %+v", spawns)
	}

	out, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan})
	if msg != "" || !strings.Contains(out, "site:120000") || !strings.Contains(out, "balanced") {
		t.Fatalf("spawn: %q %q", out, msg)
	}
	sub := filepath.Join(ws, "site")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, tok, "plan.spawn", map[string]any{"text": spawnPlan, "folder": "site", "profile": "secure", "model": "m2"}); msg != "" {
		t.Fatal(msg)
	}
	spawns, _ := link.got()
	if len(spawns) != 2 {
		t.Fatalf("spawns: %+v", spawns)
	}
	first, second := spawns[0], spawns[1]
	if first.Folder != ws || first.Person || first.Max != defaultOwnersMax || first.Until != "plan turns 20" ||
		!slices.Equal(first.Args, []string{"--profile", isoprofile.Ref(balanced)}) || first.Text != spawnPlan {
		t.Fatalf("first: %+v", first)
	}
	if second.Folder != sub || !slices.Contains(second.Args, "m2") || !strings.HasPrefix(second.Args[len(second.Args)-1], "secure@") {
		t.Fatalf("second: %+v", second)
	}

	// The person's /plan spawn, a path in the workspace.
	if err := os.WriteFile(filepath.Join(ws, "p.md"), []byte(spawnPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := h.PlanSpawnCmd(context.Background(), " p.md --folder=site"); err != nil || !strings.Contains(out, "tells you") {
		t.Fatalf("/plan spawn: %q %v", out, err)
	}
	if _, err := h.PlanSpawnCmd(context.Background(), "--folder site"); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("no plan: %v", err)
	}
	spawns, _ = link.got()
	if last := spawns[len(spawns)-1]; !last.Person || last.Folder != sub {
		t.Fatalf("the person's: %+v", last)
	}
}

// No dund, no spawn.
func TestPlanSpawn_NeedsDund(t *testing.T) {
	h, _ := harness(t)
	if _, msg := ctlCall(t, h, h.control.token, "plan.spawn", map[string]any{"text": spawnPlan}); !strings.Contains(msg, "needs dund") {
		t.Fatalf("%q", msg)
	}
}

// An owner tells its originator, once each: a step blocked on someone (not
// one waiting on another step), then the plan done. A session that was not
// spawned says nothing.
func TestPlanOwner_ReportsBlockedAndDone(t *testing.T) {
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	tok := h.control.token
	if _, err := h.PlanImport(spawnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if _, msg := ctlCall(t, h, tok, "plan.block", map[string]any{"id": "1", "reason": "waits on 2's stub", "blocked_by": "step 2"}); msg != "" {
		t.Fatal(msg)
	}
	if _, reports := link.got(); len(reports) != 0 {
		t.Fatalf("not an owner, yet: %q", reports)
	}

	if err := h.SetPlanOwner("20261216-110000", "dun:110000"); err != nil {
		t.Fatal(err)
	}
	if by, name := h.PlanOwnerOf(); by != "20261216-110000" || name != "dun:110000" {
		t.Fatalf("owner of: %q %q", by, name)
	}
	if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.block", map[string]any{"id": "1", "reason": "needs the DNS key", "blocked_by": "you", "ready_when": "the key is in .env"}); msg != "" {
		t.Fatal(msg)
	}
	testwait.Until(t, "the blocked word", 5*time.Second, func() bool { _, r := link.got(); return len(r) == 1 })
	_, reports := link.got()
	if !strings.Contains(reports[0], "step 1 is blocked on the person: Build it — needs the DNS key (ready when: the key is in .env)") ||
		!strings.Contains(reports[0], "ship the site · 0 of 2 steps closed") {
		t.Fatalf("blocked: %q", reports[0])
	}
	// Another change with the step still blocked: not said again.
	if _, msg := ctlCall(t, h, tok, "plan.drop", map[string]any{"id": "2", "reason": "published by hand"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.start", map[string]any{"id": "1"}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := ctlCall(t, h, tok, "plan.close", map[string]any{"id": "1", "account": "built"}); msg != "" {
		t.Fatal(msg)
	}
	testwait.Until(t, "the done word", 5*time.Second, func() bool { _, r := link.got(); return len(r) == 2 })
	_, reports = link.got()
	if reports[1] != "[plan] done: ship the site · 2 of 2 steps closed" {
		t.Fatalf("done: %q", reports[1])
	}
	// Kept beside the session: a resumed engine does not say it again.
	b, err := os.ReadFile(planOwnerFile(h.cfg.SessionFile))
	if err != nil || !strings.Contains(string(b), `"done:`) {
		t.Fatalf("sidecar: %s %v", b, err)
	}
	h.PlanOwnerStopped("plan drained (until step 3 of 20)")
	testwait.Never(t, "a stop word after done", 200*time.Millisecond, func() bool { _, r := link.got(); return len(r) > 2 })
}

// A run that stops short (a stall, the turn cap) is said; an interrupt,
// the person's own, is not.
func TestPlanOwner_StoppedShort(t *testing.T) {
	link := &ownerLink{}
	h, _ := harness(t, func(c *Config) { c.Peers = link; c.NoPlanAdvance = true })
	if _, err := h.PlanImport(spawnPlan, "", false); err != nil {
		t.Fatal(err)
	}
	if err := h.SetPlanOwner("you", ""); err != nil {
		t.Fatal(err)
	}
	h.PlanOwnerStopped("interrupted (after until step 2 of 20)")
	h.PlanOwnerStopped("no progress in 2 turns (until step 4 of 20)")
	testwait.Until(t, "the stop word", 5*time.Second, func() bool { _, r := link.got(); return len(r) == 1 })
	_, reports := link.got()
	if reports[0] != "[plan] my run stopped before the plan was done: no progress in 2 turns (until step 4 of 20) · ship the site · 0 of 2 steps closed" {
		t.Fatalf("%q", reports[0])
	}
}
