package plansvc

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// dunctl q (docs/notes/coordinators-and-asks.md "The address"): what an
// address reaches, by a scan of the principal's plans (Plans.PlansOf) and
// asks. No index: each query reads the plans as they are now.
//
// Containment, depth levels down: an ask contains its steps (a your-ask's
// Steps, a plan ask's Step, in its session's plan); a session its plan's
// steps; a delegated step its owner's plan's steps. Needs, depsDepth
// levels out from each node containment reached: a step's own needs and
// its needs on other plans' steps.

// QueryAsk is an ask as a query reads it: its session, its steps in that
// session's plan, its words and its state.
type QueryAsk struct {
	Session string
	Steps   []string
	Title   string
	State   string
}

// QueryTree is the session hierarchy as a query reads it, from dund's
// SpawnedBy (increment 6a): Up is a session's parent ("" none known,
// proto.PlanOwnerOf the person; false: no such session), Kids the
// sessions whose parent it is, Facts a session's state, work, asks, spend
// and last report (6f). nil: a host that keeps no sessions.
type QueryTree interface {
	Up(id string) (parent string, ok bool)
	Kids(id string) []string
	Facts(id string) proto.SessionFacts
}

// Query is what a reaches among plans and, with tree, sessions; ask looks
// an ask up by id (nil: none known).
func Query(plans []PlanNow, ask func(id string) (QueryAsk, bool), tree QueryTree, a proto.Address) (proto.QueryResult, error) {
	q := query{byID: map[string]PlanNow{}, ask: ask, tree: tree, seen: map[string]bool{}, edge: map[proto.QueryEdge]bool{}}
	for _, p := range plans {
		q.byID[p.ID] = p
	}
	switch {
	case a.Host != "":
		return proto.QueryResult{}, fmt.Errorf("%s: another host's plans are not read here", a)
	}
	root := proto.Address{Kind: a.Kind, ID: a.ID, Step: a.Step}
	if err := q.check(root); err != nil {
		return proto.QueryResult{}, err
	}
	q.add(root)
	front := []proto.Address{root}
	for range a.Depth {
		var next []proto.Address
		for _, f := range front {
			for _, c := range q.contains(f) {
				q.link(f, c, proto.QueryContains)
				if q.add(c) {
					next = append(next, c)
				}
			}
		}
		front = next
	}
	front = append([]proto.Address(nil), q.order...)
	for range a.DepsDepth {
		var next []proto.Address
		for _, f := range front {
			for _, d := range q.needs(f) {
				q.link(f, d, proto.QueryNeeds)
				if q.add(d) {
					next = append(next, d)
				}
			}
		}
		front = next
	}
	out := proto.QueryResult{Address: a.String(), Chain: q.chain(root), Edges: q.edges}
	for _, n := range q.order {
		out.Nodes = append(out.Nodes, q.node(n))
	}
	return out, nil
}

type query struct {
	byID  map[string]PlanNow
	ask   func(string) (QueryAsk, bool)
	tree  QueryTree
	seen  map[string]bool
	order []proto.Address
	edge  map[proto.QueryEdge]bool
	edges []proto.QueryEdge
}

func (q *query) add(a proto.Address) bool {
	k := a.String()
	if q.seen[k] {
		return false
	}
	q.seen[k] = true
	q.order = append(q.order, a)
	return true
}

func (q *query) link(from, to proto.Address, kind string) {
	e := proto.QueryEdge{From: from.String(), To: to.String(), Kind: kind}
	if !q.edge[e] {
		q.edge[e] = true
		q.edges = append(q.edges, e)
	}
}

// check: the asked node is there.
func (q *query) check(a proto.Address) error {
	if a.Kind == proto.KindAsk {
		if q.ask == nil {
			return fmt.Errorf("no ask %s", a.ID)
		}
		if _, ok := q.ask(a.ID); !ok {
			return fmt.Errorf("no ask %s", a.ID)
		}
		return nil
	}
	p, ok := q.byID[a.PlanID()]
	if !ok {
		if a.Step == "" && q.session(a.ID) {
			return nil // a session with no plan: its chain and its children
		}
		return fmt.Errorf("no session %s with a plan here", a.PlanID())
	}
	if a.Step != "" && (p.Graph == nil || p.Graph.Get(a.Step) == nil) {
		return fmt.Errorf("%s: %q has no step %s", a, p.Title(), a.Step)
	}
	return nil
}

// session: dund keeps session id.
func (q *query) session(id string) bool {
	if q.tree == nil {
		return false
	}
	_, ok := q.tree.Up(id)
	return ok
}

