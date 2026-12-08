package harness

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

func planHarness(t *testing.T, file bool) *Harness {
	t.Helper()
	h := newNoteHarness(t)
	if file {
		h.cfg.SessionFile = filepath.Join(t.TempDir(), "s1.jsonl")
	}
	return h
}

func planCall(t *testing.T, h *Harness, name, args string) string {
	t.Helper()
	return taskgraph.New(planStore{h}, "").Dispatch(context.Background(), name, args)
}

func queuedTexts(h *Harness) []string {
	h.noteMu.Lock()
	defer h.noteMu.Unlock()
	var out []string
	for _, q := range h.queue {
		out = append(out, q.text)
	}
	return out
}

func TestPlan_PersistsBesideTheSession(t *testing.T) {
	h := planHarness(t, true)
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	// Plan mode went with the legacy profile: /plan mode says so.
	for _, cmd := range []string{"mode on", "approve"} {
		if out, err := h.PlanCmd(context.Background(), cmd); err != nil || !strings.Contains(out, "removed") {
			t.Errorf("%s: %q %v", cmd, out, err)
		}
	}
	if _, err := os.Stat(PlanFile(h.cfg.SessionFile)); err != nil {
		t.Fatalf("no sidecar: %v", err)
	}
	if !strings.HasSuffix(PlanFile("/x/s1.jsonl"), "/x/s1.plan.json") {
		t.Errorf("PlanFile: %s", PlanFile("/x/s1.jsonl"))
	}
	// A new process: the plan comes back.
	h2 := newNoteHarness(t)
	h2.cfg.SessionFile = h.cfg.SessionFile
	s := h2.Plan()
	if len(s.Rows) != 1 || s.Mode || s.Approved {
		t.Errorf("resumed: %+v", s)
	}
	// The session's file changed (a fork): its own plan, read again.
	h2.cfg.SessionFile = filepath.Join(t.TempDir(), "s2.jsonl")
	if s := h2.Plan(); len(s.Rows) != 0 || s.Mode {
		t.Errorf("another session: %+v", s)
	}
}

func TestPlan_InMemoryWithoutAFile(t *testing.T) {
	h := planHarness(t, false)
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	if len(h.Plan().Rows) != 1 {
		t.Error("plan lost")
	}
	if _, err := h.PlanCmd(context.Background(), "approve"); err != nil {
		t.Error(err)
	}
}

