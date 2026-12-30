// Package hostmodel is the host's model (docs/model.md): the records of
// every chat, task and artifact, derived from what the host's sources
// hold (Derive), and sequenced for readers (Store) the way proto.Log
// sequences a session's events. It holds nothing of its own: a host (dund)
// gathers its sources' inputs and puts the derived records into a Store.
//
// Derive is the desk's derivation (desk/src/asks/model.ts: nodesOf,
// treesOf, asksOf, stateOf) moved to the host, so the desk draws and
// derives nothing; its tests are the desk's, ported (derive_test.go).
package hostmodel

import (
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/dun/proto"
)

// Options say whose model it is: the person it serves.
type Options struct {
	Person proto.Principal
}

// node is one session of a chain: its merged row, its plan when it has one.
type node struct {
	id     string
	row    *proto.ModelSession // nil: known only from its plan
	plan   *proto.OpenPlan
	done   bool // its plan is a finished one
	parent string
	cwd    string
	runs   bool // a source runs it: its State is the truth
}

func (n *node) state() string {
	if n.row == nil {
		return ""
	}
	return n.row.State
}

func (n *node) activity() string {
	if n.row == nil {
		return ""
	}
	return n.row.Activity
}

// busy: its turn runs. A source that runs it says so (State); a source that
// only sees it says so by its activity, used only when none runs it, so a
// lagging view never moves the state.
func (n *node) busy() bool {
	st := n.state()
	if st == proto.SessionBusy || st == proto.SessionAsking {
		return true
	}
	if n.row != nil && proto.AgentBusy(n.row.AgentState) {
		return true
	}
	if n.runs {
		return false
	}
	a := n.activity()
	return a == "working" || a == "plan-working"
}

// waiting: a request of a running turn waits on the person (the side bar's
// "waiting").
func (n *node) waiting() bool { return n.activity() == "waiting" }

// parentOf is a row's parent: its SpawnedBy (the person's "you" is none),
// else, for a row from a source older than SpawnedBy on every row, a
// hosted sub-agent's id's parent (proto.ParseChildSession).
func parentOf(id, spawnedBy string) string {
	if spawnedBy != "" {
		if spawnedBy == proto.PlanOwnerOf {
			return ""
		}
		return spawnedBy
	}
	p, _, _ := proto.ParseChildSession(id)
	return p
}

// hosted: id is an older engine's in-process sub-agent's (<parent>.<n>),
// whose engine was its parent's: a legacy row (6g).
func hosted(id string) bool {
	_, _, ok := proto.ParseChildSession(id)
	return ok
}

