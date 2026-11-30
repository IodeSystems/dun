package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/textfmt"
)

// The task plan (docs/taskplan.md): the graph and its rules are agentkit's
// taskgraph; this file is what a session does with it, and the store.
//
//   - Stored in <session>.plan.json beside the session, so a plan survives a
//     resume and a fold; a session with no file keeps it in memory.
//     Read on first use, and again if the session's file changed (as the
//     the journal is).
//   - The plan tools (plan_add, plan_update, plan_close, plan_show), in the built-in group "plan". A root's covers the
//     graph; a child gets one only while it owns nodes (childPlanTool).
//   - A turn that begins while the plan has open nodes carries a short line
//     (planTurnLine).
//   - Plan mode (/plan mode on), and the person's approval. Both are the
//     host's, not the graph's: the graph knows nothing of them.

// PlanFile is the session's plan sidecar.
func PlanFile(sessionFile string) string {
	return strings.TrimSuffix(sessionFile, ".jsonl") + ".plan.json"
}

// planFileData is the sidecar's content: the graph, the host's two flags, and
// the ids of archived nodes (/plan clear): finished trees the graph keeps, so
// edges stay valid, and every view of the plan leaves out (hideArchived).
// By is who wrote a node when it was not the agent: id → planBySuggest for a
// done node the idle suggestion call recorded (suggestdone.go). taskgraph's
// node has no such field, so the host keeps it beside the graph, as Archived.
type planFileData struct {
	Graph    taskgraph.Graph   `json:"graph"`
	Mode     bool              `json:"mode,omitempty"`
	Approved bool              `json:"approved,omitempty"`
	Archived []string          `json:"archived,omitempty"`
	By       map[string]string `json:"by,omitempty"`
}

// hideArchived takes the archived nodes out of g. A component with a node
// shown is shown whole: a node reopened, or made after the archive with a
// need on an archived node, brings its archived neighbours back, so no edge
// dangles and nothing open hides. The ids stay archived: when the component
// finishes again, the next clear or user turn archives it again.
func hideArchived(g *taskgraph.Graph, archived []string) {
	if len(archived) == 0 {
		return
	}
	hid := map[string]bool{}
	for _, id := range archived {
		hid[id] = true
	}
	for _, n := range g.Nodes {
		if hid[n.ID] && n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
			delete(hid, n.ID)
		}
	}
	for changed := true; changed; {
		changed = false
		for _, n := range g.Nodes {
			for _, d := range n.Needs {
				if hid[n.ID] != hid[d] && g.Get(d) != nil {
					delete(hid, n.ID)
					delete(hid, d)
					changed = true
				}
			}
		}
	}
	g.Nodes = slices.DeleteFunc(g.Nodes, func(n *taskgraph.Node) bool { return hid[n.ID] })
}

// UnmarshalJSON reads a sidecar written before agentkit's plan node became
// title, details, done_when and needs: a node's goal and notes become its
// details (goal, a blank line, notes; an empty part is skipped), and its
// files are dropped. A node that already has details keeps them.
func (d *planFileData) UnmarshalJSON(b []byte) error {
	type plain planFileData
	if err := json.Unmarshal(b, (*plain)(d)); err != nil {
		return err
	}
	var old struct {
		Graph struct {
			Nodes []struct {
				Goal  string `json:"goal"`
				Notes string `json:"notes"`
			} `json:"nodes"`
		} `json:"graph"`
	}
	if json.Unmarshal(b, &old) != nil || len(old.Graph.Nodes) != len(d.Graph.Nodes) {
		return nil
	}
	for i, o := range old.Graph.Nodes {
		if n := d.Graph.Nodes[i]; n != nil && n.Details == "" {
			n.Details = strings.Join(slices.DeleteFunc([]string{o.Goal, o.Notes}, func(s string) bool { return s == "" }), "\n\n")
		}
	}
	return nil
}

// planState is the session's plan in memory.
type planState struct {
	store *planMemStore
	file  string // the session file it was read for
	// mode and approved: plan mode, and whether the person approved the
	// plan. Guarded by Harness.planMu.
	mode, approved bool
	// archived: ids /plan clear set aside. Guarded by Harness.planMu.
	archived []string
	// by: who wrote a node, when not the agent (planFileData.By). Guarded by
	// Harness.planMu.
	by map[string]string
}

// planNow is the session's plan, read from its sidecar on first use.
func (h *Harness) planNow() *planState {
	h.planMu.Lock()
	defer h.planMu.Unlock()
	if h.plan != nil && h.plan.file == h.cfg.SessionFile {
		return h.plan
	}
	p := &planState{file: h.cfg.SessionFile}
	var g taskgraph.Graph
	if p.file != "" {
		if b, err := os.ReadFile(PlanFile(p.file)); err == nil {
			var d planFileData
			if json.Unmarshal(b, &d) == nil {
				g, p.mode, p.approved, p.archived, p.by = d.Graph, d.Mode, d.Approved, d.Archived, d.By
			}
		}
	}
	p.store = &planMemStore{g: g, save: func(g taskgraph.Graph) error { return h.savePlan(p, g) },
		hide: func(g *taskgraph.Graph) {
			h.planMu.Lock()
			a := slices.Clone(p.archived)
			h.planMu.Unlock()
			hideArchived(g, a)
		}}
	h.plan = p
	return p
}

