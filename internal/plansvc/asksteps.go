package plansvc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

// Ask steps (docs/asks.md "The shape"; decisions.md "Asks are briefings,
// made by a sub-agent", Carl 2026-12-17). The main agent of a session with
// a plan does not ask the person in its own turn, which would stop it
// until they deal with it: it adds an ask step, which dun hands to a new
// owner (delegate: spawn), and goes on with what needs no answer. The
// owner researches, asks the person with a briefing (its own turn waits,
// nothing else does), talks it through with them, and closes its root
// with the decision and why; the parent's step is then done with that
// account (planfile.ApplyX) and the parent is told.

// AskStepForm is how to write an ask step: the decision in a line, what
// the person must decide, and the owner that briefs them.
const AskStepForm = "## <next id> [!] <the decision, in a line>\n" +
	"reason: the person decides; its owner briefs them\n" +
	"ask: <what the person must decide>\n" +
	"delegate: spawn\n" +
	"done when: " + planfile.AskStepDoneWhen

// RootAskRefused is the main agent's ask_user refused: what to do instead.
const RootAskRefused = "not asked: this session has a plan, and its main agent does not stop for the person. " +
	"Make the question an ask step in $DUN_PLAN, which dun hands to a new owner that researches, briefs the person and asks them, " +
	"then go on with what needs no answer:\n\n" + AskStepForm + "\n\n" +
	"Give the steps that need the answer needs: <its id>. When the person has decided, the step is done with the decision and why, " +
	"those steps are ready, and you are told."

// RootProposeRefused is the main agent's propose refused: the same, for
// a proposal: the owner prepares the artifacts, proposes them, and once
// approved uses them itself.
const RootProposeRefused = "not proposed: this session has a plan, and its main agent hands a proposal to an owner that prepares and holds it. " +
	"Add a step in $DUN_PLAN, then go on with what needs no approval:\n\n" +
	"## <next id> [!] Approve <the artifacts> for <the use>\n" +
	"reason: the person approves; its owner proposes it\n" +
	"ask: approve <the artifacts> for <the use>? (the drafts, where they go, and why)\n" +
	"delegate: spawn\n" +
	"done when: " + planfile.AskStepDoneWhen + "\n\n" +
	"The owner proposes it with its briefing, and once it is approved uses the artifacts as approved, once."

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

// HasWork reports whether g has an open step of work: not done or
// dropped, not a proposal, not the fold's ask node. A session whose plan
// has one is a planned session: its main agent makes ask steps rather
// than asking (RootAskRefused).
func HasWork(g *taskgraph.Graph) bool {
	if g == nil {
		return false
	}
	for _, n := range g.Nodes {
		if n == nil || n.Status == taskgraph.Done || n.Status == taskgraph.Dropped || planfile.IsProposal(n) || proto.IsAskNode(n.Details) {
			continue
		}
		return true
	}
	return false
}

// PlanFileWords puts the refusals (RootAskRefused, RootProposeRefused) in
// the words of an agent whose plan is the file plan.md.
var PlanFileWords = strings.NewReplacer("$DUN_PLAN", "plan.md")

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