// mergeSessions folds every source's rows of one id into one, field by
// field: the first source (by name) with a field set gives it, and the run
// state is the running source's.
func mergeSessions(inputs map[string]proto.ModelInput) (map[string]*proto.ModelSession, map[string]bool) {
	names := sortedKeys(inputs)
	out := map[string]*proto.ModelSession{}
	runs := map[string]bool{}
	for _, src := range names {
		for _, r := range inputs[src].Sessions {
			r := r
			if r.ID == "" {
				continue
			}
			m := out[r.ID]
			if m == nil {
				cp := r
				out[r.ID] = &cp
				if r.Runs {
					runs[r.ID] = true
				}
				continue
			}
			fill := func(dst *string, v string) {
				if *dst == "" {
					*dst = v
				}
			}
			fill(&m.Agent, r.Agent)
			fill(&m.OpenID, r.OpenID)
			fill(&m.Workspace, r.Workspace)
			fill(&m.Title, r.Title)
			fill(&m.Prompt, r.Prompt)
			fill(&m.Last, r.Last)
			fill(&m.Activity, r.Activity)
			fill(&m.SpawnedBy, r.SpawnedBy)
			fill(&m.Outcome, r.Outcome)
			if r.Runs && !runs[r.ID] {
				m.State, m.AgentState, runs[r.ID] = r.State, r.AgentState, true
			} else if !runs[r.ID] {
				fill(&m.State, r.State)
				fill(&m.AgentState, r.AgentState)
			}
			if r.Updated.After(m.Updated) {
				m.Updated = r.Updated
			}
			if m.Archived == nil {
				m.Archived = r.Archived
			}
			if r.Attached && !m.Attached {
				// The side bar's facts come whole from the source that has
				// the session attached: an absent one there is none.
				m.Attached, m.Cost, m.Line, m.Next, m.Activity = true, r.Cost, r.Line, r.Next, r.Activity
			}
			m.Listed = m.Listed || r.Listed
			m.FactsOnly = m.FactsOnly && r.FactsOnly // another source's row of it decides
			m.Starting = m.Starting || r.Starting
			if r.Runs {
				m.Done = r.Done // the running source's, as its run state
			}
		}
	}
	return out, runs
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// nodesOf is every session the rows and plans name, each with its parent
// (model.ts nodesOf).
func nodesOf(rows map[string]*proto.ModelSession, runs map[string]bool, plans []proto.OpenPlan, finished map[string]bool) map[string]*node {
	out := map[string]*node{}
	for _, id := range sortedKeys(rows) {
		r := rows[id]
		if r.Listed {
			continue
		}
		n := &node{id: id, row: r, cwd: r.Workspace, runs: runs[id]}
		n.parent = parentOf(id, r.SpawnedBy)
		out[id] = n
	}
	for i := range plans {
		p := &plans[i]
		n := out[p.Session]
		if n == nil {
			n = &node{id: p.Session, cwd: p.Workspace}
			out[p.Session] = n
		}
		if n.plan != nil {
			continue // each session's plan once: the open one first
		}
		n.plan, n.done = p, finished[p.Session]
		if n.cwd == "" {
			n.cwd = p.Workspace
		}
		if n.parent == "" {
			n.parent = parentOf(p.Session, p.SpawnedBy)
		}
	}
	return out
}

// rootOf is n's chain's top; nil when its chain ends at a parent the host
// does not know (then it is no ask's), or loops.
func rootOf(nodes map[string]*node, n *node) *node {
	cur := n
	seen := map[string]bool{}
	for cur.parent != "" {
		if seen[cur.id] {
			return nil
		}
		seen[cur.id] = true
		up := nodes[cur.parent]
		if up == nil {
			return nil
		}
		cur = up
	}
	return cur
}

// treesOf is each root's tree, the root first, the rest by id.
func treesOf(nodes map[string]*node) map[string][]*node {
	out := map[string][]*node{}
	ids := sortedKeys(nodes)
	for _, id := range ids {
		if nodes[id].parent == "" {
			out[id] = []*node{nodes[id]}
		}
	}
	for _, id := range ids {
		n := nodes[id]
		if n.parent == "" {
			continue
		}
		if r := rootOf(nodes, n); r != nil {
			out[r.id] = append(out[r.id], n)
		}
	}
	return out
}

// onPerson: a blocked-by line that names the person (plans.ts onPerson).
func onPerson(by string) bool {
	switch strings.ToLower(strings.TrimSpace(by)) {
	case "you", "person", "the person", "user", "the user", "me":
		return true
	}
	return false
}

// MarkOf is how a step stands for the person (plans.ts markOf).
func MarkOf(s proto.OpenPlanStep) string {
	switch s.Status {
	case "done", "doing", "dropped":
		return s.Status
	case "blocked":
		if s.Ask != "" || onPerson(s.BlockedBy) || (s.BlockedBy == "" && !strings.HasPrefix(s.Owner, "child ")) {
			return "you"
		}
		return "other"
	}
	return "todo"
}

func isProposal(a proto.StepAsk) bool { return a.Kind == proto.AskApprove && len(a.Artifacts) > 0 }

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}

// need is one thing in an ask that waits on the person: an ask (a step's,
// or a live request), a step blocked on them with no ask, or one of their
// asks to check.
type need struct {
	ask   *proto.StepAsk
	live  *proto.ModelLive
	node  *node
	step  *proto.OpenPlanStep
	yours *proto.YourAsk
}

func (n need) id() string {
	switch {
	case n.ask != nil:
		return questionID(n.ask.ID)
	case n.live != nil:
		return liveID(n.live.ID)
	case n.step != nil:
		return taskID(n.node.id, n.step.ID)
	default:
		return requestID(n.yours.ID)
	}
}

// words is what it needs in a few words (model.ts needWords).
func (n need) words() string {
	switch {
	case n.yours != nil:
		if n.yours.Waiting != "" {
			return "answer"
		}
		return "check"
	case n.step != nil:
		return "answer"
	case n.live != nil:
		if n.live.Method == "elicitation/create" {
			return "answer"
		}
		return "allow"
	}
	a := n.ask
	if isProposal(*a) {
		if len(a.Artifacts) > 1 {
			return "review " + plural(len(a.Artifacts), "item")
		}
		return "approve"
	}
	switch a.Kind {
	case proto.AskApprove:
		return "approve"
	case proto.AskChoose:
		return "choose"
	}
	return "answer"
}