// savePlan writes the sidecar; a session in memory keeps the plan there.
func (h *Harness) savePlan(p *planState, g taskgraph.Graph) error {
	if p.file == "" {
		return nil
	}
	h.planMu.Lock()
	d := planFileData{Graph: g, Mode: p.mode, Approved: p.approved, Archived: slices.Clone(p.archived), By: maps.Clone(p.by)}
	h.planMu.Unlock()
	b, err := json.MarshalIndent(d, "", " ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(PlanFile(p.file), append(b, '\n'), 0o600)
}

// planMemStore keeps a plan in memory, and hands it to save after each kept
// change (nil save: a session with no file). agentkit's taskgraph ships no
// store: the host provides it. One per session's plan, shared by every caller.
type planMemStore struct {
	mu sync.Mutex
	g  taskgraph.Graph
	// save writes the plan out. If it fails the change is undone.
	save func(g taskgraph.Graph) error
	// hide takes the archived nodes out of a copy View hands out; Update's
	// function still sees the whole graph. Nil: nothing is archived.
	hide func(g *taskgraph.Graph)
	// rev counts the kept changes that changed the graph (an archive changes
	// only the host's list, not the graph). A turn notes it as it begins, so
	// the idle suggestion call can tell whether the turn changed the plan
	// (suggestdone.go).
	rev int
}

// revNow is the store's revision.
func (s *planMemStore) revNow() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

func (s *planMemStore) View(context.Context) (taskgraph.Graph, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.g.Clone()
	if s.hide != nil {
		s.hide(&g)
	}
	return g, nil
}

func (s *planMemStore) Update(_ context.Context, fn func(g *taskgraph.Graph) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.g.Clone()
	if err := fn(&next); err != nil {
		return err
	}
	if s.save != nil {
		if err := s.save(next); err != nil {
			return err
		}
	}
	if !reflect.DeepEqual(s.g, next) {
		s.rev++
	}
	s.g = next
	return nil
}

// full is the whole graph, archived nodes too.
func (s *planMemStore) full() taskgraph.Graph {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.g.Clone()
}

// planStore is the tool's Store: the session's plan, wherever the session
// file now is, and a word to the UI after every change.
type planStore struct{ h *Harness }

func (s planStore) View(ctx context.Context) (taskgraph.Graph, error) {
	return s.h.planNow().store.View(ctx)
}

func (s planStore) Update(ctx context.Context, fn func(*taskgraph.Graph) error) error {
	if err := s.h.planNow().store.Update(ctx, fn); err != nil {
		return err
	}
	s.h.planChanged()
	return nil
}

// planChanged tells the UI the plan is different.
func (h *Harness) planChanged() {
	if h.cfg.OnPlan != nil {
		h.cfg.OnPlan()
	}
	// A child's row says when a node it owns is blocked (AgentInfo.Blocked),
	// so the list goes out again with the plan.
	if h.cfg.OnAgents != nil && len(h.agentList()) > 0 {
		h.agentsChanged()
	}
}

// planBlockedByAgent is the why of each child's blocked plan node, by agent
// number: the first one in plan order when a child has several. n is how
// many children there are; with none the plan is not read.
func (h *Harness) planBlockedByAgent(n int) map[int]string {
	if n == 0 {
		return nil
	}
	g, err := planStore{h}.View(context.Background())
	if err != nil {
		return nil
	}
	out := map[int]string{}
	for _, nd := range g.Nodes {
		k, ok := planAgentNum(nd.Owner)
		if !ok || nd.Status != taskgraph.Blocked || out[k] != "" {
			continue
		}
		why := strings.TrimSpace(nd.Why)
		if why == "" {
			why = "node " + nd.ID + " (no reason given)"
		}
		out[k] = why
	}
	return out
}

// planDesc is the root's plan_add description, in place of taskgraph's own:
// purpose first, then the mechanics (USER 2026-11-07: in 72 Terminal-Bench
// trials, 20 ran 60 or more rounds and none used the plan). The purpose is
// checkable: the plan is a sidecar (planNow), not entries, so recap and a
// fold never cut it; a fold is given it (foldTask) and each turn starts with
// its open nodes (planTurnLine).
const planDesc = "Add a node to the plan. The plan is what survives: recap and context folds do not cut it, and each turn " +
	"starts with its open nodes. Make nodes for work with several steps; a one-step task needs none. Keep it current: " +
	"add a node when work appears, plan_update it to doing when you begin, plan_close it when it is done. " +
	"needs: ids it waits on; the node is ready when they are done. A dropped node keeps its dependents waiting: " +
	"plan_add a node with replaces, then plan_update their needs."

// planNote is the interactive part: the person. Left out under
// --non-interactive, where no one reads or edits the plan. Plan mode is not
// here: it can change mid-session, and the tool definition must not (the
// prompt cache). The gate's refusal (withPlanGate) says what to do.
const planNote = "The user can read and edit the plan. " +
	"When the user asks about Y while you do X, stop and decide. If Y changes X, plan_update X or replace it. If Y is separate, plan_add Y, then finish or park X. Never drop X or ignore Y without saying so. If unclear, ask."

// planDescFor is the plan_add description for this session. It depends only on
// Config.NonInteractive, which a session never changes, so the tool def is
// the same on every request (the provider's prompt cache).
func planDescFor(nonInteractive bool) string {
	if nonInteractive {
		return planDesc
	}
	return planDesc + " " + planNote
}

// withPlan adds the plan tools to the dispatcher. onCall hears every plan
// call and its result. An argument with a tool call written as text is
// refused: the plan's text is shown to the person and in the turn-end check
// (textcall.go).
func withPlan(inner agent.ToolDispatcher, tg *taskgraph.Tools, st taskgraph.Store, onCall func(string, map[string]any, string)) agent.ToolDispatcher {
	plan := tg.Wrap(inner)
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if n := tc.Function.Name; tg.Has(n) {
			if what := argsMarkup(tc.Function.Arguments); what != "" {
				return llm.TextResult(fmt.Sprintf(textCallRefused, n, what)), nil
			}
		}
		if refusal := closeFromTodo(ctx, st, tc); refusal != "" {
			return llm.TextResult(refusal), nil
		}
		out, err := plan(ctx, tc)
		if onCall != nil && tg.Has(tc.Function.Name) {
			var a map[string]any
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &a)
			onCall(tc.Function.Name, a, out.Text)
		}
		return out, err
	}
}

// closeFromTodo makes plan_close done on a todo node start it first, as
// dunctl plan close does (leanctl.go): the model skipped plan_update doing 15
// times in the A2 and DS evals. A node that cannot start (a need is not
// done) is refused with the way out. "" lets the call go on. st nil: no help.
func closeFromTodo(ctx context.Context, st taskgraph.Store, tc llm.ToolCall) string {
	if st == nil || tc.Function.Name != taskgraph.ToolClose {
		return ""
	}
	var a struct{ ID, Outcome string }
	if json.Unmarshal([]byte(tc.Function.Arguments), &a) != nil || a.Outcome != "done" {
		return ""
	}
	g, err := st.View(ctx)
	if err != nil {
		return ""
	}
	n := g.Get(a.ID)
	if n == nil || n.Status != taskgraph.Todo {
		return ""
	}
	if ok, why := g.CanStart(a.ID); !ok {
		return fmt.Sprintf("ERROR: plan: node %s is todo and cannot start yet: %s. Do those first, then plan_update %s status doing, then plan_close it.",
			a.ID, strings.Join(why, "; "), a.ID)
	}
	if err := st.Update(ctx, func(g *taskgraph.Graph) error { return g.SetStatus(a.ID, taskgraph.Doing, "") }); err != nil {
		return "ERROR: plan: " + err.Error()
	}
	return ""
}

