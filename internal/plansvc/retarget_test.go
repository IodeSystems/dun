package plansvc

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

const retargetPlan = `# Plan: land the fix

## 1 [!] PR 212 merged
blocked by: review · reason: in review
track: PR 212
watch: gh pr view 212 --json state · every: 10m
done when: the fix is on main
`

// A save that changes a step's watch command is kept beside the plan,
// with the time (the host's clock) and the body's note; a save that
// changes nothing else, and the same change seen again after a restart,
// add nothing; a command first seen adds nothing.
func TestLive_RecordsARetarget(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	f := newLiveFix(t, retargetPlan)
	f.l.H.Now = func() time.Time { return at }
	f.l.Load("p")
	if rs := Retargets(f.dir, "1"); rs != nil {
		t.Fatalf("a first watch recorded %+v", rs)
	}
	moved := strings.Replace(retargetPlan, "gh pr view 212", "gh pr view 230", 1) + "\nPR 212 was split; 230 carries the same fix.\n"
	f.setText(moved)
	f.l.Sync("p")
	f.l.Sync("p") // nothing changed
	rs := Retargets(f.dir, "1")
	want := proto.Retarget{From: "gh pr view 212 --json state", To: "gh pr view 230 --json state", At: "2026-12-17T09:30:00Z",
		Note: "PR 212 was split; 230 carries the same fix."}
	if len(rs) != 1 || rs[0] != want {
		t.Fatalf("history %+v, want [%+v]", rs, want)
	}

	// A restart: the item is new to a Live, and its last good run kept the
	// old command; the same change is not kept twice, a new one is.
	f.l.Close() // its runs keep state too
	writeState(f.dir, "step-1", liveState{Command: "gh pr view 212 --json state"})
	g := newLiveFix(t, moved)
	g.l.H.Dir = func(string) string { return f.dir }
	g.l.H.Now = func() time.Time { return at.Add(time.Hour) }
	g.l.Load("p")
	if rs := Retargets(f.dir, "1"); len(rs) != 1 {
		t.Fatalf("a restart kept it again: %+v", rs)
	}
	g.l.Close()
	writeState(f.dir, "step-1", liveState{Command: "gh pr view 199 --json state"})
	h := newLiveFix(t, moved)
	h.l.H.Dir = func(string) string { return f.dir }
	h.l.H.Now = func() time.Time { return at.Add(2 * time.Hour) }
	h.l.Load("p")
	rs = Retargets(f.dir, "1")
	if len(rs) != 2 || rs[1].From != "gh pr view 199 --json state" || rs[1].At != "2026-12-17T11:30:00Z" {
		t.Fatalf("a change while down: %+v", rs)
	}
	if l := LatestRetarget(f.dir, "1"); l == nil || *l != rs[1] {
		t.Errorf("latest %+v", l)
	}
}

// The history keeps the last RetargetKeep changes.
func TestRecordRetarget_KeepsTheLast(t *testing.T) {
	dir := t.TempDir()
	for i := range RetargetKeep + 3 {
		recordRetarget(dir, "2", proto.Retarget{From: "c" + string(rune('a'+i)), To: "c" + string(rune('b'+i))})
	}
	rs := Retargets(dir, "2")
	if len(rs) != RetargetKeep || rs[0].From != "cd" || rs[len(rs)-1].To != "c"+string(rune('b'+RetargetKeep+2)) {
		t.Errorf("kept %+v", rs)
	}
}

type fixedListing struct{ plans []ListedPlan }

func (f fixedListing) ListedPlans() []ListedPlan { return f.plans }
func (fixedListing) ListedAsks() []proto.StepAsk { return nil }
func (fixedListing) ScheduledIdle(string) bool   { return false }

func graphOf(t *testing.T, text string) taskgraph.Graph {
	t.Helper()
	g, _, probs := planfile.ParsePreamble(text)
	if len(probs) > 0 {
		t.Fatalf("plan: %v", planfile.Problems(probs))
	}
	return *g
}