func TestPlan_TurnLine(t *testing.T) {
	h := planHarness(t, false)
	h.planTurnLine()
	if q := queuedTexts(h); len(q) != 0 {
		t.Errorf("a line for an empty plan: %v", q)
	}
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"b","done_when":"x","needs":["1"]}`)
	// Tool calls add nothing to the queue.
	if q := queuedTexts(h); len(q) != 0 {
		t.Errorf("a tool call queued a line: %v", q)
	}
	h.planTurnLine()
	q := queuedTexts(h)
	if len(q) != 1 || !strings.HasPrefix(q[0], "[plan] plan: 0 of 2 done") || !strings.Contains(q[0], "ready: 1 a") {
		t.Fatalf("line: %v", q)
	}
	// It is an aside: it never causes a turn.
	if h.Pending() != 0 {
		t.Error("the plan line woke the model")
	}
	// A turn begins: one line, read at the tail with the turn.
	h.queue = nil
	planCall(t, h, "plan_update", `{"id":"1","status":"doing"}`)
	planCall(t, h, "plan_close", `{"outcome":"done","id":"1","account":"ok"}`)
	planCall(t, h, "plan_update", `{"id":"2","status":"doing"}`)
	planCall(t, h, "plan_close", `{"outcome":"done","id":"2","account":"ok"}`)
	h.planTurnLine()
	if q := queuedTexts(h); len(q) != 0 {
		t.Errorf("a line with nothing open: %v", q)
	}
	// A child has none.
	setParent(h, &Harness{})
	planCall(t, h, "plan_add", `{"title":"c","done_when":"x"}`)
	h.planTurnLine()
	if q := queuedTexts(h); len(q) != 0 {
		t.Errorf("a child got a line: %v", q)
	}
}

func TestPlan_PersonsChangesReachTheModel(t *testing.T) {
	h := planHarness(t, false)
	ctx := context.Background()
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"b","done_when":"x","needs":["1"]}`)
	changed := 0
	h.cfg.OnPlan = func() { changed++ }
	for _, tc := range []struct {
		cmd, want string
		wakes     bool
	}{
		// The person's change is an event the model is told, beside the
		// board (docs/attention.md): what they changed, and for a drop what
		// waits on it, which the board cannot show.
		{"edit 1 title Parse it", "changed node 1's title to: Parse it", false},
		{"edit 1 details Read the file", "details to: Read the file", false},
		{"drop 1 wrong way", "dropped node 1 (wrong way). 1 node(s) wait on it", false},
	} {
		h.queue = nil
		if _, err := h.PlanCmd(ctx, tc.cmd); err != nil {
			t.Fatalf("%s: %v", tc.cmd, err)
		}
		q := queuedTexts(h)
		if tc.want == "" {
			if len(q) != 0 {
				t.Errorf("%s: echoed %v", tc.cmd, q)
			}
			continue
		}
		said := false
		for _, x := range q {
			if strings.HasPrefix(x, "[control/plan] ") && strings.Contains(x, tc.want) {
				said = true
			}
		}
		if !said {
			t.Errorf("%s: %v", tc.cmd, q)
		}
		if (h.Pending() > 0) != tc.wakes {
			t.Errorf("%s: wakes %v", tc.cmd, !tc.wakes)
		}
	}
	if changed != 3 {
		t.Errorf("OnPlan fired %d times", changed)
	}
	for _, bad := range []string{"edit", "edit 1 title", "edit 1 colour red", "edit 9 title x", "drop", "drop 9", "frob"} {
		h.queue = nil
		if _, err := h.PlanCmd(ctx, bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
		if q := queuedTexts(h); len(q) != 0 {
			t.Errorf("%q: a refused command told the model: %v", bad, q)
		}
	}
	// The tool's own changes tell the UI too, and the model nothing.
	h.queue, changed = nil, 0
	planCall(t, h, "plan_add", `{"title":"c","done_when":"x"}`)
	if changed != 1 || len(queuedTexts(h)) != 0 {
		t.Errorf("tool change: %d, %v", changed, queuedTexts(h))
	}
}

func TestPlan_SnapshotIsTheTree(t *testing.T) {
	h := planHarness(t, false)
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"b","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"c","done_when":"x","needs":["1","2"]}`)
	s := h.Plan()
	var got []string
	for _, r := range s.Rows {
		g := r.ID
		if r.Repeat {
			g += "*"
		}
		if r.Ready {
			g += "!"
		}
		got = append(got, strings.Repeat(".", r.Depth)+g)
	}
	if strings.Join(got, " ") != "1! .3 2! .3*" || s.Total != 3 {
		t.Errorf("rows: %v", got)
	}
	if w := s.Rows[1].Waiting; len(w) != 2 {
		t.Errorf("waiting: %v", w)
	}
}

// The store is dun's (agentkit ships none): a failed save undoes the change
// and the tool says so.
func TestPlan_MemStoreFailedSaveUndoes(t *testing.T) {
	fail := false
	st := &planMemStore{save: func(taskgraph.Graph) error {
		if fail {
			return errors.New("disk full")
		}
		return nil
	}}
	handle := taskgraph.New(st, "").Dispatch
	handle(context.Background(), "plan_add", `{"title":"a","done_when":"x"}`)
	fail = true
	if out := handle(context.Background(), "plan_add", `{"title":"b","done_when":"x"}`); !strings.Contains(out, "disk full") {
		t.Errorf("save failure: %s", out)
	}
	if g, _ := st.View(context.Background()); len(g.Nodes) != 1 {
		t.Errorf("nodes after a failed save: %d", len(g.Nodes))
	}
}