// closerModel is the model this harness's calls run on, for a node it closes
// (taskgraph.WithClosedBy): the session's own model for a root, and for a
// child the model it was spawned on. A /model switch restarts the engine
// (dund SwitchModel), so a harness never changes model; the tool call's ctx
// is not needed to tell. A child's Endpoint is the parent's unless the child
// is on another endpoint, so its ChildModel (set to its own model by
// childConfig) comes first.
func (h *Harness) closerModel(context.Context) string {
	if h.isChild() && h.cfg.ChildModel != "" {
		return h.cfg.ChildModel
	}
	return h.cfg.Endpoint.Model
}

// noteClosed records each node a tool call just made done, with the model
// that did it, in the stats ledger (StatsLedger.AppendClosed). A node closed
// before ClosedBy was kept, or by the host, has none and is not recorded.
func (h *Harness) noteClosed(cs []taskgraph.Change) {
	l := h.cfg.StatsLedger
	if l == nil {
		return
	}
	for _, c := range cs {
		if a := c.After; a != nil && a.Status == taskgraph.Done && a.ClosedBy != "" && (c.Before == nil || c.Before.Status != taskgraph.Done) {
			_ = l.AppendClosed(h.sessionName(), a.ClosedBy, time.Now())
		}
	}
}

// planTools is the plan tools for a root session.
func (h *Harness) planTools() *taskgraph.Tools {
	return taskgraph.New(planStore{h}, "",
		taskgraph.WithClosedBy(h.closerModel),
		taskgraph.WithOnChange(func(_ context.Context, _ string, cs []taskgraph.Change) {
			h.noteClosed(cs)    // the closed column of /usage (roundstats.go)
			h.planMoved(cs)     // the stall window (plannudge.go)
			h.ledgerTouched(cs) // which ask the turn worked on (asks.go)
			h.planTell(cs, "the main agent", "")
		}))
}

// planDefs is the plan tools' defs for a root session: agentkit's, with
// plan_add's description replaced by planDescFor.
func (h *Harness) planDefs(tg *taskgraph.Tools) []llm.ToolDef {
	defs := tg.Defs()
	for i := range defs {
		if defs[i].Function.Name == taskgraph.ToolAdd {
			defs[i].Function.Description = planDescFor(h.cfg.NonInteractive)
		}
	}
	return defs
}

// planTell routes a kept change to the owners it names, without the actor
// (taskgraph.Change.Tell); who is the actor, in words. Owner "" is this
// session's main agent: it hears the board as it stands now, ONE aside keyed
// "plan" that every change replaces, never a pile of change notes
// (docs/attention.md, "The plan board"). note is an EVENT the board cannot
// show, said once beside it: the user's edit, or a drop and what waits on it
// (a dropped node only disappears from the board). "" adds nothing. A child
// that owns a changed node hears which nodes and who changed them, inside its
// running turn or at its next one.
func (h *Harness) planTell(cs []taskgraph.Change, who, note string) {
	h.planTellKeyed(cs, who, note, "")
}

// planTellKeyed is planTell with the event note keyed: a later edit of the same
// node and field replaces the queued one instead of piling on it.
func (h *Harness) planTellKeyed(cs []taskgraph.Change, who, note, key string) {
	main, kids := false, map[int][]string{}
	for _, c := range cs {
		for _, o := range c.Tell {
			if o == "" {
				main = true
			} else if k, _, ok := planChildNum(o); ok && !slices.Contains(kids[k], c.ID) {
				kids[k] = append(kids[k], c.ID)
			}
		}
	}
	if main {
		h.planBoard()
		if note != "" {
			h.AsideWith(note, AsideOpts{Key: key})
		}
	}
	for k, ids := range kids {
		if sa := h.agentByID(k); sa != nil {
			if child := sa.harness(); child != nil {
				show := "plan_show has them"
				if child.cfg.Lean {
					show = "$DUN_PLAN has them"
				}
				child.Say(fmt.Sprintf("[control/plan] %s changed plan node(s) %s, which you own. "+
					"%s as they are now; carry on to match.", who, strings.Join(ids, ", "), show))
			}
		}
	}
}

// ── the turn's line ─────────────────────────────────────────────────────

// planTurnLine puts the plan's brief in the conversation as the next turn
// begins, when the plan has open nodes. It is an aside, so it rides that turn
// at the tail of the conversation and never disturbs the cached prefix, and
// it is read fresh after a fold.
//
// WHEN, because a line per tool result would cost far more than it says: once
// at the start of each turn (user message, wake, loop run). Within a turn the
// model's own plan calls already answer with the node touched and what is
// ready, and a change the person makes mid-turn arrives as its own note
// (planTold). So it is at most five short lines per turn and none while
// nothing is open.
// planOpen is the plan's open work in a few short lines, "" with none: what
// a fold is told the session is for (fold.go).
func (h *Harness) planOpen() string {
	g, err := planStore{h}.View(context.Background())
	if err != nil {
		return ""
	}
	return g.Brief("")
}

// PlanBrief is a session's plan brief read from its sidecar, for dund's peer
// list (what another session is doing); "" with no plan.
func PlanBrief(sessionFile string) string {
	b, err := os.ReadFile(PlanFile(sessionFile))
	if err != nil {
		return ""
	}
	var d planFileData
	if json.Unmarshal(b, &d) != nil {
		return ""
	}
	hideArchived(&d.Graph, d.Archived)
	return d.Graph.Brief("")
}

func (h *Harness) planTurnLine() {
	if h.isChild() {
		return
	}
	h.asksTurnLine() // the open asks, beside the plan (asktool.go)
	if !h.nudgeOn(nudgePlanLine) {
		return
	}
	if line := h.planOpen(); line != "" {
		h.fired(nudgePlanLine)
		h.AsideWith("[plan] "+line, AsideOpts{Key: "plan"})
	}
}