// chain is a's session's parents up to its root, then the person; nil for
// an ask or with no tree. A loop or an unknown parent ends it.
func (q *query) chain(a proto.Address) []string {
	if q.tree == nil || a.Kind == proto.KindAsk {
		return nil
	}
	id := a.PlanID()
	if _, ok := q.tree.Up(id); !ok {
		return nil
	}
	var out []string
	seen := map[string]bool{id: true}
	for {
		up, _ := q.tree.Up(id)
		if up == "" || up == proto.PlanOwnerOf || seen[up] {
			return append(out, proto.PlanOwnerOf)
		}
		out = append(out, up)
		seen[up] = true
		if _, ok := q.tree.Up(up); !ok {
			return append(out, proto.PlanOwnerOf) // its parent is gone: the person is above it
		}
		id = up
	}
}

// step is a's step node (nil: none, or a is not a step).
func (q *query) step(a proto.Address) *taskgraph.Node {
	if a.Kind == proto.KindAsk || a.Step == "" {
		return nil
	}
	p, ok := q.byID[a.PlanID()]
	if !ok || p.Graph == nil {
		return nil
	}
	return p.Graph.Get(a.Step)
}

func (q *query) steps(plan string) []proto.Address {
	p, ok := q.byID[plan]
	if !ok || p.Graph == nil {
		return nil
	}
	var out []proto.Address
	for _, n := range p.Graph.Nodes {
		out = append(out, proto.Address{ID: plan, Step: n.ID})
	}
	return out
}

func (q *query) contains(a proto.Address) []proto.Address {
	switch {
	case a.Kind == proto.KindAsk:
		k, _ := q.ask(a.ID)
		var out []proto.Address
		for _, s := range k.Steps {
			if s != "" && s != proto.BudgetStep {
				out = append(out, proto.Address{ID: k.Session, Step: s})
			}
		}
		return out
	case a.Step == "":
		out := q.steps(a.PlanID())
		if q.tree != nil && a.Kind == "" {
			for _, k := range q.tree.Kids(a.ID) {
				out = append(out, proto.Address{ID: k})
			}
		}
		return out
	}
	if n := q.step(a); n != nil {
		if o := planfile.Delegate(n); o != "" && o != a.PlanID() {
			return q.steps(o)
		}
	}
	return nil
}

func (q *query) needs(a proto.Address) []proto.Address {
	n := q.step(a)
	if n == nil {
		return nil
	}
	var out []proto.Address
	for _, d := range n.Needs {
		out = append(out, proto.Address{Kind: a.Kind, ID: a.ID, Step: d})
	}
	for _, r := range planfile.XNeeds(n) {
		if x, err := proto.ParseAddress(r); err == nil {
			out = append(out, x)
		}
	}
	return out
}

func (q *query) node(a proto.Address) proto.QueryNode {
	out := proto.QueryNode{Address: a.String()}
	switch {
	case a.Kind == proto.KindAsk:
		k, _ := q.ask(a.ID)
		out.Kind, out.Title, out.State = proto.QueryAsk, k.Title, k.State
	case a.Step == "":
		out.Kind = proto.QuerySession
		if p, ok := q.byID[a.PlanID()]; ok {
			out.Title = p.Title()
		} else if !q.session(a.ID) {
			out.State = "gone"
		}
		if q.session(a.ID) {
			f := q.tree.Facts(a.ID)
			out.Session = &f
		}
	default:
		out.Kind = proto.QueryStep
		if n := q.step(a); n != nil {
			out.Title, out.State = n.Title, string(n.Status)
		} else {
			out.State = "gone"
		}
	}
	return out
}

// QueryText is r as dunctl q prints it: its chain first, as the header
// ("up: <parent> › <root> › you"), then a line per node (its address,
// state and title; a session's facts after: run, work, spend, then its
// open asks and its last report indented under it), then a line per
// edge.
func QueryText(r proto.QueryResult) string {
	var b strings.Builder
	if len(r.Chain) > 0 {
		b.WriteString("up: " + strings.Join(r.Chain, " › ") + "\n")
	}
	for _, n := range r.Nodes {
		line := n.Address
		if n.State != "" {
			line += " · " + n.State
		}
		if n.Title != "" {
			line += " · " + strings.Join(strings.Fields(n.Title), " ")
		}
		if f := n.Session; f != nil {
			for _, w := range []string{f.Run, f.Work} {
				if w != "" {
					line += " · " + w
				}
			}
			if f.Spent != nil {
				line += fmt.Sprintf(" · $%.2f", *f.Spent)
			}
			for _, k := range f.Asks {
				line += "\n  asks " + k
			}
			if f.Report != "" {
				line += "\n  report: " + f.Report
			}
		}
		b.WriteString(line + "\n")
	}
	for _, e := range r.Edges {
		b.WriteString(e.From + " " + e.Kind + " " + e.To + "\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// ErrNoQuery: the host reads no plans for a query.
var ErrNoQuery = errors.New("it needs dund: this session runs without it") // dunctl says "dunctl q: " before it
