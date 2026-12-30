package plansvc

import (
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// The plan listing (proto.PlanListing: dund's plan_list, the gateway's
// /plans side), built once for both hosts (Carl 2026-12-17: one
// implementation hosted twice). A host gives only what it alone knows,
// through ListingSource: its sessions' plans and their owners' runs, the
// asks still open on them, and whether a session waits on a schedule.
// Everything else (the steps as the clients see them, the counts, the
// needs on other plans, the tracked steps and their nesting, the order)
// is here.

// ListedPlan is one session's plan as its host knows it: the session (id,
// name, folder), the plan, when it last changed, who spawned it (and that
// one's name and folder, when the host has them), and its owner's run
// when it is an owner (Owner true: its budget and whether it waits for a
// running slot).
type ListedPlan struct {
	Session, Name, Workspace                     string
	Graph                                        taskgraph.Graph
	At                                           time.Time
	SpawnedBy, SpawnedByName, SpawnedByWorkspace string
	Owner                                        bool
	Budget                                       Budget
	Queued                                       bool
	// Dir is its session directory, where its watches' retargets are
	// kept (retarget.go; "" none).
	Dir string
	// PlanDir is its plan's folder, where its reports and its steps'
	// outcomes are (outcome.go; "" not known: a step's report's folder).
	PlanDir string
}

// outcomeDir is where n's outcome is: its plan's folder, else its
// report's.
func outcomeDir(p ListedPlan, n *taskgraph.Node) string {
	if p.PlanDir != "" {
		return p.PlanDir
	}
	if n.Result != "" {
		return filepath.Dir(n.Result)
	}
	return ""
}

// ListingSource is the host's side of a listing.
type ListingSource interface {
	// ListedPlans is every session's plan the listing is for.
	ListedPlans() []ListedPlan
	// ListedAsks is the asks still open on them, as the person is shown
	// them (an ask whose step moved on is the host's to drop first).
	ListedAsks() []proto.StepAsk
	// ScheduledIdle reports whether session id waits on a message or loop
	// scheduled into it with nothing running (proto.MoveScheduled).
	ScheduledIdle(id string) bool
}

// Listing is src's open plans (a plan with a step not closed) and asks:
// plans with asks first, then the most recently changed; asks newest
// first. A plan with every step closed is listed apart, in Finished, the
// newest first (its steps only: nothing of it is tracked or waits). A step's owner line is shown only when a child works it (the
// parent's own marks are bookkeeping).
func Listing(src ListingSource) proto.PlanListing {
	out := proto.PlanListing{Plans: []proto.OpenPlan{}, Asks: []proto.StepAsk{}}
	byStep := map[string]map[string]string{} // session -> step -> kind, the person's asks only
	for _, a := range src.ListedAsks() {
		out.Asks = append(out.Asks, a)
		if a.To != "" {
			continue // waiting on a session (owner first): its step is blocked by it, not on you
		}
		if byStep[a.Session] == nil {
			byStep[a.Session] = map[string]string{}
		}
		byStep[a.Session][a.Step] = a.Kind
	}
	type lowOf struct {
		at   string
		rows []proto.LowStep
	}
	var lows []lowOf
	for _, p := range src.ListedPlans() {
		g := p.Graph
		if len(g.Nodes) == 0 {
			continue
		}
		op := proto.OpenPlan{Session: p.Session, Name: p.Name, Workspace: p.Workspace, SpawnedBy: p.SpawnedBy,
			SpawnedByName: p.SpawnedByName, SpawnedByWorkspace: p.SpawnedByWorkspace, Goal: g.Goal,
			Total: len(g.Nodes), Asks: len(byStep[p.Session])}
		var low []proto.LowStep
		if !p.At.IsZero() {
			op.At = p.At.UTC().Format(time.RFC3339)
		}
		op.Brief = ReadBrief(p.Dir)
		if p.Owner {
			b := p.Budget
			op.Paused, op.Budget, op.SpendUnknown = b.Paused, b.Limit, b.SpendUnknown
			if b.Spent != nil {
				v := *b.Spent
				op.Spend = &v
			}
			op.Queued = op.Paused == "" && p.Queued
		}
		for _, n := range g.Nodes {
			if n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
				op.Closed++
			}
			if planfile.OpenLow(n) {
				op.Low++ // counted apart: it keeps no ask from being done
				op.Total--
			}
			st := proto.OpenPlanStep{ID: n.ID, Title: n.Title, Status: StepStatus(n.Status), Needs: slices.Clone(n.Needs),
				Ask: byStep[p.Session][n.ID], DoneWhen: n.DoneWhen, Body: n.Details, Files: planfile.Files(n), Result: n.Result,
				XNeeds: OpenXNeeds(n), Delegate: planfile.Delegate(n)}
			if o, ok := ReadOutcome(outcomeDir(p, n), n.ID); ok { // its report's line and check, not its text
				st.Summary, st.Check = o.Summary, o.Check
			}
			if planfile.IsAskStep(n) {
				st.AskStep = planfile.Ask(n)
			}
			if started, at, ok := planfile.Clock(n); ok { // its time box (planfile box.go)
				st.Started, st.BoxAt = started.UTC().Format(time.RFC3339), at.UTC().Format(time.RFC3339)
			}
			if n.Status == taskgraph.Blocked {
				st.BlockedBy, st.ReadyWhen, st.Reason = planfile.BlockedBy(n), planfile.ReadyWhen(n), n.Why
			}
			if strings.HasPrefix(n.Owner, "child ") {
				st.Owner = n.Owner
			}
			if st.Watch = planfile.Meta(n, planfile.MetaWatch); st.Watch != "" {
				if r := LatestRetarget(p.Dir, n.ID); r != nil && r.To == st.Watch {
					st.Retargeted = r // the change that made the watch it is now
				}
			}
			if planfile.IsLow(n) {
				st.Priority = planfile.PriorityLow
			}
			st.Critic = planfile.Critic(n) // a step for review's verdict (planfile review.go)
			st.From, st.Why, st.See = planfile.Meta(n, planfile.MetaFrom), planfile.Meta(n, planfile.MetaWhy), planfile.Meta(n, planfile.MetaSee)
			if planfile.OpenLow(n) {
				low = append(low, proto.LowStep{Session: p.Session, Name: p.Name, Workspace: p.Workspace, Step: st})
			}
			op.Steps = append(op.Steps, st)
		}
		if len(low) > 0 {
			lows = append(lows, lowOf{at: op.At, rows: low})
		}
		if op.Closed == op.Total {
			out.Finished = append(out.Finished, op) // done: not an open plan
			continue
		}
		op.WaitingOn = WaitingOn(&g)
		op.Tracked = Tracked(&g, TrackOpts{Plan: p.Session, Asks: byStep[p.Session], Scheduled: src.ScheduledIdle})
		for i := range op.Tracked {
			if st := stepOf(op.Steps, op.Tracked[i].Step); st != nil {
				op.Tracked[i].Watch, op.Tracked[i].Retargeted = st.Watch, st.Retargeted
			}
		}
		out.Plans = append(out.Plans, op)
	}
	NestTracked(out.Plans)
	sort.SliceStable(out.Plans, func(i, j int) bool {
		a, b := out.Plans[i], out.Plans[j]
		if (a.Asks > 0) != (b.Asks > 0) {
			return a.Asks > 0
		}
		return a.At > b.At
	})
	sort.SliceStable(out.Asks, func(i, j int) bool { return out.Asks[i].At > out.Asks[j].At })
	sort.SliceStable(lows, func(i, j int) bool { return lows[i].at > lows[j].at })
	for _, l := range lows {
		out.Low = append(out.Low, l.rows...)
	}
	sort.SliceStable(out.Finished, func(i, j int) bool { return out.Finished[i].At > out.Finished[j].At })
	if len(out.Finished) > proto.MaxFinishedPlans {
		out.Finished = out.Finished[:proto.MaxFinishedPlans]
	}
	return out
}

// OpenXNeeds is step n's needs on other plans' steps as a listing shows
// them: the plan, the step, their titles and the need's state.
func OpenXNeeds(n *taskgraph.Node) []proto.OpenPlanXNeed {
	st := planfile.XStates(n)
	var out []proto.OpenPlanXNeed
	for _, r := range planfile.XNeeds(n) {
		a, _ := proto.ParseAddress(r)
		s := st[r]
		out = append(out, proto.OpenPlanXNeed{Plan: a.PlanID(), Step: a.Step, Title: s.Title, StepTitle: s.StepTitle, State: s.State})
	}
	return out
}

// stepOf is step id of steps (nil none).
func stepOf(steps []proto.OpenPlanStep, id string) *proto.OpenPlanStep {
	for i := range steps {
		if steps[i].ID == id {
			return &steps[i]
		}
	}
	return nil
}