// planBoard queues the current board for the main agent, replacing the one
// still queued. With nothing open it says so: a board that silently kept the
// earlier text would show nodes that are done.
func (h *Harness) planBoard() {
	if !h.nudgeOn(nudgePlanLine) {
		return
	}
	h.fired(nudgePlanLine)
	line := h.planOpen()
	if line == "" {
		line = "no open items."
	}
	h.AsideWith("[plan] "+line, AsideOpts{Key: "plan"})
}

// ── plan mode ───────────────────────────────────────────────────────────

// planLocked reports whether plan mode refuses workspace changes now.
func (h *Harness) planLocked() bool {
	p := h.planNow()
	h.planMu.Lock()
	defer h.planMu.Unlock()
	return p.mode && !p.approved
}

// writeVerb finds an MCP tool's name saying it changes something. A guess:
// MCP tools do not say whether they are read-only.
var writeVerb = regexp.MustCompile(`(?i)(^|_|-)(write|edit|delete|remove|rename|move|create|apply|commit|push|exec|run|replace|insert|patch|install|kill|format|fix|refactor)(_|-|$)`)

// changesWorkspace reports whether a tool changes the workspace or reaches
// beyond the session, which plan mode refuses until the plan is approved.
// server is the MCP server a tool is from, "" for dun's own.
//
// Refused: exec (a command cannot be told read-only), the file tools that
// write (edit, write, delete, move), agent (a sub-agent has them all), mount,
// loop_ctl (schedules runs of its own), dun_msg (acts in another session),
// every tool of the shell server, and an MCP tool whose name has a write verb.
// Allowed: file read, grep and list, plan, ask_user,
// recap, skill, memory, jobs, tell_parent, dun_list, and the other MCP tools.
func changesWorkspace(name, server string) bool {
	switch name {
	case "exec", "agent", "mount", "loop_ctl", "dun_msg":
		return true
	case "file_edit", "file_write", "file_delete", "file_move":
		return true
	}
	if server == "" {
		return false
	}
	if server == mcpserver.ServerShell {
		return true
	}
	bare := name
	if i := strings.LastIndex(name, "__"); i >= 0 {
		bare = name[i+2:]
	}
	return writeVerb.MatchString(bare)
}

// withPlanGate refuses the calls changesWorkspace names while plan mode is
// on and the plan is not approved. The refusal is a result the model reads,
// and says what to do.
func withPlanGate(inner agent.ToolDispatcher, h *Harness, serverOf map[string]string) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if n := tc.Function.Name; changesWorkspace(n, serverOf[n]) && h.planLocked() {
			return llm.TextResult("ERROR: plan mode is on and the plan is not approved, so " + n + " is refused: it changes things. " +
				"Write the plan with plan_add (nodes with done_when), tell the user, and wait for them to run /plan approve. " +
				"Reading, searching and the plan tools work meanwhile."), nil
		}
		return inner(ctx, tc)
	}
}

// ── the person's side ───────────────────────────────────────────────────

// PlanRow is one row of the plan as a tree, for a screen.
type PlanRow struct {
	ID, Title, Details, Status, DoneWhen, Owner, Why, Account, Replaces string
	Needs, Waiting                                                      []string
	Depth                                                               int
	// Repeat: the node shows under another of its parents as well; this row
	// only points at it.
	Repeat bool
	// Ready: it can start now (the graph's own answer).
	Ready bool
	// By: who wrote it when not the agent: planBySuggest, or "".
	By string
	// Ask: the number of the ask the node serves (asktool.go), 0 for none.
	Ask int
}

// PlanSnapshot is the plan for a screen.
type PlanSnapshot struct {
	Mode, Approved bool
	Rows           []PlanRow
	Total, Done    int
	// Asks and Intake: the asks ledger (asktool.go), for the screens' ask
	// list; Intake nil with none.
	Asks   []PlanAsk
	Intake *PlanIntake
}

// Plan is the session's plan as the tree a person reads.
func (h *Harness) Plan() PlanSnapshot {
	p := h.planNow()
	g, _ := p.store.View(context.Background())
	h.planMu.Lock()
	s := PlanSnapshot{Mode: p.mode, Approved: p.approved, Total: len(g.Nodes)}
	by := maps.Clone(p.by)
	h.planMu.Unlock()
	for _, n := range g.Nodes {
		if n.Status == taskgraph.Done {
			s.Done++
		}
	}
	var serves map[string]int
	s.Asks, s.Intake, serves = h.asksView()
	for _, r := range g.Tree() {
		n := r.Node
		ready, _ := g.CanStart(n.ID)
		row := PlanRow{ID: n.ID, Title: n.Title, Details: n.Details, Status: string(n.Status), DoneWhen: n.DoneWhen, Owner: n.Owner,
			Why: n.Why, Account: n.Account, Replaces: n.Replaces, Needs: n.Needs,
			Depth: r.Depth, Repeat: r.Repeat, Ready: ready, By: by[n.ID], Ask: serves[n.ID]}
		if n.Status == taskgraph.Todo {
			row.Waiting = g.Waiting(n.ID)
		}
		s.Rows = append(s.Rows, row)
	}
	return s
}

