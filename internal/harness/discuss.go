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
// root session's own plan has the root as its owner, so every such item
// was discussed in the one main chat. Discuss starts a sub-agent of this
// session for one item, keyed by its step: it is briefed with the item,
// answers the person's questions about it, researches, and revises it on
// request; its replies are the person's, not its parent's. Its parent
// hears the outcome: a revision, a reading of the person's words, a note
// the discussion sends it (dunctl agent tell --parent), and its report
// once the person answered the item (PlanAnswered ends it). A question's
// discussion records the person's answer, revises the question in place
// and tells its parent, as a proposal's does (Carl 2026-12-28).
//
// It never approves: the approval stays the person's act through the
// host (propose.go). A discussion's `dunctl propose` is not a proposal:
// it is the revision, sent to the parent (reviseToParent), which proposes
// it as a new item if it agrees.

// discussKey carries a discussion's step into spawnAgentFor, so the child
// is one from its first instant (its first run's settle must not report).
type discussKey struct{}

// discussSayKey carries a discussion's first message, the person's, into
// spawnAgentFor: its first run takes it in place of discussKickoff.
type discussSayKey struct{}

// DiscussResult is Discuss's answer (the control discuss's message).
type DiscussResult struct {
	// Agent is the discussion's sub-agent, 0 none (a lookup that found none).
	Agent int `json:"agent,omitempty"`
	// Started: this call started it.
	Started bool `json:"started,omitempty"`
	// Said: this call started it with say as its first message (no
	// kickoff turn); the caller sends it nowhere else.
	Said bool `json:"said,omitempty"`
}

// Discuss is the discussion of step's item: the sub-agent that discusses
// it, started when start and there is none. One per item: a second call
// for the same step answers with the same child, a reopen too. say is
// the person's first message: a discussion this call starts runs it as
// its first, with no kickoff turn (Said); an existing one is not told it.
func (h *Harness) Discuss(step, ask string, start bool, say string) (DiscussResult, error) {
	if h.parent != nil {
		return DiscussResult{}, errors.New(depthRefusal())
	}
	step = strings.TrimSpace(step)
	if sa := h.discussionOf(step); sa != nil {
		return DiscussResult{Agent: sa.num}, nil
	}
	if !start {
		return DiscussResult{}, nil
	}
	g := h.currentPlan()
	n := g.Get(step)
	if n == nil || !discussable(n) {
		return DiscussResult{}, fmt.Errorf("step %s holds no proposal or ask waiting on the person, and nothing it made or linked", step)
	}
	return h.startDiscussion(step, "discussion of step "+step, "discusses step "+step, discussBrief(g, n, ask), say)
}

