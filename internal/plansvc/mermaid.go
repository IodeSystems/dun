package plansvc

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
)

// The plan as a mermaid flowchart (planfile.DerivedMermaid, plan.mmd in
// the session directory; docs/plan-format.md "plan.mmd"): dun's own
// scripted artifact, rendered from the plan with no command, again at each
// change of the plan.

// The classes a step is coloured by: what it waits on.
const (
	WaitDone      = "done"
	WaitDropped   = "dropped"
	WaitYou       = "you"
	WaitSomeone   = "someone"
	WaitSomething = "something"
	WaitAgent     = "agent"
)

// mermaidClasses are the classes' styles: the desk's colours, quiet.
var mermaidClasses = []string{
	"classDef done fill:#1e2b22,stroke:#3f6b4c,color:#9fb8a6",
	"classDef dropped fill:#1b1e24,stroke:#4a5262,color:#8a93a3,stroke-dasharray:4 3",
	"classDef you fill:#3a2e17,stroke:#c08a2c,color:#f0d9a8",
	"classDef someone fill:#2d2440,stroke:#8a6fc0,color:#d9cdf0",
	"classDef something fill:#262b35,stroke:#6b7385,color:#c4c9d2",
	"classDef agent fill:#17304a,stroke:#3d8bd9,color:#cfe3f7",
}

// WaitClass is what step n of g waits on, as plan.mmd colours it.
func WaitClass(g *taskgraph.Graph, n *taskgraph.Node) string {
	switch n.Status {
	case taskgraph.Done:
		return WaitDone
	case taskgraph.Dropped:
		return WaitDropped
	case taskgraph.Doing:
		return WaitAgent
	case taskgraph.Blocked:
		by := strings.TrimSpace(planfile.BlockedBy(n))
		switch {
		case planfile.Ask(n) != "" || planfile.OnPerson(by):
			return WaitYou
		case by == "":
			if strings.HasPrefix(n.Owner, "child ") {
				return WaitAgent
			}
			return WaitYou // as the desk reads a blocked step with no one named
		case personName(by):
			return WaitSomeone
		}
		return WaitSomething
	}
	if ok, _ := planfile.CanStart(g, n.ID); ok {
		return WaitAgent
	}
	return WaitSomething
}

// personName: a blocker that names a person: one word, not all capitals
// ("alice", "Bob"; not "CI", "step 2", "the deploy").
func personName(by string) bool {
	if strings.ContainsAny(by, " \t") || strings.HasPrefix(strings.ToLower(by), "step") || strings.HasPrefix(strings.ToLower(by), "child") {
		return false
	}
	lower := false
	for _, r := range by {
		if !unicode.IsLetter(r) && r != '-' && r != '.' && r != '_' && r != '@' {
			return false
		}
		lower = lower || unicode.IsLower(r)
	}
	return lower
}

var mermaidUnsafe = regexp.MustCompile(`[^A-Za-z0-9_]`)

// mermaidLabel is s as a quoted node label: no quotes, brackets or line
// breaks that would end it.
func mermaidLabel(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:59]) + "…"
	}
	return strings.NewReplacer(`"`, "#quot;", "<", "#lt;", ">", "#gt;").Replace(s)
}

// PlanMermaid is g as a mermaid flowchart: a node per step (archived ones
// left out by the caller), an edge per need, a node per other plan's step
// a step needs (its title and step, coloured done when met), each step
// coloured by WaitClass.
func PlanMermaid(g *taskgraph.Graph) string {
	var b strings.Builder
	b.WriteString("flowchart TD\n")
	ids := map[string]string{}
	used := map[string]bool{}
	nodeID := func(prefix, id string) string {
		base := prefix + mermaidUnsafe.ReplaceAllString(id, "_")
		out := base
		for i := 2; used[out]; i++ {
			out = fmt.Sprintf("%s_%d", base, i)
		}
		used[out] = true
		return out
	}
	if len(g.Nodes) == 0 {
		b.WriteString("  empty[\"" + mermaidLabel(orGoal(g.Goal, "no steps yet")) + "\"]:::something\n")
	}
	for _, n := range g.Nodes {
		ids[n.ID] = nodeID("s", n.ID)
	}
	for _, n := range g.Nodes {
		fmt.Fprintf(&b, "  %s[\"%s\"]:::%s\n", ids[n.ID], mermaidLabel(n.ID+" · "+n.Title), WaitClass(g, n))
	}
	xs := map[string]string{}
	for _, n := range g.Nodes {
		for _, d := range n.Needs {
			if from, ok := ids[d]; ok {
				fmt.Fprintf(&b, "  %s --> %s\n", from, ids[n.ID])
			}
		}
		for _, ref := range planfile.XNeeds(n) {
			st, _ := planfile.XStateOf(n, ref)
			x, ok := xs[ref]
			if !ok {
				x = nodeID("x", ref)
				xs[ref] = x
				label := planfile.XLabel(ref, st)
				if st.StepTitle != "" {
					label += ": " + st.StepTitle
				}
				class := WaitSomething
				switch st.State {
				case planfile.XMet:
					class = WaitDone
				case planfile.XLost:
					class = WaitDropped
				}
				fmt.Fprintf(&b, "  %s([\"%s\"]):::%s\n", x, mermaidLabel(label), class)
			}
			fmt.Fprintf(&b, "  %s -.-> %s\n", x, ids[n.ID])
		}
	}
	for _, c := range mermaidClasses {
		b.WriteString("  " + c + "\n")
	}
	return b.String()
}

func orGoal(goal, def string) string {
	if strings.TrimSpace(goal) != "" {
		return goal
	}
	return def
}