// PlanCmd runs a /plan action other than the screen: "" (the plan as text),
// "mode [on|off]", "approve", "edit <id> title|details <text>", "drop <id>
// [why]". What the person changes reaches the model as a note: the approval
// wakes it (it was told to wait), the rest ride its next turn.
func (h *Harness) PlanCmd(ctx context.Context, action string) (string, error) {
	verb, rest, _ := strings.Cut(strings.TrimSpace(action), " ")
	rest = strings.TrimSpace(rest)
	p := h.planNow()
	switch strings.ToLower(verb) {
	case "", "view":
		g, _ := p.store.View(ctx)
		h.planMu.Lock()
		by := maps.Clone(p.by)
		h.planMu.Unlock()
		return planListBy(g.List(), by) + h.planModeSuffix(p), nil
	case "mode":
		switch strings.ToLower(rest) {
		case "":
			return "plan mode: " + h.planModeWord(p), nil
		case "on", "off":
			on := strings.EqualFold(rest, "on")
			h.planMu.Lock()
			if on && !p.mode {
				p.approved = false
			}
			p.mode = on
			h.planMu.Unlock()
			if err := p.store.Update(ctx, func(*taskgraph.Graph) error { return nil }); err != nil { // writes the flags
				return "", err
			}
			h.planChanged()
			if on {
				return "plan mode: on · the model plans first; /plan approve lets it change things", nil
			}
			return "plan mode: off", nil
		}
		return "", fmt.Errorf("usage: /plan mode on|off")
	case "approve":
		g, _ := p.store.View(ctx)
		if len(g.Nodes) == 0 {
			return "", fmt.Errorf("the plan is empty: nothing to approve")
		}
		h.planMu.Lock()
		p.approved = true
		h.planMu.Unlock()
		if err := p.store.Update(ctx, func(*taskgraph.Graph) error { return nil }); err != nil {
			return "", err
		}
		h.planChanged()
		h.Notify("[control/plan] The user approved the plan. You may change files and run commands now; work the ready nodes.")
		return "plan approved", nil
	case "edit":
		id, tail, _ := strings.Cut(rest, " ")
		field, text, _ := strings.Cut(strings.TrimSpace(tail), " ")
		text = strings.TrimSpace(text)
		if id == "" || text == "" || (field != "title" && field != "details") {
			return "", fmt.Errorf("usage: /plan edit <id> title|details <text>")
		}
		patch := taskgraph.Patch{}
		if field == "title" {
			patch.Title = &text
		} else {
			patch.Details = &text
		}
		cs, err := taskgraph.Apply(ctx, p.store, planActorUser, func(g *taskgraph.Graph) error { return g.Update(id, patch) })
		if err != nil {
			return "", err
		}
		h.planChanged()
		h.planTellKeyed(cs, "the user", fmt.Sprintf("[control/plan] The user changed node %s's %s to: %s", id, field, text), "plan-edit:"+id+":"+field)
		return fmt.Sprintf("node %s: %s set", id, field), nil
	case "drop":
		id, why, _ := strings.Cut(rest, " ")
		if id == "" {
			return "", fmt.Errorf("usage: /plan drop <id> [why]")
		}
		if why = strings.TrimSpace(why); why == "" {
			why = "dropped by the user"
		}
		var waiting int
		cs, err := taskgraph.Apply(ctx, p.store, planActorUser, func(g *taskgraph.Graph) error {
			if err := g.SetStatus(id, taskgraph.Dropped, why); err != nil {
				return err
			}
			waiting = len(g.Dependents(id))
			return nil
		})
		if err != nil {
			return "", err
		}
		h.planChanged()
		note := "[control/plan] The user dropped node " + id + " (" + why + ")."
		if waiting > 0 {
			note += " " + strconv.Itoa(waiting) + " node(s) wait on it: replace it (a node with replaces " + id + ") and update their needs."
		}
		h.planTellKeyed(cs, "the user", note, "plan-drop:"+id)
		return "node " + id + " dropped", nil
	case "clear":
		return h.planClear(ctx)
	case "unarchive":
		h.planMu.Lock()
		prev := p.archived
		p.archived = nil
		h.planMu.Unlock()
		n := len(prev)
		if n == 0 {
			return "nothing is archived", nil
		}
		if err := p.store.Update(ctx, func(*taskgraph.Graph) error { return nil }); err != nil {
			h.planMu.Lock()
			p.archived = prev // not saved: memory keeps what the file has
			h.planMu.Unlock()
			return "", err
		}
		h.planChanged()
		return fmt.Sprintf("unarchived %s", textfmt.Plural(n, "node")), nil
	case "tell":
		id, text, _ := strings.Cut(rest, " ")
		if id == "" || strings.TrimSpace(text) == "" {
			return "", fmt.Errorf("usage: /plan tell <id> <what to change>")
		}
		return h.planTellOwner(id, strings.TrimSpace(text))
	}
	return "", fmt.Errorf("usage: /plan [mode on|off | approve | edit <id> title|details <text> | drop <id> [why] | tell <id> <text> | clear | unarchive]")
}

// planClear archives every finished tree: a connected component of the graph
// (edges either way) whose nodes are all done or dropped. The nodes stay in the
// graph, so edges hold; hideArchived leaves them out of every view. A component
// with any open node is left whole.
func (h *Harness) planClear(ctx context.Context) (string, error) {
	trees, nodes, err := h.planArchive(ctx)
	if err != nil {
		return "", err
	}
	if trees == 0 {
		return "no finished trees to archive", nil
	}
	return fmt.Sprintf("archived %s · %s (/plan unarchive brings them back)", textfmt.Plural(trees, "tree"), textfmt.Plural(nodes, "node")), nil
}

// planAutoArchive runs where a turn the person started begins: the trees
// finished by now are archived, so a long session does not pile up nodes. One
// that finished during the previous turn was shown through it. A sub-agent's
// turn never does this.
func (h *Harness) planAutoArchive(ctx context.Context) {
	if h.isChild() {
		return
	}
	if g, _ := h.planNow().store.View(ctx); len(g.Nodes) == 0 {
		return // nothing shown, nothing to archive; no sidecar for a plain chat
	}
	trees, nodes, err := h.planArchive(ctx)
	if err != nil {
		log.Printf("dun: plan: auto-archive: %v", err)
		return
	}
	if trees > 0 && h.cfg.OnPlanNote != nil {
		h.cfg.OnPlanNote(fmt.Sprintf("archived %s · %s", textfmt.Plural(trees, "tree"), textfmt.Plural(nodes, "node")))
	}
}

