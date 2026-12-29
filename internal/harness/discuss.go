package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
)

// Discussing one item (Carl 2026-12-18: "the discussion of the
// proposal/ask should be a new subagent under the originating session. I
// have a STACK of proposals from a main agent, and want to have micro
// discussions with each proposal individually"; docs/asks.md "One
// discussion per item"). A proposal (propose.go) or a kept ask of the
// session's own plan has the session as its owner, so every such item was
// discussed in the one main chat. Discuss starts a session for one item
// (6e: a spawned session, dund's subject map keyed by its step; subject.go):
// briefed with the item, it answers the person's questions about it,
// researches, and revises it on request; its replies are the person's, not
// its spawner's. Its spawner hears the outcome: a revision, a reading of
// the person's words, a note the discussion sends it (dunctl msg <parent>),
// and its report once the person answered the item (PlanAnswered ends it).
// A question's discussion records the person's answer, revises the
// question in place and tells its spawner, as a proposal's does (Carl
// 2026-12-28).
//
// It never approves: the approval stays the person's act through the
// host (propose.go). A discussion's `dunctl propose` is not a proposal:
// it is the revision, sent to the spawner (reviseToParent), which proposes
// it as a new item if it agrees.

// DiscussResult is Discuss's answer (the control discuss's message).
type DiscussResult struct {
	// Session is the discussion's session id, "" none (a lookup that
	// found none); Name its name.
	Session string `json:"session,omitempty"`
	Name    string `json:"name,omitempty"`
	// Started: this call started it.
	Started bool `json:"started,omitempty"`
	// Said: this call started it with say as its first message (no
	// kickoff turn); the caller sends it nowhere else.
	Said bool `json:"said,omitempty"`
}

// Discuss is the discussion of step's item: the session that discusses
// it, started when start and there is none. One per item: a second call
// for the same step answers with the same session, a reopen too. say is
// the person's first message: a discussion this call starts runs it as
// its first, with no kickoff turn (Said); an existing one is not told it.
func (h *Harness) Discuss(step, ask string, start bool, say string) (DiscussResult, error) {
	if h.noSpawn() {
		return DiscussResult{}, errors.New(h.spawnRefusal())
	}
	step = strings.TrimSpace(step)
	g := h.currentPlan()
	n := g.Get(step)
	key := step
	if n != nil && closedAsk(n) { // a closed ask's own discussion (docs/asks.md "Closed asks")
		key = closedKeyPrefix + step
	}
	if r, err := h.discussionOf(key); err != nil || r.Session != "" || !start {
		return r, err
	}
	if n == nil || !discussable(n) && !closedAsk(n) {
		return DiscussResult{}, fmt.Errorf("step %s holds no proposal or ask waiting on the person, no closed one, and nothing it made or linked", step)
	}
	if key != step {
		return h.startDiscussion(key, closedBrief(g, n, ask, sessionAddress(h.SessionID())), say)
	}
	return h.startDiscussion(step, discussBrief(g, n, ask, sessionAddress(h.SessionID())), say)
}

// closedKeyPrefix starts a closed ask's discussion key ("closed:<step>"):
// one per node, apart from the discussion it had while open, which its
// answer ended.
const closedKeyPrefix = "closed:"

// closedOf is the step of a closed ask's discussion key, "" for any other.
func closedOf(key string) string {
	step, ok := strings.CutPrefix(key, closedKeyPrefix)
	if !ok {
		return ""
	}
	return step
}

// closedAsk: n was an ask of the person's that closed: a question
// answered (its answer paragraph in the body), or a proposal no longer
// waiting (approved and worked or done, rejected, withdrawn, dropped).
func closedAsk(n *taskgraph.Node) bool {
	if waitsOnPerson(n) {
		return false
	}
	return plansvc.Answered(n) || planfile.IsProposal(n)
}