// dotOf is a your-ask's dot (yourasks.ts dotOf).
func dotOf(y proto.YourAsk) string {
	if y.Archived != nil {
		return ""
	}
	if y.Waiting != "" {
		return "you"
	}
	switch y.State {
	case proto.YoursWorking:
		return "working"
	case proto.YoursAnswered, proto.YoursDone:
		return "check"
	}
	return "heard"
}

func folderName(p string) string {
	p = strings.TrimRight(p, "/")
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

// stateOf is the ask's state, its signal (model.ts stateOf) and, when it is
// kept from Done by work it started, the path to that work (waitPath).
func stateOf(root *node, tree []*node, needs []need) (string, string, []string) {
	var steps []proto.OpenPlanStep
	if root.plan != nil {
		steps = root.plan.Steps
	}
	at, doing, open := -1, -1, -1
	for i, s := range steps {
		if at < 0 && MarkOf(s) == "you" {
			at = i
		}
		if doing < 0 && s.Status == "doing" {
			doing = i
		}
		if open < 0 && s.Status != "done" && s.Status != "dropped" {
			open = i
		}
	}
	cur := open
	if at >= 0 {
		cur = at
	} else if doing >= 0 {
		cur = doing
	}
	stepLine := ""
	if root.plan != nil && cur >= 0 {
		stepLine = "Step " + strconv.Itoa(cur+1) + " of " + strconv.Itoa(len(steps)) + " · " + steps[cur].Title
	}
	last := ""
	if root.row != nil {
		last = strings.TrimSpace(root.row.Last)
	}
	or := func(a, b string) string {
		if a != "" {
			return a
		}
		return b
	}
	waiting := false
	for _, n := range tree {
		waiting = waiting || n.waiting()
	}
	if len(needs) > 0 || waiting {
		return proto.AskNeeds, or(stepLine, last), nil
	}
	if root.row != nil && root.row.Archived != nil {
		return proto.AskDone, or(last, "closed"), nil
	}
	sub := false
	for _, n := range tree[1:] {
		if n.busy() {
			sub = true
		}
		if n.plan != nil && !n.done {
			for _, s := range n.plan.Steps {
				if s.Status == "doing" {
					sub = true
				}
			}
		}
	}
	if root.plan != nil && !root.done {
		if stepLine == "" && root.plan.Queued {
			return proto.AskWorking, "queued", nil
		}
		return proto.AskWorking, or(stepLine, last), nil
	}
	// What it started that is still at work, at any depth (phase e).
	path := waitPath(root, tree)
	if sub {
		if len(path) > 0 {
			return proto.AskWorking, waitLine(root, path), idsOf(path)
		}
		return proto.AskWorking, last, nil
	}
	if root.busy() && root.plan != nil {
		// Its plan is finished and a turn runs on (the step's last words
		// after an approval): it works; "planning" is a turn with no plan
		// yet. The desk's rule said planning, and the list read
		// needs, planning, done (docs/notes/asks-latency.md).
		return proto.AskWorking, last, nil
	}
	if root.busy() {
		if last != "" {
			return proto.AskPlanning, "Planning · " + last, nil
		}
		return proto.AskPlanning, "Planning", nil
	}
	if len(path) > 0 {
		return proto.AskWorking, waitLine(root, path), idsOf(path)
	}
	return proto.AskDone, last, nil
}

// lightOf is a chat's status light: its own run, its sub-agents', how it
// stands.
func lightOf(n *node, kids []*node, needs []need) proto.Light {
	l := proto.Light{Run: proto.RunIdle}
	switch {
	case n.waiting() || n.state() == proto.SessionAsking:
		l.Run = proto.RunAsking
	case n.busy():
		l.Run = proto.RunWorking
	case n.activity() == "stopped":
		l.Run = proto.RunStopped
	}
	if len(kids) > 0 {
		l.Subs = proto.RunIdle
		for _, k := range kids {
			if k.busy() {
				l.Subs = proto.RunWorking
			}
		}
	}
	switch {
	case len(needs) > 0:
		l.Outcome = proto.OutBlockedYou
	case n.plan != nil && n.done:
		l.Outcome = proto.OutDone
	case n.row != nil && n.row.Done && !n.busy(): // it reported, or its step ended it
		l.Outcome = proto.OutDone
	case n.plan != nil && slices.ContainsFunc(n.plan.Steps, func(s proto.OpenPlanStep) bool { return MarkOf(s) == "other" }):
		l.Outcome = proto.OutBlockedOther
	case n.activity() == "done":
		l.Outcome = proto.OutDone
	case n.activity() == "stopped":
		l.Outcome = proto.OutFailed
	}
	return l
}

// The record ids (docs/model.md "The envelope").
func taskID(chat, step string) string { return chat + "#" + step }
func planID(chat string) string       { return "plan:" + chat }
func questionID(ask string) string    { return "q:" + ask }
func liveID(id string) string {
	if strings.HasPrefix(id, "live:") {
		return id
	}
	return "live:" + id
}
func requestID(id string) string { return "req:" + id }
func fileID(ref string) string   { return "file:" + ref }

// absPath is p against dir when it is relative (model.ts abs).
func absPath(p, dir string) string {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") {
		return p
	}
	d := strings.TrimRight(dir, "/")
	if d == "" {
		return p
	}
	return d + "/" + strings.TrimPrefix(p, "./")
}