// planArchive is the archive behind /plan clear and planAutoArchive: how many
// trees and nodes it set aside.
func (h *Harness) planArchive(ctx context.Context) (trees, nodes int, err error) {
	p := h.planNow()
	h.planMu.Lock()
	prev := slices.Clone(p.archived)
	h.planMu.Unlock()
	err = p.store.Update(ctx, func(g *taskgraph.Graph) error {
		trees, nodes = 0, 0
		h.planMu.Lock()
		defer h.planMu.Unlock()
		p.archived = slices.Clone(prev)
		old := map[string]bool{}
		for _, id := range p.archived {
			old[id] = true
		}
		comp := map[string]int{}
		for _, n := range g.Nodes {
			comp[n.ID] = -1
		}
		var members [][]*taskgraph.Node
		for _, n := range g.Nodes {
			if comp[n.ID] >= 0 {
				continue
			}
			c := len(members)
			members = append(members, nil)
			stack := []*taskgraph.Node{n}
			comp[n.ID] = c
			for len(stack) > 0 {
				x := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				members[c] = append(members[c], x)
				next := g.Dependents(x.ID)
				for _, d := range x.Needs {
					if y := g.Get(d); y != nil {
						next = append(next, y)
					}
				}
				for _, y := range next {
					if comp[y.ID] < 0 {
						comp[y.ID] = c
						stack = append(stack, y)
					}
				}
			}
		}
		for _, ms := range members {
			fresh := 0
			finished := true
			for _, n := range ms {
				if n.Status != taskgraph.Done && n.Status != taskgraph.Dropped {
					finished = false
					break
				}
				if !old[n.ID] {
					fresh++
				}
			}
			if !finished || fresh == 0 {
				continue
			}
			for _, n := range ms {
				if !old[n.ID] {
					p.archived = append(p.archived, n.ID)
				}
			}
			trees++
			nodes += fresh
		}
		return nil
	})
	if err != nil {
		h.planMu.Lock()
		p.archived = prev // not saved: memory keeps what the file has
		h.planMu.Unlock()
		return 0, 0, err
	}
	if trees > 0 {
		h.planChanged()
	}
	return trees, nodes, err
}

// planTellOwner hands what the person said about node id to whoever owns it,
// to change the plan to match — not a direct edit (USER 2026-11-05: "Decide
// x" nodes want "it's this way", and the owner should make the change). The
// main agent is told as /plan approve tells it (a notification, which wakes
// it); a child, inside its running turn (its run continues for it) or as its
// next run. A node whose child is gone, stopped or dismissed goes to the main
// agent: no one else can act on it.
func (h *Harness) planTellOwner(id, text string) (string, error) {
	g, _ := h.planNow().store.View(context.Background())
	n := g.Get(id)
	if n == nil {
		return "", fmt.Errorf("no plan node %s", id)
	}
	msg := fmt.Sprintf("[control/plan] The user, about plan node %s (%q): %s\n"+
		"Change the plan to match with the plan tools (this node, or the nodes under it), then carry on.", id, n.Title, text)
	if h.cfg.Lean {
		msg = fmt.Sprintf("[control/plan] The user, about plan step %s (%q): %s\n"+
			"Change the plan to match (write $DUN_PLAN, or dunctl plan), then carry on.", id, n.Title, text)
	}
	k, lean, isAgent := planChildNum(n.Owner)
	cmsg := msg // the child's
	if lean {
		cmsg = fmt.Sprintf("[control/plan] The user, about step %s (%q), which you work: %s\n"+
			"Work to it. Your step's details in $DUN_PLAN are yours to change; for anything else, say so in your report "+
			"or ask with dunctl ask \"<question>\".", id, n.Title, text)
	}
	var sa *subAgent
	var child *Harness
	if isAgent {
		if sa = h.agentByID(k); sa != nil {
			child = sa.harness()
		}
	}
	if child == nil {
		h.Notify(msg)
		if isAgent {
			return fmt.Sprintf("told the main agent about node %s (agent #%d, its owner, is not running)", id, k), nil
		}
		return fmt.Sprintf("told the main agent about node %s", id), nil
	}
	if state, _, _, _ := sa.snapshot(); state == agentRunning {
		child.Say(cmsg)
		h.Aside(fmt.Sprintf("The user told agent #%d about plan node %s: %q.", k, id, oneLine(text, 300)))
		return fmt.Sprintf("told agent #%d about node %s (it is working; it reads this in its turn)", k, id), nil
	}
	out := h.AgentTell(k, cmsg)
	if !strings.HasPrefix(out, "Told agent") {
		return "", fmt.Errorf("%s", out)
	}
	return fmt.Sprintf("told agent #%d about node %s", k, id), nil
}

// planActorUser is the person, as an actor in taskgraph.Apply: never an owner,
// so a change they make is told to every owner it touches.
const planActorUser = "user"

func (h *Harness) planModeWord(p *planState) string {
	h.planMu.Lock()
	defer h.planMu.Unlock()
	switch {
	case !p.mode:
		return "off"
	case p.approved:
		return "on, approved"
	}
	return "on, not approved"
}

func (h *Harness) planModeSuffix(p *planState) string {
	if w := h.planModeWord(p); w != "off" {
		return "\nplan mode: " + w
	}
	return ""
}

// ── nodes a child works ─────────────────────────────────────────────────

// The main agent hands out the plan breadth first (USER 2026-11-06): only a
// ready node — todo, nobody's, every need done — goes to a child, and only
// that node, to a new child (agent's node) or an idle one (jobs' node). So no
// child waits on another's node; when a child's nodes are done, the main
// agent gives what became ready to the same children or to new ones. A
// child may hold several. It owes a publish for each — done with an account of
// what it found or made, or dropped with why — and a run that ends owing is
// reminded once (subAgent.work). Nodes it adds are its own, and owed too.
// Owning takes a node out of the main agent's ready list; dismissing the
// child gives back what it did not finish.

// planOwner is a child as a node's owner: "agent:N".
func planOwner(num int) string { return "agent:" + strconv.Itoa(num) }

// planChildNum is the child an owner names: "agent:N", or a lean step's
// "child N" (lean true).
func planChildNum(owner string) (num int, lean, ok bool) {
	if k, ok := leanOwnerNum(owner); ok {
		return k, true, true
	}
	k, ok := planAgentNum(owner)
	return k, false, ok
}

// planAgentNum is the child an owner names ("agent:N").
func planAgentNum(owner string) (int, bool) {
	n, ok := strings.CutPrefix(owner, "agent:")
	if !ok {
		return 0, false
	}
	k, err := strconv.Atoi(n)
	return k, err == nil && k > 0
}

// planFix is how to start a child when a call named no node it can have.
const planFix = `Add a node with plan_add({title, details, done_when}), then call agent({node:"<id>"}).`

