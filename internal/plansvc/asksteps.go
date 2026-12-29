package plansvc

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Ask steps (docs/asks.md "The shape"; decisions.md "Asks are briefings,
// made by a sub-agent", Carl 2026-12-17). An ask whose briefing needs
// research of its own can be an ask step, which dun hands to a new owner
// (delegate: spawn): the owner researches, asks the person with a briefing
// (its own turn waits, nothing else does), talks it through with them,
// and closes its root with the decision and why; the parent's step is
// then done with that account (planfile.ApplyX) and the parent is told.
// It is a planning choice: the main agent's own ask makes its node at
// once (AskNodeStep), and is not refused (Carl 2026-12-18).

// AskStepForm is how to write an ask step: the decision in a line, what
// the person must decide, and the owner that briefs them.
const AskStepForm = "## <next id> [!] <the decision, in a line>\n" +
	"reason: the person decides; its owner briefs them\n" +
	"ask: <what the person must decide>\n" +
	"delegate: spawn\n" +
	"done when: " + planfile.AskStepDoneWhen

// The main agent's own ask or proposal makes the node (docs/asks.md "The
// main chat never blocks itself", Carl 2026-12-18): its ask_user, dunctl
// ask or propose writes a [!] step, blocked by you, from the call's own
// fields into its session's plan (a plan of AsksGoal when it has none),
// and the call returns at once with the step's id. No agent runs for it
// until the person opens it (Discuss); their answer resolves it as given
// (AnswerCommands closes a node), and the main agent is told, one hop.

// AskNodeDoneWhen is the done when of an ask the main agent's call made:
// the person's answer closes it (AnswerCommands), as a proposal's does.
const AskNodeDoneWhen = "the person answers the question"

// AsksGoal is the goal of a plan an ask's node started; ProposalsGoal a
// proposal's.
const (
	AsksGoal      = "Questions"
	ProposalsGoal = "Proposals"
)

// CallNode reports whether step n is a node an ask or a proposal call
// made: the person's answer closes it.
func CallNode(n *taskgraph.Node) bool {
	return n != nil && (n.DoneWhen == AskNodeDoneWhen || planfile.IsProposal(n))
}

// AskNodeOpts is a main agent's ask as its node keeps it: the call's
// question, options (each one's detail lined up), recommendation and
// briefing.
type AskNodeOpts struct {
	Question, Recommend string
	Options, Details    []string
	Brief               *proto.Brief
}

// AskNodeStep is the edit that adds ask o as a new step, [!] blocked by
// you with its fields; *id is the step's id. The options' pros, cons and
// risks go in its body, where the person, a discussion and the agent read
// them; the step's fields are what the person is asked.
func AskNodeStep(o AskNodeOpts, id *string) func(*taskgraph.Graph) error {
	return func(g *taskgraph.Graph) error {
		q := oneLine(o.Question)
		for _, op := range o.Options {
			if strings.Contains(op, ",") {
				return fmt.Errorf("option %q holds a comma: a plan's options: is a comma list, so name it without one", op)
			}
		}
		n, err := planfile.Add(g, askTitle(q), "", nil, AskNodeDoneWhen, "", askNodeBody(o))
		if err != nil {
			return err
		}
		*id = n.ID
		if err := planfile.SetStatus(g, n.ID, taskgraph.Blocked, planfile.AskNodeWhy); err != nil {
			return err
		}
		n = g.Get(n.ID)
		planfile.SetMeta(n, planfile.MetaBlockedBy, proto.PlanOwnerOf)
		planfile.SetMeta(n, planfile.MetaReadyWhen, AskReadyWhen)
		planfile.SetMeta(n, planfile.MetaAsk, q)
		planfile.SetMeta(n, planfile.MetaOptions, strings.Join(o.Options, ", "))
		planfile.SetMeta(n, planfile.MetaRecommend, oneLine(o.Recommend))
		if b := o.Brief; b != nil {
			planfile.SetMeta(n, planfile.MetaWhy, oneLine(b.Why))
			planfile.SetMeta(n, planfile.MetaTLDR, oneLine(b.TLDR))
			planfile.SetMeta(n, planfile.MetaSee, strings.Join(append(append([]string{}, b.Links...), b.Files...), ", "))
		}
		if ps := planfile.MoreAskProblems(n); len(ps) > 0 {
			return errors.New(ps[0])
		}
		return nil
	}
}

// askTitle is an ask node's title: its question, cut.
func askTitle(q string) string {
	if r := []rune(q); len(r) > proposalTitleMax {
		return strings.TrimSpace(string(r[:proposalTitleMax-1])) + "…"
	}
	return q
}

// askNodeBody is an ask node's body: each option with its detail, pros,
// cons and risks, one line each.
func askNodeBody(o AskNodeOpts) string {
	byLabel := map[string]proto.BriefOption{}
	if o.Brief != nil {
		for _, bo := range o.Brief.Options {
			byLabel[bo.Label] = bo
		}
	}
	var lines []string
	for i, op := range o.Options {
		var parts []string
		if i < len(o.Details) && strings.TrimSpace(o.Details[i]) != "" {
			parts = append(parts, oneLine(o.Details[i]))
		}
		bo := byLabel[op]
		for _, kv := range [][2]string{{"pros", bo.Pros}, {"cons", bo.Cons}, {"risks", bo.Risks}} {
			if v := oneLine(kv[1]); v != "" {
				parts = append(parts, kv[0]+": "+v)
			}
		}
		if len(parts) > 0 {
			lines = append(lines, "- "+op+": "+strings.Join(parts, "; "))
		}
	}
	return strings.Join(lines, "\n")
}

// NodeAdded is the call's answer once its node is kept: the step, and
// that the turn goes on. what is "question" or "proposal".
//
// kept is the ask as the host kept it: To set (owner first), it waits on
// that session, not in the person's queue, and the words say so.
func NodeAdded(step, what string, kept proto.StepAsk) string {
	where, who, by := "waiting in the person's queue", "the person's", "you"
	if kept.To != "" {
		by = nameOrID(kept.ToName, kept.To)
		where, who = fmt.Sprintf("sent to %s, which spawned you, not to the person (ask:%s)", nameOrID(kept.ToName, kept.To), kept.ID), nameOrID(kept.ToName, kept.To)+"'s"
	} else if kept.ToWhy != "" {
		where += " (" + kept.ToWhy + ")"
	}
	return fmt.Sprintf("Added as step %s of your plan: your %s, [!] blocked by %s, %s. "+
		"Do not wait for it and do not ask it again: go on with what needs no answer, and give a step that needs it needs: %s. "+
		"You will be told when it is resolved, with %s answer and words.", step, what, by, where, step, who)
}

func nameOrID(name, id string) string {
	if name != "" {
		return name
	}
	return id
}

// AskOwnerStrategies is the part of an owner's instructions for an ask
// step's owner (its root's done when is the person decided).
const AskOwnerStrategies = `You own an ask: your root step holds a decision the person must make, and the session that handed it to you goes on meanwhile.

- Research first: read the plan that handed it to you, the files and links the question touches, the history. What you can find out, do not ask.
- Then ask the person once, briefed: the decision in two lines, each option with its pros, cons and risks, your recommendation and why, and the links and files that matter. Many items are one ask: here is what I would do with each, approve or discuss. A proposal (artifacts for a use) is the propose tool with its tl;dr and risks; once approved, use exactly what was approved, once.
- They may talk it through with you instead of answering: answer from your research, look up what they ask for, and ask again with the briefing updated.
- When they have decided, close your root with account: the decision and why. That is the answer the session that handed it to you hears.`

// AskOwned reports whether planText (an owner's plan, its root root) is
// an ask step's: its root's done when is the person decided.
func AskOwned(planText, root string) bool {
	g, _, probs := planfile.ParsePreamble(planText)
	if len(probs) > 0 {
		return false
	}
	return AskRootOf(g, root)
}

// AskRootOf reports whether g's root (fixed, else RootStep) is an ask:
// its done when is the person decided.
func AskRootOf(g *taskgraph.Graph, fixed string) bool {
	id := OwnedRoot(fixed, g)
	if id == "" {
		return false
	}
	n := g.Get(id)
	return n != nil && planfile.DecidedDoneWhen(n.DoneWhen)
}

// DelegatedBody is a delegated step's body as its owner gets it: an ask
// step's question first, then the body.
func DelegatedBody(n *taskgraph.Node) string {
	q := strings.TrimSpace(planfile.Ask(n))
	if q == "" {
		return n.Details
	}
	return strings.TrimSpace("The person must decide: " + q + "\n\n" + n.Details)
}

// BriefName is the file beside an ask owner's plan that keeps its latest
// question and briefing (WriteBrief): the ask outlives the process that
// asked it, so the queue can show a stopped or ended owner's ask, and the
// step's parent can take it over from it.
const BriefName = "brief.json"

// WriteBrief keeps b in dir (the owner's session directory).
func WriteBrief(dir string, b proto.AskBrief) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	j, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(filepath.Join(dir, BriefName), j, 0o600)
}

// ReadBrief is the briefing kept in dir, nil none.
func ReadBrief(dir string) *proto.AskBrief {
	if dir == "" {
		return nil
	}
	j, err := os.ReadFile(filepath.Join(dir, BriefName))
	if err != nil {
		return nil
	}
	var b proto.AskBrief
	if json.Unmarshal(j, &b) != nil || b.Question == "" {
		return nil
	}
	return &b
}
