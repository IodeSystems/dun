package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/mcpserver"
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
	return h.planTools().Dispatch(context.Background(), name, args)
}

// planAddDesc is plan_add's description as a root session offers it.
func planAddDesc(h *Harness) string {
	for _, d := range h.planDefs(h.planTools()) {
		if d.Function.Name == "plan_add" {
			return d.Function.Description
		}
	}
	return ""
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
	if _, err := h.PlanCmd(context.Background(), "mode on"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(PlanFile(h.cfg.SessionFile)); err != nil {
		t.Fatalf("no sidecar: %v", err)
	}
	if !strings.HasSuffix(PlanFile("/x/s1.jsonl"), "/x/s1.plan.json") {
		t.Errorf("PlanFile: %s", PlanFile("/x/s1.jsonl"))
	}
	// A new process: the plan and the mode come back.
	h2 := newNoteHarness(t)
	h2.cfg.SessionFile = h.cfg.SessionFile
	s := h2.Plan()
	if len(s.Rows) != 1 || !s.Mode || s.Approved {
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

func TestPlan_ToolIsAGroupAndNamesNeitherModeNorFilesInTheGraph(t *testing.T) {
	if g := groupOfTool("plan_add"); g != "plan" {
		t.Errorf("group of plan_add: %s", g)
	}
	h := planHarness(t, false)
	desc := planAddDesc(h)
	if !strings.Contains(desc, "edit the plan") || strings.Contains(desc, "goal") || strings.Contains(desc, "list files") {
		t.Errorf("the host's note is missing: %s", desc)
	}
	if got := groupOfTool("plan_show"); got != "plan" {
		t.Errorf("group of plan_show: %s", got)
	}
}

func TestPlan_ChangesWorkspace(t *testing.T) {
	for name, want := range map[string]bool{
		"exec": true, "file_edit": true, "file_write": true, "file_delete": true, "file_move": true,
		"agent": true, "mount": true, "loop_ctl": true, "dun_msg": true,
		"file_read": false, "file_grep": false, "file_list": false, "plan_add": false, "plan_close": false, "ask_user": false, "session": false,
		"read_saved": false, "recap": false, "skill": false, "memory": false, "jobs": false, "tell_parent": false, "dun_list": false,
	} {
		if got := changesWorkspace(name, ""); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
	for _, tc := range []struct {
		name, server string
		want         bool
	}{
		{"search", mcpserver.ServerDocs, false}, {"rename_symbol", mcpserver.ServerCode, true}, {"hover", mcpserver.ServerCode, false},
		{"run", mcpserver.ServerShell, true}, {"anything", mcpserver.ServerShell, true},
		{"git__commit", "git", true}, {"git__log", "git", false}, {"srv__apply_patch", "srv", true},
		{"srv__prefix", "srv", false}, // "fix" inside a word is not a verb
	} {
		if got := changesWorkspace(tc.name, tc.server); got != tc.want {
			t.Errorf("%s/%s: %v, want %v", tc.server, tc.name, got, tc.want)
		}
	}
}

func TestPlan_GateRefusesUntilApproved(t *testing.T) {
	h := planHarness(t, false)
	inner := &counting{}
	d := withPlanGate(inner.dispatch, h, map[string]string{})
	run := func(tool string) string {
		out, err := d(context.Background(), call(tool, `{}`))
		if err != nil {
			t.Fatal(err)
		}
		return out.Text
	}
	// Off by default: nothing is refused.
	if out := run("exec"); out != "ok" {
		t.Errorf("mode off: %s", out)
	}
	ctx := context.Background()
	h.PlanCmd(ctx, "mode on")
	for _, tool := range []string{"exec", "file_write", "file_edit"} {
		if out := run(tool); !strings.Contains(out, "plan mode is on and the plan is not approved") || !strings.Contains(out, "/plan approve") {
			t.Errorf("%s: %s", tool, out)
		}
	}
	for _, tool := range []string{"file_read", "plan", "ask_user"} {
		if out := run(tool); out != "ok" {
			t.Errorf("%s was refused: %s", tool, out)
		}
	}
	if len(inner.calls) != 4 { // exec while off, then the three allowed
		t.Errorf("reached the tools: %v", inner.calls)
	}
	// An empty plan cannot be approved; a plan can; an edit keeps it.
	if _, err := h.PlanCmd(ctx, "approve"); err == nil {
		t.Error("approved an empty plan")
	}
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	if _, err := h.PlanCmd(ctx, "approve"); err != nil {
		t.Fatal(err)
	}
	if out := run("exec"); out != "ok" {
		t.Errorf("approved: %s", out)
	}
	planCall(t, h, "plan_add", `{"title":"b","done_when":"x"}`)
	if out := run("exec"); out != "ok" {
		t.Errorf("after a tool edit the approval was lost: %s", out)
	}
	// Mode off then on takes the approval back.
	h.PlanCmd(ctx, "mode off")
	h.PlanCmd(ctx, "mode on")
	if out := run("exec"); !strings.Contains(out, "refused") {
		t.Errorf("mode on again: %s", out)
	}
	// An MCP tool is looked up by server.
	d = withPlanGate(inner.dispatch, h, map[string]string{"srv__push": "srv"})
	if out, _ := d(ctx, call("srv__push", `{}`)); !strings.Contains(out.Text, "refused") {
		t.Errorf("mcp: %s", out.Text)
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
	h.parent = &Harness{}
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
		// A setting, not a request: no echo (USER 2026-11-07). The plan
		// gate's refusal says what plan mode means when a call hits it.
		{"mode on", "", false},
		{"approve", "approved the plan", true},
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
	if changed != 5 {
		t.Errorf("OnPlan fired %d times", changed)
	}
	for _, bad := range []string{"edit", "edit 1 title", "edit 1 colour red", "edit 9 title x", "drop", "drop 9", "mode maybe", "frob"} {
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

// offersTool says whether h's session offers the tool name.
func offersTool(h *Harness, name string) bool {
	for _, d := range h.Session.Tools {
		if d.Function.Name == name {
			return true
		}
	}
	return false
}

// sentHas says whether any request r got carries text.
func sentHas(r *scriptRunner, text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, msgs := range r.sent {
		for _, m := range msgs {
			if strings.Contains(m.Content, text) {
				return true
			}
		}
	}
	return false
}

// Breadth first (USER 2026-11-06): only a ready node goes to a child, and
// only that node. It leaves the main agent's ready list; a node that cannot
// be given starts no child. A run that ends owing a publish is reminded once,
// and its report says what it still owes.
func TestPlan_ChildIsGivenOnlyAReadyNode(t *testing.T) {
	r := &scriptRunner{}
	h := startParentOf(t, r)
	planCall(t, h, "plan_add", `{"title":"build","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"test","done_when":"x","needs":["1"]}`)
	planCall(t, h, "plan_add", `{"title":"other","done_when":"x"}`)
	ids := planIDs(h)

	for node, want := range map[string]string{"nope": "no plan node nope", ids["test"]: "is not ready"} {
		if out := spawnTool(context.Background(), h, "", "", "", "", node, false); !strings.Contains(out, want) ||
			!strings.Contains(out, "No agent was started") || len(h.agentList()) != 0 {
			t.Fatalf("node %s: %q, %d agents", node, out, len(h.agentList()))
		}
	}
	out := spawnTool(context.Background(), h, "", "m", "", "", ids["build"], false)
	if !strings.Contains(out, "owns plan node "+ids["build"]) {
		t.Fatalf("spawn: %q", out)
	}
	sa := h.agentList()[0]
	owner := planOwner(sa.num)
	for _, row := range h.Plan().Rows {
		want := ""
		if row.Title == "build" {
			want = owner
		}
		if row.Owner != want {
			t.Errorf("%s owned by %q, want %q", row.Title, row.Owner, want)
		}
	}
	g, _ := h.planNow().store.View(context.Background())
	if ready := g.Ready(""); len(ready) != 1 || ready[0].Title != "other" {
		t.Errorf("the main agent's ready list: %v", ready)
	}
	if out := spawnTool(context.Background(), h, "", "", "", "", ids["build"], false); !strings.Contains(out, fmt.Sprintf("already has a child, agent #%d", sa.num)) {
		t.Errorf("a node already owned: %q", out)
	}

	waitIdle(t, sa)
	if !sentHas(r, "You own plan node "+ids["build"]) {
		t.Error("the child was not briefed on its node")
	}
	if !sentHas(r, "you have not published plan node(s) "+ids["build"]) {
		t.Error("a run that ended owing was not reminded")
	}
	if rep := sa.report(); !strings.Contains(rep, "Still owes a publish for plan node(s) "+ids["build"]) {
		t.Errorf("the report does not say what is owed: %q", rep)
	}
	if n := r.calls(); n != 2 {
		t.Errorf("model rounds: %d, want 2 (the task, one reminder)", n)
	}

	sa.quit()
	for _, row := range h.Plan().Rows {
		if row.Owner != "" {
			t.Errorf("%s: an unfinished node goes back to the main agent, owned by %q", row.Title, row.Owner)
		}
	}
}

// A child publishes with its plan tool, over its parent's graph, changing only
// its own nodes; the main agent is woken with what became ready, and gives it
// to the same idle child (jobs node). A finished node keeps who did it.
func TestPlan_ChildPublishesAndIsGivenTheNext(t *testing.T) {
	r := &scriptRunner{}
	h := startParentOf(t, r)
	planCall(t, h, "plan_add", `{"title":"build","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"test","done_when":"x","needs":["1"]}`)
	planCall(t, h, "plan_add", `{"title":"main's","done_when":"x"}`)
	ids := planIDs(h)
	spawnTool(context.Background(), h, "", "m", "", "", ids["build"], false)
	sa := h.agentList()[0]
	waitIdle(t, sa)
	child := sa.harness()
	if !offersTool(child, taskgraph.ToolAdd) {
		t.Fatal("a child that owns a node has no plan tool")
	}
	handle := child.childPlanTool().Dispatch
	ctx := context.Background()
	if out := handle(ctx, "plan_update", `{"id":"`+ids["main's"]+`","details":"hijacked"}`); !strings.Contains(strings.ToLower(out), "not") {
		t.Errorf("another's node must be refused: %q", out)
	}
	h.notes()
	handle(ctx, "plan_update", `{"id":"`+ids["build"]+`","status":"doing"}`)
	if out := handle(ctx, "plan_close", `{"outcome":"done","id":"`+ids["build"]+`","account":"built"}`); strings.Contains(out, "cannot") {
		t.Fatalf("publish: %s", out)
	}
	n := h.notes()
	if len(n) == 0 || !strings.Contains(n[len(n)-1], "published plan node(s) "+ids["build"]+" done") ||
		!strings.Contains(n[len(n)-1], "Now ready: "+ids["test"]) {
		t.Fatalf("the main agent heard %q", n)
	}

	if out := agentOp(h, sa.num, "run go test", ids["main's"]+"x", false, false); !strings.Contains(out, "ERROR") {
		t.Errorf("an unknown node: %q", out)
	}
	if out := agentOp(h, sa.num, "run go test", ids["test"], false, false); !strings.Contains(out, "Told agent") {
		t.Fatalf("give the next node: %q", out)
	}
	waitIdle(t, sa)
	if !sentHas(r, "Work this plan node next.") || !sentHas(r, "run go test") {
		t.Error("the child was not briefed on the node it was given")
	}
	sa.quit()
	for _, row := range h.Plan().Rows {
		want := ""
		if row.Title == "build" {
			want = planOwner(sa.num)
		}
		if row.Owner != want {
			t.Errorf("%s owned by %q, want %q", row.Title, row.Owner, want)
		}
	}
}

// A change someone else makes to a child's node is told to the child. The
// person's words about a node go to its owner; a node whose owner is gone
// goes to the main agent.
func TestPlan_OwnersHearOfTheirNodes(t *testing.T) {
	h := startParentOf(t, &scriptRunner{})
	planCall(t, h, "plan_add", `{"title":"decide db","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"main's","done_when":"x"}`)
	ids := planIDs(h)
	spawnTool(context.Background(), h, "", "", "", "", ids["decide db"], false)
	sa := h.agentList()[0]
	waitIdle(t, sa)
	child := sa.harness()
	ctx := context.Background()

	child.notes()
	if _, err := h.PlanCmd(ctx, "edit "+ids["decide db"]+" details postgres"); err != nil {
		t.Fatal(err)
	}
	if n := child.notes(); len(n) != 1 || !strings.Contains(n[0], "the user changed plan node(s) "+ids["decide db"]) {
		t.Errorf("the child heard %q", n)
	}

	h.notes()
	msg, err := h.PlanCmd(ctx, "tell "+ids["main's"]+" it's this way")
	if err != nil || !strings.Contains(msg, "main agent") {
		t.Fatalf("tell main: %q %v", msg, err)
	}
	if n := h.notes(); len(n) != 1 || !strings.Contains(n[0], "it's this way") || !strings.Contains(n[0], "Change the plan") {
		t.Errorf("main agent heard %q", n)
	}
	msg, err = h.PlanCmd(ctx, "tell "+ids["decide db"]+" use sqlite")
	if err != nil || !strings.Contains(msg, fmt.Sprintf("agent #%d", sa.num)) {
		t.Fatalf("tell child: %q %v", msg, err)
	}
	waitIdle(t, sa)
	if _, err := h.PlanCmd(ctx, "tell nope x"); err == nil {
		t.Error("an unknown node must be an error")
	}

	// Its owner gone (dismissed after it finished the node): to the main agent.
	handle := child.childPlanTool().Dispatch
	handle(ctx, "plan_close", `{"outcome":"done","id":"`+ids["decide db"]+`","account":"sqlite"}`)
	sa.quit()
	h.notes()
	if msg, err := h.PlanCmd(ctx, "tell "+ids["decide db"]+" reopen it"); err != nil || !strings.Contains(msg, "main agent") {
		t.Errorf("a gone owner's node: %q %v", msg, err)
	}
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

// --non-interactive: no one edits the plan, so the description says so no
// more; interactive keeps it (plan mode is in the gate's refusal, not here). Both say what the plan is for, and a
// session gets the same description every time (the prompt cache).
func TestPlan_DescriptionByMode(t *testing.T) {
	h := planHarness(t, false)
	inter := planAddDesc(h)
	// done_when is in the schema, not the description.
	for _, d := range h.planDefs(h.planTools()) {
		if b, _ := json.Marshal(d.Function.Parameters); d.Function.Name == "plan_add" && !strings.Contains(string(b), "done_when") {
			t.Errorf("plan_add's schema lacks done_when: %s", b)
		}
	}
	for _, want := range []string{"The plan is what survives", "edit the plan"} {
		if !strings.Contains(inter, want) {
			t.Errorf("interactive description lacks %q: %s", want, inter)
		}
	}
	h.cfg.NonInteractive = true
	non := planAddDesc(h)
	if !strings.Contains(non, "The plan is what survives") || !strings.Contains(non, "plan_close") {
		t.Errorf("non-interactive description lacks the purpose or the mechanics: %s", non)
	}
	for _, not := range []string{"approve", "plan mode", "user", "User"} {
		if strings.Contains(non, not) {
			t.Errorf("non-interactive description has %q: %s", not, non)
		}
	}
	if planAddDesc(h) != non {
		t.Error("the description changed between two builds of one session")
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
	h.parent = &Harness{}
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
	h.WaitTriggers()
	h.parent = &Harness{}
	h.planAutoArchive(context.Background())
	h.parent = nil
	if len(h.Plan().Rows) != 1 {
		t.Error("a child archived")
	}
}

// plan_close names the model on the node, and a done close reaches the stats
// ledger's closed count for that model; a drop does not.
func TestPlan_CloseNamesTheModel(t *testing.T) {
	h := planHarness(t, true)
	h.cfg.Endpoint.Model = "big"
	h.cfg.StatsLedger = NewStatsLedger(t.TempDir())
	h.rounds.ledger = h.cfg.StatsLedger
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"b","done_when":"x"}`)
	planCall(t, h, "plan_update", `{"id":"1","status":"doing"}`)
	planCall(t, h, "plan_update", `{"id":"2","status":"doing"}`)
	planCall(t, h, "plan_close", `{"outcome":"done","id":"1","account":"ok"}`)
	planCall(t, h, "plan_close", `{"outcome":"drop","id":"2","reason":"no"}`)
	g := h.planNow().store.g
	if n := g.Get("1"); n.ClosedBy != "big" || n.ClosedAt.IsZero() {
		t.Errorf("node 1: %+v", n)
	}
	if n := g.Get("2"); n.ClosedBy != "big" {
		t.Errorf("node 2: %+v", n)
	}
	got := h.ModelUsage(time.Now().Add(-time.Hour))
	if len(got) != 1 || got[0].Model != "big" || got[0].Closed != 1 {
		t.Errorf("by model: %+v", got)
	}
}

// plan_close done on a todo node starts it first when its needs are done;
// otherwise the error says to start it first. An invented need id lists the
// valid ids.
func TestPlan_CloseFromTodo(t *testing.T) {
	h := planHarness(t, false)
	d := withPlan(nil, h.planTools(), planStore{h}, nil)
	call := func(name, args string) string {
		out, err := d(context.Background(), *nudgeCall("p", name, args))
		if err != nil {
			t.Fatal(err)
		}
		return out.Text
	}
	call("plan_add", `{"title":"a","done_when":"x"}`)
	call("plan_add", `{"title":"b","done_when":"y","needs":["1"]}`)
	if out := call("plan_close", `{"id":"2","outcome":"done","account":"ok"}`); !strings.Contains(out, "cannot start yet") ||
		!strings.Contains(out, "plan_update 2 status doing") {
		t.Errorf("close of a waiting todo: %s", out)
	}
	if out := call("plan_close", `{"id":"1","outcome":"done","account":"ok"}`); strings.Contains(out, "ERROR") {
		t.Errorf("close from todo: %s", out)
	}
	if g, _ := (planStore{h}).View(context.Background()); g.Get("1").Status != taskgraph.Done {
		t.Errorf("node 1 is %s", g.Get("1").Status)
	}
	if out := call("plan_add", `{"title":"c","done_when":"z","needs":["p1"]}`); !strings.Contains(out, "no node p1") || !strings.Contains(out, "2") {
		t.Errorf("invented need: %s", out)
	}
}

// A plan tell that arrives in the child's last automatic round (the
// auto-continue budget is exhausted) is still read: Say queues it as a
// user message, which bypasses the budget. Composition: planTellKeyed
// delivers as queuedUser (the fix here) + queuedUser bypasses
// autoContinues (tested in TestSubAgent_TellAfterTheAutoBoundStartsATurn).
func TestPlanTell_ReadInChildLastRound(t *testing.T) {
	h := startParentOf(t, &scriptRunner{})
	planCall(t, h, "plan_add", `{"title":"build","done_when":"x"}`)
	id := planIDs(h)["build"]
	spawnTool(context.Background(), h, "", "", "", "", id, false)
	sa := h.agentList()[0]
	waitIdle(t, sa)
	child := sa.harness()
	ctx := context.Background()

	// The parent edits the child's node: the tell reaches the child.
	if _, err := h.PlanCmd(ctx, "edit "+id+" details changed"); err != nil {
		t.Fatal(err)
	}
	// The tell is queued as a user message (Say), not a notification
	// (Notify): it bypasses the auto-continue budget.
	h.noteMu.Lock()
	var isUser bool
	for _, q := range child.queue {
		if q.kind == queuedUser && strings.Contains(q.text, "changed plan node(s) "+id) {
			isUser = true
		}
	}
	h.noteMu.Unlock()
	if !isUser {
		t.Errorf("the tell is not queued as a user message; queue: %v", queuedTexts(child))
	}
	// It is not a notification: a notification would be gated by the
	// auto-continue budget and lost in the child's last tool-free round.
	h.noteMu.Lock()
	var isNotif bool
	for _, q := range child.queue {
		if q.kind == queuedNotification && strings.Contains(q.text, "changed plan node(s) "+id) {
			isNotif = true
		}
	}
	h.noteMu.Unlock()
	if isNotif {
		t.Error("the tell is also queued as a notification")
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

// A subtree assign is the node plus its own dependents. Branches A and B meet
// at shared dependent M: assigning A's subtree takes M, so assigning B's
// subtree is refused, naming M's current owner, and A's branch stays put so
// the two branches run in parallel. A finished node in a subtree keeps the
// agent that did it and is not re-owned by the assign.
func TestPlanSubtreeAssign_SharedDependentRefused(t *testing.T) {
	h := startParentOf(t, &scriptRunner{})
	// Diamond A→M, B→M: A and B are independent branch roots; M is the shared
	// dependent that needs both.
	if out := planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`); strings.Contains(out, "ERROR") {
		t.Fatalf("plan_add a: %s", out)
	}
	if out := planCall(t, h, "plan_add", `{"title":"b","done_when":"x"}`); strings.Contains(out, "ERROR") {
		t.Fatalf("plan_add b: %s", out)
	}
	ids := planIDs(h)
	idA, idB := ids["a"], ids["b"]
	if out := planCall(t, h, "plan_add", fmt.Sprintf(`{"title":"m","needs":["%s","%s"],"done_when":"x"}`, idA, idB)); strings.Contains(out, "ERROR") {
		t.Fatalf("plan_add m: %s", out)
	}
	idM := planIDs(h)["m"]

	h.agents[1] = &subAgent{num: 1, parent: h, state: agentIdle}
	h.agents[2] = &subAgent{num: 2, parent: h, state: agentIdle}

	// Agent 1 takes A's subtree: A and its dependent M, in one update.
	if err := h.planSubtreeAssign(idA, 1); err != nil {
		t.Fatalf("assign A's subtree to agent 1: %v", err)
	}
	snap := h.Plan()
	ownerOf := func(id string) string {
		for i := range snap.Rows {
			if snap.Rows[i].ID == id {
				return snap.Rows[i].Owner
			}
		}
		t.Fatalf("node %s not in plan rows", id)
		return ""
	}
	if ownerOf(idA) != planOwner(1) || ownerOf(idM) != planOwner(1) {
		t.Errorf("after the assign: A owner %q, M owner %q; want both %q", ownerOf(idA), ownerOf(idM), planOwner(1))
	}
	if ownerOf(idB) != "" {
		t.Errorf("B was taken with A's subtree: %q", ownerOf(idB))
	}

	// Agent 2 takes B's subtree: refused, because its dependent M is owned by
	// a live child, and the refusal names that child. Nothing moves.
	err := h.planSubtreeAssign(idB, 2)
	if err == nil {
		t.Fatal("assigning B's subtree to agent 2 was not refused")
	}
	if !strings.Contains(err.Error(), "agent #1") {
		t.Errorf("refusal does not name the current owner: %v", err)
	}
	snap = h.Plan()
	if ownerOf(idB) != "" || ownerOf(idM) != planOwner(1) {
		t.Errorf("after the refused assign: B owner %q, M owner %q; want %q and %q",
			ownerOf(idB), ownerOf(idM), "", planOwner(1))
	}

	// A finished node in a subtree keeps the agent that did it: the assign
	// takes the open nodes of the subtree and leaves the finished one alone.
	if out := planCall(t, h, "plan_add", `{"title":"p","done_when":"x"}`); strings.Contains(out, "ERROR") {
		t.Fatalf("plan_add p: %s", out)
	}
	idP := planIDs(h)["p"]
	// f needs p (a dependent of p) and is finished.
	if out := planCall(t, h, "plan_add", fmt.Sprintf(`{"title":"f","needs":["%s"],"done_when":"x"}`, idP)); strings.Contains(out, "ERROR") {
		t.Fatalf("plan_add f: %s", out)
	}
	idF := planIDs(h)["f"]
	// Mark f done and owned directly: SetStatus would refuse while its need
	// (p) is open, and the point is only that a finished node is skipped.
	_ = h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		f := g.Get(idF)
		f.Owner = planOwner(5)
		f.Status = taskgraph.Done
		return nil
	})
	h.agents[5] = &subAgent{num: 5, parent: h, state: agentIdle}

	if err := h.planSubtreeAssign(idP, 9); err != nil {
		t.Fatalf("assign P's subtree: %v", err)
	}
	snap = h.Plan()
	if ownerOf(idP) != planOwner(9) {
		t.Errorf("P owner %q; want %q", ownerOf(idP), planOwner(9))
	}
	if ownerOf(idF) != planOwner(5) {
		t.Errorf("finished node F re-owned: %q; it keeps the agent that did it", ownerOf(idF))
	}
}

// A child agent that owns a node calls plan_assign with the subtree flag.
// The parent's planSubtreeAssign runs, the subtree is assigned to the child,
// and the result text is returned in the tool result the child sees.
func TestPlanAssignSubtree_ChildAgentCallsTool(t *testing.T) {
	// The child's first round calls plan_assign with subtree; the second ends.
	var secondMsgs []llm.Message
	var nodeB string
	child := &scriptRunner{rounds: []roundFn{
		func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
			tc := &llm.ToolCall{ID: "pa1", Type: "function"}
			tc.Function.Name, tc.Function.Arguments = "plan_assign", `{"id":"` + nodeB + `","subtree":true}`
			out <- llm.StreamChunk{ToolCall: tc}
			out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
		},
		func(_ context.Context, msgs []llm.Message, out chan<- llm.StreamChunk) {
			secondMsgs = msgs
			textRound("done")(context.Background(), msgs, out)
		},
	}}
	h := startParentOf(t, child)
	// a: the node the child is spawned on (owned from the start).
	// b: a free node the child will request.
	// c: a dependent of b (needs b), so the subtree of b includes c.
	planCall(t, h, "plan_add", `{"title":"a","done_when":"x"}`)
	planCall(t, h, "plan_add", `{"title":"b","done_when":"x"}`)
	ids := planIDs(h)
	planCall(t, h, "plan_add", fmt.Sprintf(`{"title":"c","done_when":"x","needs":["%s"]}`, ids["b"]))
	ids = planIDs(h)
	nodeB = ids["b"]

	// Spawn on node a: the child owns a from the start.
	// A model name is passed so clientFor resolves to ClientFor (the child runner),
	// not the parent's own client.
	out := spawnTool(context.Background(), h, "", "child-model", "", "", ids["a"], false)
	if !strings.Contains(out, "owns plan node "+ids["a"]) {
		t.Fatalf("spawn: %q", out)
	}
	sa := h.agentList()[0]
	waitIdle(t, sa)

	// The subtree assign executed: b and its dependent c are now owned by the child.
	snap := h.Plan()
	want := planOwner(sa.num)
	for _, title := range []string{"b", "c"} {
		id := ids[title]
		var row *PlanRow
		for i := range snap.Rows {
			if snap.Rows[i].ID == id {
				row = &snap.Rows[i]
			}
		}
		if row == nil {
			t.Fatalf("node %s not in plan rows", title)
		}
		if row.Owner != want {
			t.Errorf("node %s owner %q, want %q (subtree assign did not run)", title, row.Owner, want)
		}
	}

	// The result was returned to the agent: the second round's messages
	// include the tool result with the assign confirmation.
	if len(secondMsgs) == 0 {
		t.Fatal("child did not run a second round")
	}
	last := secondMsgs[len(secondMsgs)-1]
	if !strings.Contains(last.Content, "assigned to you") {
		t.Errorf("tool result not in child's history: %q", last.Content)
	}
}
