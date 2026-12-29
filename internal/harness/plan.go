package harness

import (
	"context"
	"fmt"
	"log"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/textfmt"
)

// The task plan (docs/taskplan.md): the graph and its rules are agentkit's
// taskgraph; this file is what a session does with it, and the store.
//
//   - Stored in <session>.plan.json beside the session, so a plan survives a
//     resume and a fold; a session with no file keeps it in memory.
//     The sidecar is the conversation's (PlanFileForConversation): a
//     later conversation's is <session>.cN.plan.json, so a /clear
//     starts the successor with no plan and leaves the cleared
//     conversation's under its own id. Read on first use, and again
//     if the session's file or the conversation id changed (as the
//     the journal is).
//   - The model reaches it through the plan file and `dunctl plan`
//     (planfile.go); the tools that dispatched it (plan_add and the
//     rest) went with the legacy profile. Tests still build graphs with
//     taskgraph's Dispatch (planCall).
//   - A turn that begins while the plan has open nodes carries a short line
//     (planTurnLine).
//   - Plan mode (/plan mode on) went with the legacy profile; /plan mode
//     says so (PlanCmd).

// PlanFile is the session's plan sidecar (plansvc.SessionFile):
// the first conversation's.
func PlanFile(sessionFile string) string { return plansvc.SessionFile(sessionFile) }

// PlanFileForConversation is conversation conv's plan sidecar for a
// session file: the legacy PlanFile for the first conversation, a
// .cN sidecar for a later one (plansvc.SessionFileForConversation),
// so a cleared conversation's plan stays under its own id and the
// successor starts with none of its own.
func PlanFileForConversation(sessionFile, conv string) string {
	return plansvc.SessionFileForConversation(sessionFile, conv)
}

// PlanForConversation is the plan conversation conv of sessionFile
// stored, read from its own sidecar without touching the session's
// current plan; ok false when conv has no sidecar of its own (the
// successor of a clear, until it makes a plan).
func PlanForConversation(sessionFile, conv string) (taskgraph.Graph, bool) {
	d, ok := plansvc.ReadForConversation(sessionFile, conv)
	if !ok {
		return taskgraph.Graph{}, false
	}
	return d.Visible(), true
}

// planFileData is the sidecar's content (plansvc.Data: the graph, the
// host's two flags, the archived ids, who wrote a node).
type planFileData = plansvc.Data

// hideArchived takes the archived nodes out of g (plansvc.HideArchived).
func hideArchived(g *taskgraph.Graph, archived []string) { plansvc.HideArchived(g, archived) }

// planState is one conversation's plan in memory: the sidecar it was
// read for is that conversation's, so a /clear's bump of the
// conversation id loads a fresh, empty plan instead of offering the
// cleared conversation's to its successor.
type planState struct {
	store *plansvc.Mem
	file  string // the session file it was read for
	conv  string // the conversation it was read for
	// mode and approved: plan mode, and whether the person approved the
	// plan. Guarded by Harness.planMu.
	mode, approved bool
	// archived: ids /plan clear set aside. Guarded by Harness.planMu.
	archived []string
	// by: who wrote a node, when not the agent (planFileData.By). Guarded by
	// Harness.planMu.
	by map[string]string
}

// planNow is the current conversation's plan, read from its own
// sidecar on first use and again when the conversation id changes:
// a /clear bumps the id, and the successor's plan is its own (empty
// until it makes one), not the cleared conversation's.
func (h *Harness) planNow() *planState {
	h.planMu.Lock()
	defer h.planMu.Unlock()
	conv := h.ConversationID()
	if h.plan != nil && h.plan.file == h.cfg.SessionFile && h.plan.conv == conv {
		return h.plan
	}
	p := &planState{file: h.cfg.SessionFile, conv: conv}
	var g taskgraph.Graph
	if p.file != "" {
		if d, ok := plansvc.ReadForConversation(p.file, conv); ok {
			g, p.mode, p.approved, p.archived, p.by = d.Graph, d.Mode, d.Approved, d.Archived, d.By
		}
	}
	p.store = plansvc.NewMem(g, func(g taskgraph.Graph) error { return h.savePlan(p, g) },
		func(g *taskgraph.Graph) {
			h.planMu.Lock()
			a := slices.Clone(p.archived)
			h.planMu.Unlock()
			hideArchived(g, a)
		})
	// A step's time box follows each change (planfile box.go), on the
	// session's clock and its box.default.
	p.store.Stamp = func(prev, next *taskgraph.Graph) {
		planfile.StampBoxes(prev, next, h.deadlineNow(), h.boxDefault())
	}
	h.plan = p
	return p
}