// planCanAssign says why node id cannot go to a child, or nil. One node, one
// child: a node a child owns is refused until that child publishes it or is
// dismissed. A finished node is checked first: it keeps who did it.
func (h *Harness) planCanAssign(id string) error {
	if h.isChild() {
		return fmt.Errorf("a sub-agent has no plan of its own; only the main agent gives nodes to children")
	}
	g, _ := h.planNow().store.View(context.Background())
	n := g.Get(id)
	switch {
	case n == nil:
		return fmt.Errorf("no plan node %s. %s", id, planFix)
	case !planOpen(n):
		return fmt.Errorf("node %s is %s. %s", id, n.Status, planFix)
	case n.Owner != "":
		if k, ok := planAgentNum(n.Owner); ok {
			if sa := h.agentByID(k); sa != nil && !sa.isDismissed() {
				return fmt.Errorf("node %s already has a child, agent #%d; one child per node. Act on it with agent({id:%d}), "+
					"or add another node with plan", id, k, k)
			}
		}
		return fmt.Errorf("node %s already belongs to %s", id, n.Owner)
	case n.Status != taskgraph.Todo:
		return fmt.Errorf("node %s is %s; only a todo node can be given", id, n.Status)
	}
	if ok, _ := g.CanStart(id); !ok {
		return fmt.Errorf("node %s is not ready: it needs %s first. Give its needs out, or do them, and give it when they are done",
			id, strings.Join(n.Needs, ", "))
	}
	return nil
}

// planAssign gives node id, alone, to child num, and the child its plan tools.
func (h *Harness) planAssign(id string, num int) error {
	if err := h.planCanAssign(id); err != nil {
		return err
	}
	if err := h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		n := g.Get(id)
		if n == nil || n.Owner != "" {
			return fmt.Errorf("node %s was taken meanwhile", id)
		}
		n.Owner = planOwner(num)
		return nil
	}); err != nil {
		return err
	}
	h.planChanged()
	if sa := h.agentByID(num); sa != nil {
		if child := sa.harness(); child != nil {
			child.applyTools() // the plan tool, now that it owns a node
		}
	}
	return nil
}

