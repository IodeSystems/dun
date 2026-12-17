package plansvc

import (
	"fmt"
	"strings"

	"github.com/iodesystems/dun/proto"
)

// The owner layer's host surface, with no tools (Carl 2026-12-17: the
// plan file is the interface): a step's "delegate: spawn" hands it to a
// new owner (Service.Delegate, which a host gives), and the open plans and
// asks are read from overview.md, which the host writes beside the plan
// file (OverviewMarkdown); the person answers asks in the desk.

// DelegateOpts is one delegated step's owner: the step (its title,
// done-when and body), and its owner's agent (dun-acp: one of the host's
// ACP agents; "" the caller's; dund's owners are dun), folder, model,
// budget ("$2"; "" the default), sandbox and worktree. For is
// the step of the caller's plan that is to need the owner's root
// (DelegatedRef: the delegation, a step owned by another plan as a child
// owns one; "" none): the host knows the caller's plan, and adds the need
// once the owner is made (Verbs.NeedsOn).
type DelegateOpts struct {
	Title, DoneWhen, Body                 string
	Agent, Folder, Model, Budget, Sandbox string
	Worktree                              bool
	For                                   string
}

// PlanState is a plan row's run, in plain words: "queued", "paused",
// "stopped", "spend unknown", the spend against its budget; "" running
// with nothing to say.
func PlanState(p proto.OpenPlan) string {
	var w []string
	switch {
	case p.Paused == PausedStopped:
		w = append(w, "stopped")
	case p.Paused != "":
		w = append(w, "paused")
	case p.Queued:
		w = append(w, "queued")
	}
	switch {
	case p.SpendUnknown && p.Spend == nil:
		w = append(w, "spend unknown")
	case p.Spend != nil && p.Budget > 0:
		w = append(w, fmt.Sprintf("$%s of $%s", Money(*p.Spend), Money(p.Budget)))
	case p.Spend != nil:
		w = append(w, "$"+Money(*p.Spend))
	}
	return strings.Join(w, " · ")
}

// OverviewMarkdown is overview.md: the open plans, one line each, with
// their steps and their tracked steps (whose move each is, who works it),
// then the asks waiting on the person. Read-only: the host
// writes it again as they change.
func OverviewMarkdown(l proto.PlanListing) string {
	var b strings.Builder
	b.WriteString("<!-- dun writes this file: the open plans and the asks waiting on the person. Read it; edits are overwritten. -->\n# Open plans\n\n")
	if len(l.Plans) == 0 {
		b.WriteString("No open plans.\n")
	}
	for _, p := range l.Plans {
		fmt.Fprintf(&b, "## %s %s\n%s · %d of %d steps closed", p.Session, p.Name, p.Goal, p.Closed, p.Total)
		if st := PlanState(p); st != "" {
			b.WriteString(" · " + st)
		}
		b.WriteString("\n\n")
		for _, s := range p.Steps {
			fmt.Fprintf(&b, "- %s [%s] %s\n", s.ID, s.Status, s.Title)
		}
		if len(p.Tracked) > 0 {
			b.WriteString("\nTracked:\n")
		}
		for _, t := range p.Tracked {
			fmt.Fprintf(&b, "- %s (step %s, %s)", t.Title, t.Step, t.Status)
			if t.Was != "" {
				b.WriteString(" · was " + t.Was)
			}
			if t.Move != "" {
				b.WriteString(": " + t.Move + "'s move")
			}
			if t.Worker != "" && t.Worker != p.Session {
				b.WriteString(" · worked by " + t.Worker)
			}
			if t.Parent != "" {
				b.WriteString(" · under " + t.Parent)
			}
			if t.Watch != "" {
				b.WriteString(" · watch: `" + ShortTarget(t.Watch) + "`")
			}
			if r := t.Retargeted; r != nil {
				b.WriteString(" · retargeted from `" + ShortTarget(r.From) + "` " + r.At)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}
	if len(l.Asks) > 0 {
		b.WriteString("## Asks waiting on the person\n\n")
		for _, a := range l.Asks {
			fmt.Fprintf(&b, "- %s (%s step %s, %s): %s\n", a.ID, a.Session, a.Step, a.Kind, a.Question)
		}
	}
	return b.String()
}