// The listing carries a step's watch and, when that watch is the one a
// kept retarget made, the retarget; one the plan has since moved off is
// not shown.
func TestListing_Retargeted(t *testing.T) {
	dir := t.TempDir()
	text := strings.Replace(retargetPlan, "gh pr view 212", "gh pr view 230", 1)
	recordRetarget(dir, "1", proto.Retarget{From: "gh pr view 212 --json state", To: "gh pr view 230 --json state", At: "2026-12-17T09:30:00Z"})
	l := Listing(fixedListing{[]ListedPlan{{Session: "s1", Graph: graphOf(t, text), Dir: dir}}})
	tr := l.Plans[0].Tracked
	if len(tr) != 1 || tr[0].Watch != "gh pr view 230 --json state" || tr[0].Retargeted == nil || tr[0].Retargeted.From != "gh pr view 212 --json state" {
		t.Fatalf("tracked %+v", tr)
	}
	md := OverviewMarkdown(l)
	if !strings.Contains(md, "retargeted from `gh pr view 212 --json state` 2026-12-17T09:30:00Z") {
		t.Errorf("overview.md:\n%s", md)
	}
	l = Listing(fixedListing{[]ListedPlan{{Session: "s1", Graph: graphOf(t, retargetPlan), Dir: dir}}})
	if r := l.Plans[0].Tracked[0].Retargeted; r != nil {
		t.Errorf("a watch moved back shows %+v", r)
	}
}

const delegatingPlan = `# Plan: release

## 1 [ ] PR 212 merged
delegate: owner-3
track: PR 212
done when: the fix is on main

## 2 [ ] tag it
needs: 1
done when: tagged
`

const ownerPlan = `# Plan: PR 212 merged

## 1 [ ] Fix landed via PR 230
needs: 2
done when: the fix is on main

## 2 [!] PR 230 merged
blocked by: review · reason: in review
watch: gh pr view 230 --json state · every: 10m
done when: merged
`

// A delegated step's row follows its owner: the owner renamed its root,
// so the row has the root's title and was the title it was tracked by,
// and the owner's watch (its first open step's: the root has none) with
// its retarget. NestTracked twice (dund's listing, the gateway's merge)
// is once.
func TestNestTracked_DelegatedFollowsTheOwner(t *testing.T) {
	dir := t.TempDir()
	recordRetarget(dir, "2", proto.Retarget{From: "gh pr view 212 --json state", To: "gh pr view 230 --json state", At: "2026-12-17T09:30:00Z"})
	l := Listing(fixedListing{[]ListedPlan{
		{Session: "parent", Graph: graphOf(t, delegatingPlan)},
		{Session: "owner-3", Graph: graphOf(t, ownerPlan), Dir: dir, Owner: true, SpawnedBy: "parent"},
	}})
	NestTracked(l.Plans)
	var got proto.TrackedStep
	for _, p := range l.Plans {
		if p.Session == "parent" {
			got = p.Tracked[0]
		}
	}
	if got.Title != "Fix landed via PR 230" || got.Was != "PR 212" || got.Watch != "gh pr view 230 --json state" ||
		got.Retargeted == nil || got.Retargeted.From != "gh pr view 212 --json state" {
		b, _ := json.Marshal(got)
		t.Fatalf("the delegated row: %s", b)
	}
	if md := OverviewMarkdown(l); !strings.Contains(md, "- Fix landed via PR 230 (step 1, todo) · was PR 212") {
		t.Errorf("overview.md:\n%s", md)
	}

	// The owner's root still has the step's title: nothing renamed.
	same := strings.Replace(ownerPlan, "Fix landed via PR 230", "PR 212 merged", 1)
	l = Listing(fixedListing{[]ListedPlan{
		{Session: "parent", Graph: graphOf(t, delegatingPlan)},
		{Session: "owner-3", Graph: graphOf(t, same), Owner: true, SpawnedBy: "parent"},
	}})
	for _, p := range l.Plans {
		if p.Session == "parent" && (p.Tracked[0].Title != "PR 212" || p.Tracked[0].Was != "") {
			t.Errorf("not renamed: %+v", p.Tracked[0])
		}
	}
}