// startDiscussion starts the discussion keyed key (a step, "yours:<id>",
// "review:<hex>"), briefed with brief: one sub-agent of this session,
// whose key is its record's from its first instant. The brief goes in
// its system prompt (Config.Brief), not its conversation (Carl
// 2026-12-27: "chatting has a large message that should be loaded as a
// part of its system prompt"); its first message is discussKickoff, and
// the desk shows the brief folded at the top of its chat (History's
// "brief" item, ChildHost.Brief live). With say (the person's first
// message), that is its first message instead: no kickoff turn before
// the person's words reach the model (Carl 2026-12-28, for veto).
func (h *Harness) startDiscussion(key, what, says, brief, say string) (DiscussResult, error) {
	say = strings.TrimSpace(say)
	if !h.agentSlotFree() {
		running, _ := h.residentAgents()
		return DiscussResult{}, fmt.Errorf("this session runs %d sub-agents (agents.max %d) or holds its most: Discuss again when one finishes", running, h.agentsMax())
	}
	var sa *subAgent
	e := &queuedSpawn{what: what, start: func(ctx context.Context, _ bool) (string, error) {
		ctx = context.WithValue(ctx, discussKey{}, key)
		if say != "" {
			ctx = context.WithValue(ctx, discussSayKey{}, say)
		}
		c, err := h.spawnAgentFor(ctx, brief, "", "", "", "", "", "")
		sa = c
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("agent #%d %s", sa.num, says), nil
	}}
	if _, queued, err := h.spawnGated(e); err != nil {
		return DiscussResult{}, err
	} else if queued || sa == nil {
		return DiscussResult{}, errors.New("no slot for it now: Discuss again when a sub-agent finishes")
	}
	return DiscussResult{Agent: sa.num, Started: true, Said: say != ""}, nil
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

// dismissDiscussion dismisses an ended discussion off the caller's
// goroutine, once after (nil: at once), then closes its gone channel.
// It runs in the parent's bg, so the parent's Close waits for quit's
// writes (the child's Close, its agent.json, the plan's release). Before
// 2026-12-28 it ran on a goroutine nobody waited for: closeAgents found
// sa.h already taken by quit and returned, and quit wrote the child's
// agent.json and the plan's .plan.json into a TempDir being removed
// (TestDiscussEnd_WaitsForTheCallInFlight on CI, run 52309910500).
// Refused, the parent is closing: its closeAgents stops the child.
func (s *subAgent) dismissDiscussion(after <-chan struct{}) {
	gone := s.goneCh()
	if !s.parent.bg.Go(func() {
		if after != nil {
			<-after
		}
		s.quit()
		close(gone)
	}) {
		close(gone)
	}
}

// closeDiscussion dismisses the discussion keyed key without a report:
// its owner was told by its host (a your ask), or there is none (a
// review).
func (h *Harness) closeDiscussion(key string) string {
	sa := h.discussionOf(key)
	if sa == nil {
		return "closed: no discussion of " + key
	}
	sa.mu.Lock()
	sa.discussEnd = true
	sa.mu.Unlock()
	sa.saveState()
	if sa.discussEnding() {
		sa.dismissDiscussion(nil)
	}
	return fmt.Sprintf("closed: agent #%d's discussion of %s ended", sa.num, key)
}

// reportsToParent: a discussion keyed key reports to its parent when it
// ends: a plan step's. A your ask's and a review's report to nobody (dund
// told the session; a review has no owner).
func reportsToParent(key string) bool { return yoursOf(key) == "" && reviewOf(key) == "" }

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

// discussionOf is the open discussion of step, nil none.
func (h *Harness) discussionOf(step string) *subAgent {
	if step == "" {
		return nil
	}
	for _, sa := range h.agentList() {
		sa.mu.Lock()
		mine := sa.discuss == step && !sa.discussEnd && sa.state != agentDismissed
		sa.mu.Unlock()
		if mine {
			return sa
		}
	}
	return nil
}

// discussBrief is a discussion's first message: the item as its parent's
// plan has it, the plan's goal, and what to do.
func discussBrief(g *taskgraph.Graph, n *taskgraph.Node, ask string) string {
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
			"- Tell your parent: at any time, what changed or what the person said: dunctl agent tell --parent \"<note>\". It waits on no answer; your report at the end still goes.\n")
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

// tellParent is a sub-agent's `dunctl agent tell --parent "<note>"`: a
// note to its parent now, which wakes it (Carl 2026-12-28: a question's
// discussion notifies its parent mid-discussion). It waits on no answer;
// a discussion's report at its end still goes.
func (h *Harness) tellParent(ctx context.Context, note string) (string, error) {
	note = strings.TrimSpace(note)
	if h.self == nil || h.parent == nil {
		return "", errors.New("--parent is a sub-agent's: this session has no parent")
	}
	if note == "" {
		return "", errors.New(`a note: dunctl agent tell --parent "<what changed, what the person said>"`)
	}
	who, then := fmt.Sprintf("child %d", h.self.num), ""
	if key, _ := h.self.discussState(); yoursOf(key) != "" {
		id := yoursOf(key)
		who = fmt.Sprintf("agent #%d, the discussion of your ask %s%s,", h.self.num, id, h.yoursWords(ctx, id))
		then = yoursNoteThen(id)
	} else if key != "" {
		if h.parent.currentPlan().Get(key) != nil {
			key = "your step " + key
		}
		who = fmt.Sprintf("agent #%d, the discussion of %s,", h.self.num, key)
	} else if h.cfg.Step != "" {
		who = fmt.Sprintf("step %s: child %d", h.cfg.Step, h.self.num)
	}
	h.self.notify(fmt.Sprintf("%s tells you: %s\n%sA note: it waits on no answer (dunctl agent tell --child %d \"…\" reaches it).", who, note, then, h.self.num))
	return "Told your parent; it reads the note in its next turn. Go on.", nil
}

// discussState is s's discussion: its step ("" it is none) and whether
// it is ending (the person answered its item).
func (s *subAgent) discussState() (step string, end bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.discuss, s.discussEnd
}

// endDiscussions ends the discussion of step: the person answered its
// item (what: the answer, as dund recorded it in the step). The child is
// told after its tool call in flight, and its reply is its report to the
// parent (settleReporting); then it is dismissed. A stopped one (its engine restarted since) reports in
// dun's words.
func (h *Harness) endDiscussions(step, what string) {
	sa := h.discussionOf(step)
	if sa == nil {
		return
	}
	sa.mu.Lock()
	sa.discussEnd = true
	stopped := sa.h == nil
	sa.mu.Unlock()
	sa.saveState()
	if stopped {
		if !sa.discussEnding() {
			return
		}
		h.notifyChildEnded(sa.num, fmt.Sprintf("agent #%d's discussion of your step %s ended: the person %s It was stopped and reports nothing more.", sa.num, step, what))
		sa.dismissDiscussion(nil)
		return
	}
	// After the call in flight: the interpret whose answer ended the item
	// runs to its end, and the report covers it (UserInput.AfterCall).
	sa.tellInput(UserInput{AfterCall: true, Text: "[dun] The person " + what + " The discussion is over. Reply now with your report to your parent, in a few lines: " +
		"what the person asked and what you answered, what you revised (and where), and their decision. Nothing else."})
}

// discussReport is an ended discussion's report to its parent.
func (s *subAgent) discussReport(step string) string {
	_, _, final, _ := s.snapshot()
	if strings.TrimSpace(final) == "" {
		final = "(none: it ended without a reply)"
	}
	return fmt.Sprintf("agent #%d's discussion of your step %s with the person ended; it is dismissed.\nreport: %s", s.num, step, final)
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
// be undone) is staged with its parent; one to its own file is refused,
// naming write: it changes that itself (discussitem.go, Carl
// 2026-12-27). A step discussion's own item is refused, naming dunctl
// revise: it edits that in place (revise.go, Carl 2026-12-22).
func (h *Harness) reviseToParent(o plansvc.ProposeOpts) (string, error) {
	sa := h.self
	if sa == nil || h.parent == nil {
		return "", errors.New("propose: this discussion has no parent to revise with")
	}
	step, _ := sa.discussState()
	if id := yoursOf(step); id != "" {
		return "", errYoursDiscussion(id)
	}
	if ref := itemOf(step); ref != "" {
		// Its own file it changes itself; anything beyond it is staged,
		// never done (discussitem.go).
		if own := h.parent.itemPath(ref); own != "" {
			for _, a := range o.Artifacts {
				for _, n := range []string{a.Name, a.Link} {
					if n != "" && !strings.Contains(n, "://") && filepath.Clean(h.parent.itemPath(n)) == filepath.Clean(own) {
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
		h.parent.notifyAndWake(fmt.Sprintf("agent #%d, discussing %s with the person: they want a change beyond that file. If you agree, propose it to them: %s", sa.num, ref, cmd))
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

// discussEnding takes an ended discussion's end (its report and its
// dismissal) for the caller: true once, false after. A run that settles
// after the end-tell's reply, or a second answer, ends nothing again
// (closing its gone channel twice panicked).
func (s *subAgent) discussEnding() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discussOver {
		return false
	}
	s.discussOver = true
	return true
}

// goneCh is closed once an ended discussion is dismissed.
func (s *subAgent) goneCh() chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.discussGone == nil {
		s.discussGone = make(chan struct{})
	}
	return s.discussGone
}