// savePlan writes p's sidecar — the conversation p was read for, so a
// save made after a clear still lands in the cleared conversation's
// file, never the successor's. A session in memory keeps the plan there.
func (h *Harness) savePlan(p *planState, g taskgraph.Graph) error {
	if p.file == "" {
		return nil
	}
	h.planMu.Lock()
	d := planFileData{Graph: g, Mode: p.mode, Approved: p.approved, Archived: slices.Clone(p.archived), By: maps.Clone(p.by)}
	if plansvc.ConversationSuffix(p.conv) != "" {
		d.Conversation = p.conv
	}
	h.planMu.Unlock()
	return plansvc.WriteFile(PlanFileForConversation(p.file, p.conv), d)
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
	h.planOwnerCheck() // a spawned owner tells its originator (planspawn.go)
	if h.parent == nil {
		h.boxSync() // a timer at each running step's box end (box.go)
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
func PlanBrief(sessionFile string) string { return plansvc.Brief(PlanFile(sessionFile)) }

func (h *Harness) planTurnLine() {
	if h.isChild() {
		return
	}
	if !h.nudgeOn(nudgePlanLine) {
		return
	}
	if line := h.planOpen(); line != "" {
		h.fired(nudgePlanLine)
		h.AsideWith("[plan] "+line, AsideOpts{Key: "plan"})
	}
}

// ── plan mode ───────────────────────────────────────────────────────────

// writeVerb finds an MCP tool's name saying it changes something. A guess:
// MCP tools do not say whether they are read-only.
var writeVerb = regexp.MustCompile(`(?i)(^|_|-)(write|edit|delete|remove|rename|move|create|apply|commit|push|exec|run|replace|insert|patch|install|kill|format|fix|refactor)(_|-|$)`)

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
	// By: who wrote it when not the agent ("suggest", an older session's), or "".
	By string
	// BlockedBy and ReadyWhen: a blocked step's blocker fields (planfile).
	BlockedBy, ReadyWhen string
}

// PlanSnapshot is the plan for a screen.
type PlanSnapshot struct {
	Mode, Approved bool
	Rows           []PlanRow
	Total, Done    int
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
	for _, r := range g.Tree() {
		n := r.Node
		ready, _ := planfile.CanStart(&g, n.ID)
		row := PlanRow{ID: n.ID, Title: n.Title, Details: n.Details, Status: string(n.Status), DoneWhen: n.DoneWhen, Owner: n.Owner,
			Why: n.Why, Account: n.Account, Replaces: n.Replaces, Needs: n.Needs,
			Depth: r.Depth, Repeat: r.Repeat, Ready: ready, By: by[n.ID], BlockedBy: planfile.BlockedBy(n), ReadyWhen: planfile.ReadyWhen(n)}
		if n.Status == taskgraph.Todo {
			row.Waiting = planfile.Waiting(&g, n.ID)
		}
		s.Rows = append(s.Rows, row)
	}
	return s
}

// childPlan is a hosted sub-agent's plan: its spawning step and the
// nodes it owns in its parent's plan, in the parent's tree order. A
// brief child has no step and owns nothing yet, so its plan is empty:
// it never sees its parent's whole plan. The graph stays the root's;
// this is a view of it, scoped at read time.
func (h *Harness) childPlan() PlanSnapshot {
	r := h.root()
	if r == nil || r == h {
		return PlanSnapshot{Rows: []PlanRow{}}
	}
	p := r.planNow()
	g, _ := p.store.View(context.Background())
	r.planMu.Lock()
	s := PlanSnapshot{Mode: p.mode, Approved: p.approved}
	by := maps.Clone(p.by)
	r.planMu.Unlock()
	for _, tr := range g.Tree() {
		n := tr.Node
		if k, ok := planAgentNum(n.Owner); !ok || k != h.cfg.AgentID {
			continue
		}
		if n.Status == taskgraph.Done {
			s.Done++
		}
		s.Total++
		ready, _ := planfile.CanStart(&g, n.ID)
		row := PlanRow{ID: n.ID, Title: n.Title, Details: n.Details, Status: string(n.Status), DoneWhen: n.DoneWhen, Owner: n.Owner,
			Why: n.Why, Account: n.Account, Replaces: n.Replaces, Needs: n.Needs,
			Depth: tr.Depth, Repeat: tr.Repeat, Ready: ready, By: by[n.ID], BlockedBy: planfile.BlockedBy(n), ReadyWhen: planfile.ReadyWhen(n)}
		if n.Status == taskgraph.Todo {
			row.Waiting = planfile.Waiting(&g, n.ID)
		}
		s.Rows = append(s.Rows, row)
	}
	if s.Rows == nil {
		s.Rows = []PlanRow{}
	}
	return s
}

// ChildPlan is child n's own plan (its spawning step and owned nodes
// in this session's plan), for its session's /plan request. ok is
// false when n has no live harness.
func (h *Harness) ChildPlan(n int) (PlanSnapshot, bool) {
	sa := h.agentByID(n)
	if sa == nil || sa.harness() == nil {
		return PlanSnapshot{}, false
	}
	return sa.harness().childPlan(), true
}

// PlanCmd runs a /plan action other than the screen: "" (the plan as text),
// "tell <id> <text>", "clear", "unarchive". The plan's content changes in
// its file alone ($DUN_PLAN), so "edit" and "drop" answer that they were
// removed, as "mode" and "approve" (plan mode) do.
func (h *Harness) PlanCmd(ctx context.Context, action string) (string, error) {
	verb, rest, _ := strings.Cut(strings.TrimSpace(action), " ")
	rest = strings.TrimSpace(rest)
	p := h.planNow()
	switch strings.ToLower(verb) {
	case "", "view":
		g, _ := p.store.View(ctx)
		return g.List(), nil
	case "mode", "approve":
		return "plan mode was removed with the legacy profile: the plan is $DUN_PLAN, and the model asks before external effects", nil
	case "edit", "drop":
		return "", fmt.Errorf("/plan %s was removed: the plan is the file $DUN_PLAN (%s); edit it, or tell the step's owner (/plan tell <id> <text>)", verb, h.planPath())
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
	return "", fmt.Errorf("usage: /plan [tell <id> <text> | clear | unarchive]")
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
	msg := fmt.Sprintf("[control/plan] The user, about plan step %s (%q): %s\n"+
		"Change the plan to match (write $DUN_PLAN, or dunctl plan), then carry on.", id, n.Title, text)
	if kid, ok := ownerChild(n.Owner); ok {
		// A step's spawned child (6d): by the one message verb while it
		// works; one that reported, or is gone, leaves it to the main agent.
		if k := h.kidOn(id); k != nil && k.id == kid && h.msgChild(k, fmt.Sprintf("[control/plan] The user, about step %s (%q), which you work: %s\n"+
			"Work to it. What it changes in the step goes in your report; ask with dunctl ask \"<question>\".", id, n.Title, text)) {
			return fmt.Sprintf("told child %s about step %s", k.name, id), nil
		}
		h.Notify(msg)
		return fmt.Sprintf("told the main agent about node %s (its child is not reachable)", id), nil
	}
	k, stepChild, isAgent := planChildNum(n.Owner)
	cmsg := msg // the child's
	if stepChild {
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

// planChildNum is the child an owner names: "agent:N", or a plan step's
// "child N" (stepChild true).
func planChildNum(owner string) (num int, stepChild, ok bool) {
	if k, ok := ownerNum(owner); ok {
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
// of one). Called at Start (6e: no child runs in this engine); it does not
// release stopped agents.
// ReleaseOnView uses the extended condition for the TUI path.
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