// The model's own change to its own node is told to no one: it already has
// the tool's answer.
func TestPlan_ModelsOwnChangeIsNotAnAside(t *testing.T) {
	h := planHarness(t, false)
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	if q := queuedTexts(h); len(q) != 0 {
		t.Errorf("asides: %q", q)
	}
}

// planIDs maps each node's title to its id.
func planIDs(h *Harness) map[string]string {
	ids := map[string]string{}
	for _, r := range h.Plan().Rows {
		ids[r.Title] = r.ID
	}
	return ids
}

// A node owned by a child the session has no record of (a crash between the
// give and the child's first save) goes back to the main agent on resume.
func TestPlan_OrphanedNodesAreReleased(t *testing.T) {
	h := startParentOf(t, &scriptRunner{})
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	id := planIDs(h)["a"]
	_ = h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		g.Get(id).Owner = planOwner(7)
		return nil
	})
	h.restoreAgents()
	if g, _ := h.planNow().store.View(context.Background()); g.Get(id).Owner != "" {
		t.Errorf("an orphan's node: owner %q", g.Get(id).Owner)
	}
}

// A sidecar written with agentkit's old node (goal, notes, files) reads as
// details = goal + blank line + notes; files are dropped.
func TestPlan_OldSidecarRowsBecomeDetails(t *testing.T) {
	h := planHarness(t, true)
	old := `{"graph":{"nodes":[
{"id":"1","title":"both","goal":"G","notes":"N","files":["a.go"],"status":"todo","done_when":"d"},
{"id":"2","title":"goal only","goal":"G2","status":"todo","done_when":"d"},
{"id":"3","title":"notes only","notes":"N3","status":"todo","done_when":"d"},
{"id":"4","title":"neither","status":"todo","done_when":"d"},
{"id":"5","title":"new","details":"D","status":"todo","done_when":"d"}],"seq":5},"mode":true}`
	if err := os.WriteFile(PlanFile(h.cfg.SessionFile), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s := h.Plan()
	got := map[string]string{}
	for _, r := range s.Rows {
		got[r.ID] = r.Details
	}
	want := map[string]string{"1": "G\n\nN", "2": "G2", "3": "N3", "4": "", "5": "D"}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("node %s details = %q, want %q", id, got[id], w)
		}
	}
	if !s.Mode {
		t.Error("mode lost")
	}
	// Saved again, the row is in the new shape.
	planCall(t, h, "plan_add", `{"title":"x","done_when":"y"}`)
	b, _ := os.ReadFile(PlanFile(h.cfg.SessionFile))
	if strings.Contains(string(b), `"goal"`) || strings.Contains(string(b), `"notes"`) || strings.Contains(string(b), `"files"`) {
		t.Errorf("old fields persisted: %s", b)
	}
}

// finish adds a node and closes it done.
func planFinished(t *testing.T, h *Harness, needs string) {
	t.Helper()
	planCall(t, h, "plan_add", `{"title":"n","done_when":"x"`+needs+`}`)
	id := fmt.Sprint(len(h.planNow().store.g.Nodes))
	planCall(t, h, "plan_update", `{"id":"`+id+`","status":"doing"}`)
	planCall(t, h, "plan_close", `{"outcome":"done","id":"`+id+`","account":"ok"}`)
}