// errClosedDiscussion is a closed ask's discussion's refusal of a change
// to the plan: it tells its parent instead.
func errClosedDiscussion(step, spawner string) error {
	return fmt.Errorf("you discuss step %s, which is closed: you change nothing of the plan. Send the problem, mitigation or change to your parent: "+
		"dunctl msg %s \"step %s: <what, and why>\"; it edits the step or proposes again, and the person answers that", step, spawner, step)
}

// closedBrief is a closed ask's discussion's brief: the item as the plan
// has it now (its answer paragraph in its body), how it closed and what
// happened after, and what to do: answer, research, and take any change
// to its parent by message.
func closedBrief(g *taskgraph.Graph, n *taskgraph.Node, ask, parent string) string {
	kind := "question"
	if planfile.IsProposal(n) {
		kind = "proposal"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Discuss one closed item with the person: your parent's %s, step %s of its plan", kind, n.ID)
	if ask != "" {
		fmt.Fprintf(&b, " (id %s)", ask)
	}
	b.WriteString(". It is closed: the person answered it, or it was taken back. Its answer is in the step's body below (\"Answer from …\").")
	fmt.Fprintf(&b, "\n\nWhat happened after: the step is %s", n.Status)
	if acc := strings.TrimSpace(n.Account); acc != "" {
		b.WriteString("; its account: " + acc)
	}
	b.WriteString(".")
	if goal := strings.TrimSpace(g.Goal); goal != "" && goal != plansvc.ProposalsGoal && goal != plansvc.AsksGoal {
		b.WriteString(" Your parent's goal: " + goal + ".")
	}
	b.WriteString("\n\nThe item, as your parent's plan has it now:\n\n" + planfile.Section(g, n.ID))
	b.WriteString("\nWhat you do:\n" +
		"- The person opened it to look back: a problem with it, a mitigation, a change. Answer their questions about this item alone. " +
		"Research first: read the files and links it names and the step's report, run read-only commands.\n" +
		"- You change nothing of the plan: dunctl revise, withdraw, interpret and propose are refused. " +
		"A problem, a mitigation or a change the person wants goes to your parent: dunctl msg " + parent + " \"step " + n.ID + ": <what, and why>\". " +
		"Your parent edits the step or proposes again, and the person answers that. Tell the person so; never say it is done before your parent does.\n")
	b.WriteString(askParentLine)
	b.WriteString("- Your replies go to the person, not to your parent. Anything beyond this item, the person takes to your parent.\n\n" +
		"Your first message is the person's, or dun's line that they opened this chat. Answer the person's; to dun's line, start with the answer they gave " +
		"and what happened after, in two or three lines; then wait for the person.")
	return b.String()
}

// discussionOf is the open discussion keyed key, as dund's subject map
// has it: Session "" none.
func (h *Harness) discussionOf(key string) (DiscussResult, error) {
	if key == "" {
		return DiscussResult{}, nil
	}
	link, _ := h.cfg.Peers.(PlanOwnerLink)
	if link == nil {
		return DiscussResult{}, nil // no dund: no discussions
	}
	got, err := link.SpawnOwner(context.Background(), PlanSpawnRequest{Subject: key, Find: true, Folder: h.Workspace()})
	if err != nil {
		return DiscussResult{}, err
	}
	return DiscussResult{Session: got.ID, Name: got.Name}, nil
}

// startDiscussion starts the discussion keyed key (a step, "yours:<id>",
// "item:<ref>", "review:<hex>"), briefed with brief: a session dund
// spawns with this one as its SpawnedBy and key as its subject (6e;
// subject.go), or the open one dund has for key. The brief goes in its
// system prompt (Carl 2026-12-27: "chatting has a large message that
// should be loaded as a part of its system prompt"); its first message is
// discussKickoff, and the desk shows the brief folded at the top of its
// chat (History's "brief" item). With say (the person's first message),
// that is its first message instead: no kickoff turn before the person's
// words reach the model (Carl 2026-12-28, for veto). It runs at this
// session's model and grant (clamped by dund), its workspace's rules on,
// and with no exec when this session has none (a review's host).
func (h *Harness) startDiscussion(key, brief, say string) (DiscussResult, error) {
	link, _ := h.cfg.Peers.(PlanOwnerLink)
	if link == nil {
		return DiscussResult{}, errors.New("discuss needs dund: a discussion is a session dund starts, and this session runs without it")
	}
	say = strings.TrimSpace(say)
	first := say
	if first == "" {
		first = discussKickoff
	}
	req := PlanSpawnRequest{Brief: brief, Subject: key, Say: first, Folder: h.Workspace(), Rules: "workspace"}
	if h.cfg.NoExec {
		req.Args = append(req.Args, "--no-exec")
	}
	got, err := link.SpawnOwner(context.Background(), req)
	if err != nil {
		return DiscussResult{}, fmt.Errorf("discuss: %w", err)
	}
	return DiscussResult{Session: got.ID, Name: got.Name, Started: !got.Found, Said: !got.Found && say != ""}, nil
}

// discussKickoff is the first message of a discussion started without
// the person's words (dunctl discuss, a review's): its brief is in its
// system prompt, so its first run starts on this line alone. Tagged, so
// the desk draws it as one quiet line, not the person's.
const discussKickoff = "[dun] The person opened this chat."

// openLine is a discussion brief's last line: how its first message is
// answered, the person's words or dun's kickoff line. check: name what
// it would check first.
func openLine(subject string, check bool) string {
	first := "the " + subject + " in two or three lines"
	if check {
		first += " and what you would check first"
	}
	return "Your first message is the person's, or dun's line that they opened this chat. Answer the person's; to dun's line, start with " + first + "; then wait for the person."
}

// briefSection is the system prompt's section for a discussion's brief
// (Config.Brief), "" for any other session.
func (h *Harness) briefSection() string {
	b := strings.TrimSpace(h.cfg.Brief)
	if b == "" {
		return ""
	}
	return "\n\n# Your brief\n\n" + b
}

// closeDiscussion ends the discussion keyed key without a report: its
// owner was told by its host (a review), or there is none.
func (h *Harness) closeDiscussion(key string) string {
	link, err := h.subjectLink()
	if err == nil {
		err = link.EndSubject(context.Background(), key, "")
	}
	if err != nil {
		return "closed: the discussion of " + key + ": " + err.Error()
	}
	return "closed: the discussion of " + key + " ended"
}

// discussable: n waits on the person's answer (a proposal, or a kept
// ask: blocked by you with ask:), or it has items the person may talk
// over: deliverables or linked items (discussitem.go stepHasItems; Carl
// 2026-12-21, docs/asks.md "Items and their discussions").
func discussable(n *taskgraph.Node) bool {
	return waitsOnPerson(n) || stepHasItems(n)
}

// waitsOnPerson: n is a proposal or a kept ask, blocked on the person.
func waitsOnPerson(n *taskgraph.Node) bool {
	if n.Status != taskgraph.Blocked {
		return false
	}
	return planfile.IsProposal(n) || planfile.Ask(n) != "" && planfile.OnPerson(planfile.BlockedBy(n))
}

// discussBrief is a discussion's first message: the item as its parent's
// plan has it, the plan's goal, and what to do.
func discussBrief(g *taskgraph.Graph, n *taskgraph.Node, ask, parent string) string {
	kind := "proposal"
	switch {
	case !waitsOnPerson(n):
		kind = "step" // its deliverables and linked items (discussitem.go)
	case !planfile.IsProposal(n):
		kind = "question"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Discuss one item with the person: your parent's %s, step %s of its plan", kind, n.ID)
	if ask != "" {
		fmt.Fprintf(&b, " (id %s)", ask)
	}
	b.WriteString(".\n\nThe person opened it to talk it over with you, apart from your parent's chat and from the other items waiting on them.")
	if goal := strings.TrimSpace(g.Goal); goal != "" && goal != plansvc.ProposalsGoal && goal != plansvc.AsksGoal {
		b.WriteString(" Your parent's goal: " + goal + ".")
	}
	b.WriteString("\n\nThe item, as your parent's plan has it:\n\n" + planfile.Section(g, n.ID))
	b.WriteString("\nWhat you do:\n")
	if kind == "question" { // Carl 2026-12-28: record the answer, change it, tell the parent; these first
		b.WriteString("- Record the person's answer: it is their words, given here or handed over from your parent's chat. Record it, quoting them: " +
			"dunctl interpret --as answered --words \"<their words>\". It closes the item with their words cited. " +
			"If the words could mean more than one thing, ask them once, here. You may draft an answer for them to confirm (\"Answer it as: …?\"); " +
			"never record your draft without their yes in words, and then: dunctl interpret --as answered --words \"<their yes>\" --note \"<the draft>\".\n" +
			"- Change it: asked to change the question or its options, change it in place: dunctl revise " + n.ID + " --question \"<new question>\" " +
			"(and --option \"<choice>\", once per option, for new options). It is the same item at its next version: the person sees old → new, and your parent is told. " +
			"Never ask it again as a new item.\n" +
			"- Tell your parent: at any time, what changed or what the person said: dunctl msg " + parent + " \"<note>\". It waits on no answer; your report at the end still goes.\n")
	}
	b.WriteString("- Answer the person's questions about this item alone. Research first: read the files and links it names, run read-only commands.\n")
	if kind == "step" {
		b.WriteString("- The person may ask about what this step made (its files, its report, its artifact) or what it links to (a sub-agent, a plan it handed work to). " +
			"Asked to change something it made, change it in place and say what changed; anything else, say what you would change; your report takes it to your parent.\n")
	} else if kind == "proposal" {
		b.WriteString("- Asked to change it, you edit this item yourself: make the revised artifact (edit the draft and take its new version, or write the new text), " +
			"then run dunctl revise " + n.ID + " with the revised artifacts, use, why, tldr and risks. It is the same item at its next version: the person sees the edit (old → new) " +
			"and your parent is told it. Never propose it again as a new item.\n" +
			"- Asked to drop it, withdraw it: dunctl withdraw " + n.ID + " --reason \"<one line>\" (dunctl interpret --as withdrawn, below, does it and keeps their words). It is kept as withdrawn with this discussion, and your parent is told.\n" +
			"- The person's answer in words is yours to read (here, or handed over from your parent's chat): an approval (\"go\", \"ship it\"), a change, a new target, dropping it. " +
			"Record what they mean, quoting them: dunctl interpret --as approved|revised|retargeted|withdrawn --words \"<their words>\" (revise or retarget it first). " +
			"Approved is their approval: the record says approved and cites their message. Never record one on anything but their own words; if the words could mean more than one thing, ask them once, here.\n")
	}
	b.WriteString(askParentLine)
	switch kind {
	case "proposal":
		b.WriteString("- Never approve, reject or answer it on your own judgment, and never say it is approved before the record does")
		if ask != "" {
			b.WriteString(" (dunctl propose --status " + ask + " says its status)")
		}
	case "question":
		b.WriteString("- Never approve, reject or answer it on your own judgment: only the person's words answer it")
	default:
		b.WriteString("- Never approve, reject or answer it yourself, and never say it is approved: that is the person's act on the item's card")
	}
	b.WriteString(".\n" +
		"- Your replies go to the person, not to your parent. When the person answers the item, dun tells you; your reply then is your report to your parent: " +
		"what they asked and what you answered, what you revised, and their decision.\n" +
		"- Anything beyond this item, the person takes to your parent.\n\n" +
		openLine("item", true))
	return b.String()
}

// endDiscussions ends the discussion of step: the person answered its
// item (what: the answer, as dund recorded it in the step). dund tells it
// by the one message verb, and its reply is its report to this session,
// a message from it (dund subject.go); then it ends. Off the caller's
// goroutine: the answer's handling does not wait on dund.
func (h *Harness) endDiscussions(step, what string) {
	link, err := h.subjectLink()
	if err != nil {
		return
	}
	text := "[dun] The person " + what + " The discussion is over. Reply now with your report to your parent, in a few lines: " +
		"what the person asked and what you answered, what you revised (and where), and their decision. Nothing else."
	h.bg.Go(func() {
		if err := link.EndSubject(context.Background(), step, text); err != nil {
			h.notifyQuietly(fmt.Sprintf("The discussion of your step %s did not end: %v", step, err))
		}
	})
}

// answeredWords is a plan-answer as the end of a discussion says it: an
// approval, a rejection or an answer, on its card or in words read by a
// chat (interpret). A question's node closes done too: only an approval's
// line says approved.
func answeredWords(c proto.PlanAnswerCtl) string {
	where := " on its card"
	if strings.Contains(c.Line, "read by its chat") {
		where = " in words"
	}
	switch {
	case c.Closes == string(taskgraph.Dropped):
		return "rejected the item" + where + ": " + c.Line
	case c.Closes == string(taskgraph.Done) && strings.Contains(c.Line, plansvc.ApprovedWords):
		return "approved the item" + where + "."
	}
	return "answered the item" + where + ": " + c.Line
}

// reviseToParent is a discussion's `dunctl propose`. An item
// discussion's change beyond its file (another file, an act that cannot
// be undone) is staged with its spawner, by a message; one to its own file
// is refused, naming write: it changes that itself (discussitem.go, Carl
// 2026-12-27). A step discussion's own item is refused, naming dunctl
// revise: it edits that in place (revise.go, Carl 2026-12-22).
func (h *Harness) reviseToParent(ctx context.Context, o plansvc.ProposeOpts) (string, error) {
	spawner, step := h.subjectParts()
	if c := closedOf(step); c != "" {
		return "", errClosedDiscussion(c, sessionAddress(spawner))
	}
	if id := yoursOf(step); id != "" {
		return "", errYoursDiscussion(id)
	}
	if ref := itemOf(step); ref != "" {
		// Its own file it changes itself; anything beyond it is staged,
		// never done (discussitem.go).
		if own := h.itemPath(ref); own != "" {
			for _, a := range o.Artifacts {
				for _, n := range []string{a.Name, a.Link} {
					if n != "" && !strings.Contains(n, "://") && filepath.Clean(h.itemPath(n)) == filepath.Clean(own) {
						return "", fmt.Errorf("%s is the file this chat is about: change it yourself with write (the person's request here is their approval for it); propose only what is beyond it", ref)
					}
				}
			}
		}
		if err := o.Check(); err != nil {
			return "", err
		}
		as, _ := json.Marshal(o.Artifacts)
		cmd := fmt.Sprintf("dunctl propose --artifacts %s --use %s --why %s --tldr %s --risks %s",
			shellQuote(string(as)), shellQuote(o.Use), shellQuote(o.Why), shellQuote(o.TLDR), shellQuote(o.Risks))
		if _, err := h.cfg.Peers.Send(ctx, 0, spawner, fmt.Sprintf("Discussing %s with the person: they want a change beyond that file. If you agree, propose it to them: %s", ref, cmd), true); err != nil {
			return "", fmt.Errorf("propose: %w", err)
		}
		return "Sent to your parent: it proposes the change to the person. Tell them so; nothing is done until they approve it.", nil
	}
	if id := reviewOf(step); id != "" {
		return "", fmt.Errorf("you discuss the review %s: it has no proposal of yours to revise; say how you would word an item, and the person decides on its card", id)
	}
	// The item discussed is revised in place, by the discussion itself
	// (revise.go): a second proposal beside it is what made the person's
	// identical cards (Carl 2026-12-22).
	return "", fmt.Errorf("you discuss step %s: revise it in place, dunctl revise %s with the revised artifacts, use, why, tldr and risks "+
		"(or withdraw it: dunctl withdraw %s --reason \"…\"); dunctl propose would make a second item beside it", step, step, step)
}