// planSubtreeAssign gives child num the subtree of id: id plus its own
// dependents, the nodes that need it, transitively. A finished node is never
// re-owned — it keeps the agent that did it — so a finished node in the
// subtree is left as it is, and a finished root is refused. A node in the
// subtree with a live owner refuses the assign, naming that owner: a shared
// dependent is the seam where two branches' subtrees meet, and the branch
// that took it keeps it, so the other branch waits. The whole set is
// assigned in one store update.
func (h *Harness) planSubtreeAssign(id string, num int) error {
	if h.isChild() {
		return fmt.Errorf("a sub-agent has no plan of its own; only the main agent gives nodes to children")
	}
	g, _ := h.planNow().store.View(context.Background())
	root := g.Get(id)
	switch {
	case root == nil:
		return fmt.Errorf("no plan node %s. %s", id, planFix)
	case !planOpen(root):
		return fmt.Errorf("node %s is %s; it keeps the agent that did it. %s", id, root.Status, planFix)
	case root.Owner != "":
		return fmt.Errorf("node %s is owned by %s", id, root.Owner)
	}
	for _, n := range g.Subtree(id) {
		switch {
		case !planOpen(n):
			continue // a finished node keeps its owner
		case n.Owner == "" || n.Owner == planOwner(num):
			continue
		}
		if k, ok := planAgentNum(n.Owner); ok {
			if sa := h.agentByID(k); sa != nil && !sa.isDismissed() {
				return fmt.Errorf("node %s is owned by agent #%d; one child per node, and a shared dependent goes to one branch", n.ID, k)
			}
		}
		return fmt.Errorf("node %s is owned by %s", n.ID, n.Owner)
	}
	if err := h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		for _, n := range g.Subtree(id) {
			if planOpen(n) && n.Owner == "" {
				n.Owner = planOwner(num)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	h.planChanged()
	if sa := h.agentByID(num); sa != nil {
		if child := sa.harness(); child != nil {
			child.applyTools() // the plan tool, now that it owns nodes
		}
	}
	return nil
}

// giveNode gives ready node id to idle child num: what agent({id:N, node:})
// does. It returns the child's next message — the node's brief, then tell.
func (h *Harness) giveNode(num int, id, tell string) (string, error) {
	sa := h.agentByID(num)
	if sa == nil {
		return "", fmt.Errorf("no agent #%d", num)
	}
	switch state, _, _, _ := sa.snapshot(); {
	case state == agentRunning:
		return "", fmt.Errorf("agent #%d is still running; give it node %s once it reports, or start a new agent with agent(node:%q)", num, id, id)
	case sa.harness() == nil:
		return "", fmt.Errorf("agent #%d is %s; resume it first, or start a new agent with agent(node:%q)", num, state, id)
	}
	if err := h.planAssign(id, num); err != nil {
		return "", err
	}
	msg := "Work this plan node next." + h.planBrief(id)
	if tell = strings.TrimSpace(tell); tell != "" {
		msg += "\n\n" + tell
	}
	return msg, nil
}

// planBrief is what a child is told of a node it is given.
func (h *Harness) planBrief(id string) string {
	g, _ := h.planNow().store.View(context.Background())
	n := g.Get(id)
	if n == nil {
		return ""
	}
	b := fmt.Sprintf("\n\nYou own plan node %s: %s.", id, n.Title)
	if n.Details != "" {
		b += " Details: " + n.Details + "."
	}
	if n.DoneWhen != "" {
		b += " Done when: " + n.DoneWhen + "."
	}
	return b + " Publish it with plan_close when its work is done: done with an account of what you " +
		"found or made, or dropped with why. The main agent plans what follows from what you publish."
}

// planRelease gives back to the main agent the nodes child num owned and did
// not finish, so they return to its ready list instead of waiting on a child
// that is gone. Finished nodes keep their owner: who did them.
func (h *Harness) planRelease(num int) {
	owner, released := planOwner(num), false
	_ = h.planNow().store.Update(context.Background(), func(g *taskgraph.Graph) error {
		for _, n := range g.Nodes {
			if n.Owner == owner && planOpen(n) {
				n.Owner, released = "", true
			}
		}
		return nil
	})
	if released {
		h.planChanged()
	}
}

// planShouldRelease says whether node owner named by agent k should be
// released back to the main agent: the agent is gone (a crash between the
// spawn and the child being in the engine's agent list), dismissed, or
// stopped. A running or idle child keeps its nodes.
func (h *Harness) planShouldRelease(k int) bool {
	sa := h.agentByID(k)
	if sa == nil {
		return true
	}
	state, _, _, _ := sa.snapshot()
	switch state {
	case agentRunning, agentIdle:
		return false
	default:
		return true
	}
}

// planReleaseOrphans gives back the unfinished nodes of children this session
// no longer has, or has dismissed (a resume after a crash that kept no record
// of one). Called from restoreAgents; it does not release stopped agents,
// because a legacy import (leanFromLegacy) needs the owner intact to reset
// statuses. ReleaseOnView uses the extended condition for the TUI path.
func (h *Harness) planReleaseOrphans() {
	g, _ := h.planNow().store.View(context.Background())
	seen := map[int]bool{}
	for _, n := range g.Nodes {
		k, ok := planAgentNum(n.Owner)
		if !ok || seen[k] || !planOpen(n) {
			continue
		}
		seen[k] = true
		if sa := h.agentByID(k); sa == nil || sa.isDismissed() {
			h.planRelease(k)
		}
	}
}

// ReleaseOnView runs the extended release pass on the main agent's view of
// the plan: a node owned by a stopped, dismissed, or dead agent is offered to
// the main agent the moment it is looked at. It is a store mutation and must
// not be called from Plan() (a read path); the TUI's plan event handler calls
// it before reading.
func (h *Harness) ReleaseOnView() {
	if h.isChild() {
		return
	}
	g, _ := h.planNow().store.View(context.Background())
	seen := map[int]bool{}
	for _, n := range g.Nodes {
		k, ok := planAgentNum(n.Owner)
		if !ok || seen[k] || !planOpen(n) {
			continue
		}
		seen[k] = true
		if h.planShouldRelease(k) {
			h.planRelease(k)
		}
	}
}

// planOpen: not done and not dropped.
func planOpen(n *taskgraph.Node) bool {
	return n.Status != taskgraph.Done && n.Status != taskgraph.Dropped
}

// planOwns says whether owner owns any node of this session's plan.
func (h *Harness) planOwns(owner string) bool {
	g, _ := h.planNow().store.View(context.Background())
	for _, n := range g.Nodes {
		if n.Owner == owner {
			return true
		}
	}
	return false
}

// planOwed is the nodes owner has not published yet.
func (h *Harness) planOwed(owner string) []*taskgraph.Node {
	g, _ := h.planNow().store.View(context.Background())
	var out []*taskgraph.Node
	for _, n := range g.Nodes {
		if n.Owner == owner && planOpen(n) {
			out = append(out, n)
		}
	}
	return out
}

// childPlanNote is the child's plan tools' extra sentence, on plan_add only
// (childPlanDefs): taskgraph.WithNote would put it on plan_show too.
const childPlanNote = "This is your parent's plan. You own some of its nodes and may change, add under and " +
	"finish only those; the rest are shown so you can see what yours wait on and what waits on yours. " +
	"You owe a publish for each node you own: plan_close done with an account of what you found or made, or drop with why."

// childPlanDefs is tg's defs with childPlanNote on plan_add.
func childPlanDefs(tg *taskgraph.Tools) []llm.ToolDef {
	defs := tg.Defs()
	for i := range defs {
		if defs[i].Function.Name == taskgraph.ToolAdd {
			defs[i].Function.Description += " " + childPlanNote
		}
	}
	return defs
}

// childPlanTool is a child's plan tools: its parent's graph, as its owner
// ("agent:N"), changing only that owner's nodes. What it changes reaches the
// parent's screen at once; a publish (done or dropped) wakes the parent's
// main agent, with what became ready, and any other change rides its next turn.
func (h *Harness) childPlanTool() *taskgraph.Tools {
	parent, actor := h.cfg.Parent, planOwner(h.cfg.AgentID)
	return taskgraph.New(planStore{parent}, actor,
		taskgraph.WithMayChange(func(a string, n *taskgraph.Node) bool { return n != nil && n.Owner == a }),
		taskgraph.WithClosedBy(h.closerModel),
		taskgraph.WithOnChange(func(_ context.Context, _ string, cs []taskgraph.Change) {
			h.noteClosed(cs)
			parent.planFromChild(h.cfg.AgentID, cs)
		}))
}

// planAccountLine is a published node as the child's answer: the account of a
// done node, the reason of a dropped one.
func planAccountLine(n *taskgraph.Node) string {
	if n.Status == taskgraph.Dropped {
		return fmt.Sprintf("node %s dropped: %s", n.ID, n.Why)
	}
	return fmt.Sprintf("node %s done: %s", n.ID, n.Account)
}

// planFromChild tells the main agent what child num changed.
func (h *Harness) planFromChild(num int, cs []taskgraph.Change) {
	var ids, published, ready []string
	for _, c := range cs {
		if !slices.Contains(ids, c.ID) {
			ids = append(ids, c.ID)
		}
		if c.After != nil && !planOpen(c.After) && (c.Before == nil || planOpen(c.Before)) {
			published = append(published, fmt.Sprintf("%s %s", c.ID, c.After.Status))
			// The account is the child's answer (subAgent.account).
			if sa := h.agentByID(num); sa != nil {
				sa.addAccount(planAccountLine(c.After))
			}
		}
		if c.Ready && c.After != nil && c.After.Owner == "" {
			ready = append(ready, c.ID)
		}
	}
	h.ledgerTouched(cs)
	who := fmt.Sprintf("agent #%d", num)
	if len(published) == 0 {
		h.planTell(cs, who, "") // the board says it; a child's change is not news
		return
	}
	msg := fmt.Sprintf("[control/plan] %s published plan node(s) %s (plan_show with the id has the node).", who, strings.Join(published, ", "))
	if len(ready) > 0 {
		msg += " Now ready: " + strings.Join(ready, ", ") + " — give them to an idle agent (agent({id:N, node:…})), a new one (agent({node:…})), or do them."
	}
	h.planTell(cs, who, "")
	h.Notify(msg)
}