// sizeOf sizes a step ask (docs/model.md "The bodies"): the agent sizes
// its questions itself from phase 4.
func sizeOf(a proto.StepAsk) string {
	switch {
	case a.Budget:
		return proto.SizeInput
	case a.Kind == proto.AskApprove:
		return proto.SizeReview
	case a.Kind == proto.AskChoose:
		return proto.SizeDirection
	case len(a.Options) > 0:
		return proto.SizeDirection
	}
	return proto.SizeInput
}

func parseAt(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// Derive is the records of every source's input together (docs/model.md
// "One model per host, in dund"), in id order. Version, By and At are the
// Store's to fill; Derive sets By to the record's owner, its maker.
func Derive(inputs map[string]proto.ModelInput, o Options) []proto.Record {
	person := o.Person
	if person.IsZero() {
		person = proto.PersonPrincipal(proto.PersonYou)
	}
	rows, runs := mergeSessions(inputs)
	listedBy := map[string]int{} // how many sources list a session
	for _, in := range inputs {
		seen := map[string]bool{}
		for _, r := range in.Sessions {
			if r.ID != "" && !seen[r.ID] {
				seen[r.ID] = true
				listedBy[r.ID]++
			}
		}
	}
	var plans []proto.OpenPlan
	finished := map[string]bool{}
	var asks, closed []proto.StepAsk
	var yours []proto.YourAsk
	var live []proto.ModelLive
	loops := map[string][]proto.ChatLoop{} // by session
	srcOf := map[string]string{}           // a session's source, for its records
	agent := ""
	for _, src := range sortedKeys(inputs) {
		in := inputs[src]
		if agent == "" {
			agent = in.Agent
		}
		for _, r := range in.Sessions {
			if _, ok := srcOf[r.ID]; !ok {
				srcOf[r.ID] = src
			}
		}
		for _, p := range in.Listing.Plans {
			plans = append(plans, p)
			if _, ok := srcOf[p.Session]; !ok {
				srcOf[p.Session] = src
			}
		}
		for _, p := range in.Listing.Finished {
			if !finished[p.Session] && !slices.ContainsFunc(plans, func(q proto.OpenPlan) bool { return q.Session == p.Session }) {
				finished[p.Session] = true
				plans = append(plans, p)
				if _, ok := srcOf[p.Session]; !ok {
					srcOf[p.Session] = src
				}
			}
		}
		asks = append(asks, in.Listing.Asks...)
		closed = append(closed, in.Listing.Closed...)
		yours = append(yours, in.Yours...)
		live = append(live, in.Live...)
		for _, l := range in.Loops {
			loops[l.Session] = append(loops[l.Session], l.ChatLoop)
		}
	}
	asks = uniqAsks(asks)
	closed = slices.DeleteFunc(uniqAsks(closed), func(c proto.StepAsk) bool {
		return slices.ContainsFunc(asks, func(a proto.StepAsk) bool { return a.ID == c.ID })
	})
	nodes := nodesOf(rows, runs, plans, finished)
	trees := treesOf(nodes)
	kidsOf := map[string][]*node{}
	for _, id := range sortedKeys(nodes) {
		if p := nodes[id].parent; p != "" {
			kidsOf[p] = append(kidsOf[p], nodes[id])
		}
	}
	var out []proto.Record
	put := func(r proto.Record) {
		if r.By.IsZero() {
			r.By = r.Owner
		}
		out = append(out, r)
	}
	srcFor := func(id string) string {
		if s := srcOf[id]; s != "" {
			return s
		}
		return ""
	}
	// Each tree's needs, and every chat's own (for its light).
	ownNeeds := map[string][]need{}
	askView := map[string]*proto.AskView{}
	for _, rootID := range sortedKeys(trees) {
		tree := trees[rootID]
		root := tree[0]
		ids := map[string]bool{}
		for _, n := range tree {
			ids[n.id] = true
			if n.row != nil && n.row.OpenID != "" {
				ids[n.row.OpenID] = true
			}
		}
		var needs []need
		for i := range asks {
			// An ask that waits on a session (owner first: To set) needs that
			// session, not the person; it stays in asks, so its step is no
			// need either.
			if ids[asks[i].Session] && asks[i].To == "" {
				nd := need{ask: &asks[i], node: nodes[asks[i].Session]}
				needs = append(needs, nd)
				ownNeeds[asks[i].Session] = append(ownNeeds[asks[i].Session], nd)
			}
		}
		for i := range live {
			if ids[live[i].Session] {
				nd := need{live: &live[i]}
				needs = append(needs, nd)
				ownNeeds[live[i].Session] = append(ownNeeds[live[i].Session], nd)
			}
		}
		for _, n := range tree {
			if n.plan == nil {
				continue
			}
			for j := range n.plan.Steps {
				s := &n.plan.Steps[j]
				if MarkOf(*s) != "you" {
					continue
				}
				if slices.ContainsFunc(asks, func(a proto.StepAsk) bool { return a.Step == s.ID && a.Session == n.id }) {
					continue
				}
				nd := need{node: n, step: s}
				needs = append(needs, nd)
				ownNeeds[n.id] = append(ownNeeds[n.id], nd)
			}
		}
		for i := range yours {
			d := dotOf(yours[i])
			if ids[yours[i].Session] && (d == "you" || d == "check") {
				nd := need{yours: &yours[i]}
				needs = append(needs, nd)
				ownNeeds[yours[i].Session] = append(ownNeeds[yours[i].Session], nd)
			}
		}
		if root.row != nil && root.row.FactsOnly {
			continue // a chat for its side bar facts only: no ask (proto.ModelSession.FactsOnly)
		}
		if len(tree) == 1 && notAsked(root, needs) {
			continue // no ask until its first message (docs/product.md: an ask is a session "from its first message")
		}
		state, signal, waits := stateOf(root, tree, needs)
		v := &proto.AskView{State: state, Signal: signal, Waits: waits}
		for _, n := range tree {
			v.Tree = append(v.Tree, n.id)
		}
		for _, n := range needs {
			v.Needs = append(v.Needs, n.id())
		}
		if len(needs) > 0 {
			v.Need = needs[0].words()
			if len(needs) > 1 {
				v.Need += " · +" + strconv.Itoa(len(needs)-1)
			}
		}
		askView[rootID] = v
	}
	// The chats.
	for _, id := range sortedKeys(nodes) {
		n := nodes[id]
		c := proto.Chat{Cwd: n.cwd, Light: lightOf(n, kidsOf[id], ownNeeds[id]), Ask: askView[id]}
		if r := n.row; r != nil {
			c.Words = strings.TrimSpace(r.Prompt)
			c.Last = strings.TrimSpace(r.Last)
			c.Agent, c.OpenID, c.Updated, c.Archived = r.Agent, r.OpenID, r.Updated, r.Archived
			if c.OpenID == id {
				c.OpenID = ""
			}
			if r.Attached {
				c.Attached, c.Cost, c.Line, c.Activity, c.Next = true, r.Cost, r.Line, r.Activity, r.Next
			}
		}
		c.Loops = loops[id]
		if c.Agent == "" {
			c.Agent = agent
		}
		if n.plan != nil {
			c.Plan = planID(id)
			if c.Words == "" {
				c.Words = strings.TrimSpace(n.plan.Goal)
			}
			if c.Updated.IsZero() {
				c.Updated = parseAt(n.plan.At)
			}
		}
		c.Title = titleOf(n)
		if n.parent != "" {
			c.Parent = &proto.Ref{ID: n.parent}
			c.Spawned = !hosted(id) // for desks before v0.27 (proto.Chat.Spawned)
		}
		if v := c.Ask; v != nil {
			// An ask's time is its tree's newest.
			for _, m := range trees[id] {
				if m.row != nil && m.row.Updated.After(c.Updated) {
					c.Updated = m.row.Updated
				}
			}
		}
		owner := person
		put(proto.Record{ID: id, Type: proto.RecChat, Owner: owner, By: proto.AgentPrincipal(id), Source: srcFor(id), Body: proto.RecordBody(c),
			State: chatState(n, c, len(inputs) > 1 && listedBy[id] < 2)})
	}
	// The plans and their tasks, and the files they name.
	files := map[string]bool{}
	for _, id := range sortedKeys(nodes) {
		n := nodes[id]
		p := n.plan
		if p == nil {
			continue
		}
		pb := proto.PlanBody{Chat: id, Goal: p.Goal, Closed: p.Closed, Total: p.Total, Low: p.Low, Finished: n.done, Queued: p.Queued, Paused: p.Paused, Source: p}
		for _, s := range p.Steps {
			pb.Tasks = append(pb.Tasks, taskID(id, s.ID))
		}
		put(proto.Record{ID: planID(id), Type: proto.RecArtifact, Kind: proto.ArtPlan, Owner: proto.AgentPrincipal(id), Source: srcFor(id), Body: proto.RecordBody(pb)})
		for j := range p.Steps {
			s := p.Steps[j]
			mark := MarkOf(s)
			t := proto.Task{Plan: planID(id), Step: s.ID, Title: s.Title, Status: s.Status, Mark: mark, DoneWhen: s.DoneWhen,
				Needs: s.Needs, BlockedBy: s.BlockedBy, Owner: s.Owner, Files: s.Files, Result: s.Result, Started: s.Started, BoxAt: s.BoxAt, Priority: s.Priority, From: s.From, Source: &p.Steps[j]}
			for _, x := range s.XNeeds {
				t.XNeeds = append(t.XNeeds, x.Plan+"#"+x.Step)
			}
			owner := proto.AgentPrincipal(id)
			if c, ok := strings.CutPrefix(s.Owner, "child "); ok {
				t.Worker = id + "." + c // a legacy in-process child: <plan>.<n>
				if _, err := strconv.Atoi(c); err != nil {
					t.Worker = c // a step's spawned child (6d): its own session id
				}
			}
			for _, tr := range p.Tracked {
				if tr.Step == s.ID && tr.Worker != "" && tr.Worker != id {
					t.Worker = tr.Worker
				}
			}
			if t.Worker != "" {
				owner = proto.AgentPrincipal(t.Worker)
			}
			if mark == "you" {
				owner = person
			}
			put(proto.Record{ID: taskID(id, s.ID), Type: proto.RecTask, Owner: owner, By: proto.AgentPrincipal(id), Source: srcFor(id), Body: proto.RecordBody(t)})
			fileOwner := proto.AgentPrincipal(id)
			if t.Worker != "" {
				fileOwner = proto.AgentPrincipal(t.Worker)
			}
			refs := slices.Clone(s.Files)
			if s.Result != "" {
				refs = append(refs, s.Result)
			}
			for _, f := range refs {
				if strings.ContainsAny(f, "*?[]{}") || isVarPath(f) {
					continue
				}
				ref := absPath(f, p.Workspace)
				if files[ref] {
					continue
				}
				files[ref] = true
				title := f
				if f == s.Result {
					title = "report"
				}
				put(proto.Record{ID: fileID(ref), Type: proto.RecArtifact, Kind: proto.ArtFile, Owner: fileOwner, Source: srcFor(id),
					Body: proto.RecordBody(proto.ArtifactBody{Title: title, Ref: ref, Chat: fileOwner.ID, Task: taskID(id, s.ID)})})
			}
		}
	}
	// The questions: the open asks, the taken back ones, the live requests.
	for _, a := range append(slices.Clone(asks), closed...) {
		q := questionOf(a)
		owner := proto.AgentPrincipal(a.Session)
		put(proto.Record{ID: questionID(a.ID), Type: proto.RecArtifact, Kind: proto.ArtQuestion, Owner: owner, Source: srcFor(a.Session), Body: proto.RecordBody(q)})
	}
	for _, l := range live {
		size := proto.SizeReview
		need := "allow"
		if l.Method == "elicitation/create" {
			size, need = proto.SizeDetails, "answer"
		}
		q := proto.Question{Title: l.Question, Size: size, State: proto.QOpen, Asking: proto.MessageRef{Chat: l.Session}, Need: need, Live: l.Method, LiveRow: l.Row}
		put(proto.Record{ID: liveID(l.ID), Type: proto.RecArtifact, Kind: proto.ArtQuestion, Owner: proto.AgentPrincipal(l.Session), Source: srcFor(l.Session), Body: proto.RecordBody(q)})
	}
	for i := range yours {
		y := yours[i]
		b := proto.RequestBody{Title: y.Words, Chat: y.Session, State: y.State, Waiting: y.Waiting, Source: &yours[i]}
		put(proto.Record{ID: requestID(y.ID), Type: proto.RecArtifact, Kind: proto.ArtRequest, Owner: person, By: person, Source: srcFor(y.Session), Body: proto.RecordBody(b)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

var varPathRe = regexp.MustCompile(`(^|/)\$\w`)

// isVarPath: a path that names a variable ($DUN_PLAN), no file of its own.
func isVarPath(p string) bool { return varPathRe.MatchString(p) }

// titleOf is a chat's title: its own, unless that is only its folder's
// name (a session not titled yet), then its first words (model.ts asksOf).
func titleOf(n *node) string {
	title, prompt := "", ""
	if n.row != nil {
		title, prompt = n.row.Title, strings.TrimSpace(n.row.Prompt)
	}
	if title != "" && title != folderName(n.cwd) {
		return strings.TrimSpace(title)
	}
	if f := strings.Fields(prompt); len(f) > 0 {
		if len(f) > 8 {
			f = f[:8]
		}
		return strings.Join(f, " ")
	}
	if title != "" {
		return strings.TrimSpace(title)
	}
	if n.plan != nil && strings.TrimSpace(n.plan.Goal) != "" {
		return strings.TrimSpace(n.plan.Goal)
	}
	return folderName(n.cwd)
}

// questionOf is a step ask as a question (docs/model.md "The bodies").
func questionOf(a proto.StepAsk) proto.Question {
	q := proto.Question{Title: a.Question, Size: sizeOf(a), State: proto.QOpen, Asking: proto.MessageRef{Chat: a.Session},
		Context: a.Why, Recommend: a.Recommend, Need: need{ask: &a}.words()}
	if q.Title == "" {
		q.Title = a.StepTitle
	}
	if a.Step != "" && a.Step != proto.BudgetStep {
		q.Task = taskID(a.Session, a.Step)
	}
	switch a.Status {
	case "":
	case proto.AskDecided: // its asker closed it: decided for the person, its account the decision
		q.State, q.Size = proto.QDecided, proto.SizeDecided
		q.Answers = append(q.Answers, proto.QAnswer{Answer: a.Account, By: proto.AgentPrincipal(a.Session), At: parseAt(a.At)})
	default:
		q.State = proto.QWithdrawn
	}
	for _, o := range a.Options {
		q.Options = append(q.Options, proto.QOption{Label: o.Label, Detail: o.Detail})
	}
	for _, e := range a.Edits {
		if e.Kind == "withdrawn" {
			by := proto.AgentPrincipal(a.Session)
			if e.By == "person" {
				by = proto.PersonPrincipal(proto.PersonYou)
			}
			q.Answers = append(q.Answers, proto.QAnswer{Answer: "withdrawn", By: by, At: parseAt(e.At), Note: e.Reason})
		}
	}
	cp := a
	q.Ask = &cp
	return q
}

func uniqAsks(as []proto.StepAsk) []proto.StepAsk {
	seen := map[string]bool{}
	var out []proto.StepAsk
	for _, a := range as {
		if a.ID == "" || seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		out = append(out, a)
	}
	return out
}

// notAsked: a root session nothing has been asked in yet: no words, no
// title but its folder's, no plan, no turn, nothing waiting, not closed
// (and, its caller's, no chat under it). It is no ask (the desk's
// new ask shows its own row until the first message; a model that listed
// it drew it done, then planning).
// chatState is a chat record's state (docs/model.md "Pending and
// loading"): loading while its engine starts (the source that runs it says
// so), or, an ask's chat, while its words are not in: it has worked (a
// turn, a plan) but no source has said its words or title yet, and one
// source alone lists it while another reads logs (unread: the gateway has
// not read its log yet). Its title meanwhile is titleOf's, as ever; the
// state says it is not the last word.
func chatState(n *node, c proto.Chat, unread bool) string {
	r := n.row
	if r != nil && r.Starting {
		return proto.RecLoading
	}
	if c.Ask == nil || !unread || r == nil {
		return ""
	}
	titled := r.Title != "" && r.Title != folderName(n.cwd)
	if !titled && strings.TrimSpace(r.Prompt) == "" && (n.plan != nil || n.busy()) {
		return proto.RecLoading
	}
	return ""
}

func notAsked(root *node, needs []need) bool {
	if root.row == nil || root.plan != nil || len(needs) > 0 || root.busy() || root.waiting() {
		return false
	}
	r := root.row
	titled := r.Title != "" && r.Title != folderName(root.cwd)
	return !titled && strings.TrimSpace(r.Prompt) == "" && strings.TrimSpace(r.Last) == "" && r.Archived == nil
}

// A parent is not done while any node under it, at any depth, has normal
// work open (docs/product.md "Done is an act"; docs/notes/stream-children.md,
// phase e). Only a chat the tree's work started is counted on its own (a
// delegated owner, a stream the gateway started: spawned); a hosted
// sub-agent's work is its parent's steps, so it is walked through, not
// counted.

// openOwn: n's own work is open. Closed by the person, or its subproject
// done: no. With a plan: a normal-priority step not done or dropped (a
// low-priority one outlives it, C5). With none: its subproject's outcome
// is not done yet (none told, open, blocked); a row with no subproject
// state (a source from before, a session started for none) is not counted.
func openOwn(n *node) bool {
	if !spawnedNode(n) {
		return false
	}
	if n.row != nil && (n.row.Archived != nil || n.row.Outcome == proto.OutcomeDone) {
		return false
	}
	if n.plan != nil {
		if n.done {
			return false
		}
		return slices.ContainsFunc(n.plan.Steps, func(s proto.OpenPlanStep) bool {
			return s.Priority != "low" && s.Status != "done" && s.Status != "dropped"
		})
	}
	return n.row != nil && n.row.Outcome != ""
}

// spawnedNode: a session with an engine of its own, not hosted.
func spawnedNode(n *node) bool { return !hosted(n.id) }

// waitPath is the path from the root's child down to the deepest node
// under the root whose own work is open (the first such, in id order, of
// the deepest); nil when none is. Each node is walked once, so a loop or a
// node reached twice costs nothing more; the walk is the tree's size.
func waitPath(root *node, tree []*node) []*node {
	if len(tree) < 2 {
		return nil
	}
	kids := map[string][]*node{}
	for _, n := range tree[1:] {
		kids[n.parent] = append(kids[n.parent], n)
	}
	seen := map[string]bool{root.id: true}
	up := map[string]*node{}
	var best *node
	bestDepth := 0
	var walk func(n *node, depth int)
	walk = func(n *node, depth int) {
		for _, k := range kids[n.id] {
			if seen[k.id] {
				continue
			}
			seen[k.id] = true
			up[k.id] = n
			if openOwn(k) && depth+1 > bestDepth {
				best, bestDepth = k, depth+1
			}
			walk(k, depth+1)
		}
	}
	walk(root, 0)
	if best == nil {
		return nil
	}
	var path []*node
	for n := best; n != nil && n != root; n = up[n.id] {
		path = append(path, n)
	}
	slices.Reverse(path)
	return path
}

// waitLine names the path: "waiting on fix-signup › add-tests", each by
// its folder where it works in another than its parent's, else its title.
func waitLine(root *node, path []*node) string {
	names := make([]string, len(path))
	cwd := root.cwd
	for i, n := range path {
		names[i] = nodeName(n, cwd)
		cwd = n.cwd
	}
	return "waiting on " + strings.Join(names, " › ")
}

func nodeName(n *node, parentCwd string) string {
	if n.cwd != "" && n.cwd != parentCwd {
		return filepath.Base(n.cwd)
	}
	if n.row != nil && n.row.Title != "" {
		return n.row.Title
	}
	return n.id
}

func idsOf(ns []*node) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n.id
	}
	return out
}