// /plan clear archives a component only when every node in it is finished: 1
// and 2 are done, 3 needs 2 and is open (one tree, left whole), 4 is done and
// alone, 5 is dropped and alone. It persists, and hides the nodes everywhere.
func TestPlan_ClearArchivesFinishedTrees(t *testing.T) {
	h := planHarness(t, true)
	planFinished(t, h, "")
	planFinished(t, h, `,"needs":["1"]`)
	planCall(t, h, "plan_add", `{"title":"open","done_when":"x","needs":["2"]}`)
	planFinished(t, h, "")
	planCall(t, h, "plan_add", `{"title":"gone","done_when":"x"}`)
	planCall(t, h, "plan_close", `{"outcome":"drop","id":"5","reason":"no"}`)
	out, err := h.PlanCmd(context.Background(), "clear")
	if err != nil || !strings.Contains(out, "archived 2 trees · 2 nodes") {
		t.Fatalf("clear: %q %v", out, err)
	}
	snap := h.Plan()
	if snap.Total != 3 || len(snap.Rows) != 3 {
		t.Errorf("snapshot after clear: total %d, %d rows", snap.Total, len(snap.Rows))
	}
	// The open tree is whole, with its done nodes.
	if out, _ := h.PlanCmd(context.Background(), "clear"); !strings.Contains(out, "no finished trees") {
		t.Errorf("second clear: %q", out)
	}
	if show := planCall(t, h, "plan_show", `{}`); strings.Contains(show, "gone") {
		t.Errorf("plan_show has an archived node: %s", show)
	}
	// Reload from the sidecar: still archived.
	h2 := planHarness(t, false)
	h2.cfg.SessionFile = h.cfg.SessionFile
	if s := h2.Plan(); len(s.Rows) != 3 {
		t.Errorf("after reload %d rows", len(s.Rows))
	}
	if PlanBrief(h.cfg.SessionFile) == "" {
		t.Error("brief lost the open node")
	}
	// unarchive brings back both archived trees.
	if out, _ := h.PlanCmd(context.Background(), "unarchive"); !strings.Contains(out, "unarchived 2 nodes") {
		t.Errorf("unarchive: %q", out)
	}
	if s := h.Plan(); len(s.Rows) != 5 {
		t.Errorf("after unarchive %d rows", len(s.Rows))
	}
}

// Archived nodes stay out of what the model is told, and the edges still hold:
// a new node that needs an archived one shows its tree again.
func TestPlan_ArchivedHiddenFromAsideAndRevealedByNeed(t *testing.T) {
	h := planHarness(t, true)
	planFinished(t, h, "")
	if _, err := h.PlanCmd(context.Background(), "clear"); err != nil {
		t.Fatal(err)
	}
	if g, _ := (planStore{h}).View(context.Background()); len(g.Nodes) != 0 {
		t.Fatalf("the archived node shows: %d", len(g.Nodes))
	}
	if got := h.planOpen(); got != "" {
		t.Errorf("planOpen: %q", got)
	}
	planCall(t, h, "plan_add", `{"title":"next","done_when":"x","needs":["1"]}`)
	g, _ := (planStore{h}).View(context.Background())
	if len(g.Nodes) != 2 {
		t.Fatalf("a node needing an archived one: %d nodes shown", len(g.Nodes))
	}
	if ok, _ := g.CanStart("2"); !ok {
		t.Error("the new node cannot start")
	}
	// Both finished again: archived again.
	planCall(t, h, "plan_close", `{"outcome":"drop","id":"2","reason":"x"}`)
	h.planArchive(context.Background())
	if g, _ := (planStore{h}).View(context.Background()); len(g.Nodes) != 0 {
		t.Errorf("both finished, archived again: %d shown", len(g.Nodes))
	}
}

// A turn the person starts archives what finished before it; an open tree is
// left; a child never does. What finished during a turn stays until the next.
func TestPlan_AutoArchiveAtUserTurn(t *testing.T) {
	h := planHarness(t, true)
	planFinished(t, h, "") // finished during turn N
	if len(h.Plan().Rows) != 1 {
		t.Fatal("not visible during its turn")
	}
	planCall(t, h, "plan_add", `{"title":"open","done_when":"x"}`)
	h.planAutoArchive(context.Background()) // turn N+1 begins
	if rows := h.Plan().Rows; len(rows) != 1 || rows[0].ID != "2" {
		t.Errorf("after N+1 starts: %+v", rows)
	}
	setParent(h, &Harness{})
	planCall(t, h, "plan_close", `{"outcome":"drop","id":"2","reason":"x"}`)
	h.planAutoArchive(context.Background())
	if len(h.Plan().Rows) != 1 {
		t.Error("a child archived")
	}
}

// Auto-archive tells the UI alone, once, through OnPlanNote and OnPlan; the
// model's queue gets nothing.
func TestPlan_AutoArchiveNotesTheUIOnly(t *testing.T) {
	h := planHarness(t, true)
	var notes []string
	var changed int
	h.cfg.OnPlanNote = func(m string) { notes = append(notes, m) }
	h.cfg.OnPlan = func() { changed++ }
	planFinished(t, h, "")
	planCall(t, h, "plan_add", `{"title":"open","done_when":"x"}`)
	changed = 0
	h.planAutoArchive(context.Background())
	if len(notes) != 1 || notes[0] != "archived 1 tree · 1 node" || changed == 0 {
		t.Errorf("notes %v, plan changes %d", notes, changed)
	}
	if q := queuedTexts(h); len(q) != 0 {
		t.Errorf("the model was told: %v", q)
	}
	h.planAutoArchive(context.Background())
	if len(notes) != 1 {
		t.Errorf("said again: %v", notes)
	}
}

// A save that fails leaves memory as the file has it: the graph (the store
// undoes it) and the archive list.
func TestPlan_ArchiveNotKeptWhenSaveFails(t *testing.T) {
	h := planHarness(t, true)
	planFinished(t, h, "")
	dir := filepath.Dir(h.cfg.SessionFile)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Skip(err)
	}
	defer os.Chmod(dir, 0o700)
	if f, err := os.Create(filepath.Join(dir, "probe")); err == nil {
		f.Close()
		t.Skip("directory is writable anyway (root?)")
	}
	if _, err := h.PlanCmd(context.Background(), "clear"); err == nil {
		t.Fatal("clear did not fail")
	}
	if len(h.planNow().archived) != 0 || len(h.Plan().Rows) != 1 {
		t.Errorf("memory kept an unsaved archive: %v", h.planNow().archived)
	}
	os.Chmod(dir, 0o700)
	if out, err := h.PlanCmd(context.Background(), "clear"); err != nil || !strings.Contains(out, "archived 1 tree") {
		t.Fatalf("retry: %q %v", out, err)
	}
	os.Chmod(dir, 0o500)
	if _, err := h.PlanCmd(context.Background(), "unarchive"); err == nil {
		t.Fatal("unarchive did not fail")
	}
	if len(h.planNow().archived) != 1 {
		t.Errorf("unarchive forgot the list: %v", h.planNow().archived)
	}
}

// setParent makes a started harness act as a child (isChild) from here on,
// or a root again with nil. It first waits out what Start and the last turn
// left running that reads h.parent: the lean MCP announce and the turn's
// trigger goroutine. Setting it under them was a data race
// (i_1m8akc8k1a2gjby8zfe0y7, i_1m7x2eyh3ds49p8tnnts27, 2026-12-07).
func setParent(h, parent *Harness) {
	h.lean.announcing.Wait()
	h.WaitTriggers()
	h.parent = parent
}

// The user's message starts the archive; a notification turn and a child's
// do not.
func TestPlan_AutoArchiveWiring(t *testing.T) {
	r := &scriptRunner{rounds: []roundFn{textRound("ok"), textRound("ok")}}
	h := startScripted(t, r)
	planFinished(t, h, "")
	h.Notify("a job finished")
	if _, err := h.Continue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.Plan().Rows) != 1 {
		t.Fatal("a notification turn archived")
	}
	if _, err := h.Ask(context.Background(), "next"); err != nil {
		t.Fatal(err)
	}
	if len(h.Plan().Rows) != 0 {
		t.Error("a user turn did not archive")
	}
	// A child: its own plan view is the parent's; it must not archive.
	planFinished(t, h, "")
	setParent(h, &Harness{})
	h.planAutoArchive(context.Background())
	setParent(h, nil)
	if len(h.Plan().Rows) != 1 {
		t.Error("a child archived")
	}
}

// A node owned by a stopped (or dismissed) child is released back to the
// main agent's ready list the moment the main agent views the plan, not only
// on restore. A dismissed agent is not offered as the node's resumer because
// the owner is cleared to "".
func TestPlanRelease_StoppedAgentOnView(t *testing.T) {
	h := startParentOf(t, &scriptRunner{})
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	id := planIDs(h)["a"]
	_ = h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		g.Get(id).Owner = planOwner(1)
		return nil
	})
	// A stopped child: its process is gone, the transcript survived.
	h.agents[1] = &subAgent{num: 1, parent: h, state: agentStopped}

	h.ReleaseOnView()
	snap := h.Plan()
	var row *PlanRow
	for i := range snap.Rows {
		if snap.Rows[i].ID == id {
			row = &snap.Rows[i]
			break
		}
	}
	if row == nil {
		t.Fatal("node not in plan rows")
	}
	if row.Owner != "" {
		t.Errorf("stopped agent's node still owned: %q", row.Owner)
	}
	if !row.Ready {
		t.Errorf("released node should be ready; ready=%v", row.Ready)
	}

	// A dismissed child is released too, and no agent is named.
	planCall(t, h, "plan_add", `{"title":"b","done_when":"y"}`)
	id2 := planIDs(h)["b"]
	_ = h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		g.Get(id2).Owner = planOwner(2)
		return nil
	})
	h.agents[2] = &subAgent{num: 2, parent: h, state: agentDismissed}

	h.ReleaseOnView()
	snap = h.Plan()
	var row2 *PlanRow
	for i := range snap.Rows {
		if snap.Rows[i].ID == id2 {
			row2 = &snap.Rows[i]
			break
		}
	}
	if row2 == nil {
		t.Fatal("node b not in plan rows")
	}
	if row2.Owner != "" {
		t.Errorf("dismissed agent's node still owned: %q (a dismissed agent is not offered as resumer)", row2.Owner)
	}

	// A running child keeps its node.
	planCall(t, h, "plan_add", `{"title":"c","done_when":"z"}`)
	id3 := planIDs(h)["c"]
	_ = h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		g.Get(id3).Owner = planOwner(3)
		return nil
	})
	h.agents[3] = &subAgent{num: 3, parent: h, state: agentRunning}

	h.ReleaseOnView()
	snap = h.Plan()
	var row3 *PlanRow
	for i := range snap.Rows {
		if snap.Rows[i].ID == id3 {
			row3 = &snap.Rows[i]
			break
		}
	}
	if row3 == nil {
		t.Fatal("node c not in plan rows")
	}
	if row3.Owner != planOwner(3) {
		t.Errorf("running agent's node was released: owner %q", row3.Owner)
	}
}

// A crash between spawnAgentFor assigning a node (and saving .plan.json) and
// the agent appearing in h.agents leaves the node owned by a number with no
// agent. Viewing the plan releases it back to the main agent's ready list.
func TestPlanRelease_CrashSafeAssign(t *testing.T) {
	h := startParentOf(t, &scriptRunner{})
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	id := planIDs(h)["a"]
	// Simulate the crash: the sidecar has the assignment but h.agents has
	// no entry for agent 7.
	_ = h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		g.Get(id).Owner = planOwner(7)
		return nil
	})
	if _, exists := h.agents[7]; exists {
		t.Fatal("agent 7 should not exist (crash scenario)")
	}

	h.ReleaseOnView()
	snap := h.Plan()
	var row *PlanRow
	for i := range snap.Rows {
		if snap.Rows[i].ID == id {
			row = &snap.Rows[i]
			break
		}
	}
	if row == nil {
		t.Fatal("node not in plan rows")
	}
	if row.Owner != "" {
		t.Errorf("crashed agent's node still owned: %q", row.Owner)
	}
	if !row.Ready {
		t.Errorf("released node should be ready; ready=%v", row.Ready)
	}
}
