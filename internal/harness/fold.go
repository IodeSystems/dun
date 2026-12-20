package harness

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/proto"
)

// What a fold is asked for (USER 2026-10-30: "500 tokens doesn't sound like
// much. It should be tuned to the pressure, and it should be with thinking
// off"). Both folds — agentkit's under budget pressure, and the rescue fold
// when the endpoint overflows (rescue.go) — size their summary from what they
// fold (agent.DefaultSummaryTokens), cap the completion to match, and are
// told what the session is for and what is in flight. Thinking is off but
// for one request: the fold that carries the session's prefix (below).

// foldOpts are a fold call's request options: the fold role's effort
// (roles.go), lowest: none where the model can turn thinking off, else the
// lowest level it takes (the profile's clamp; Config.EffortOff is pinned in
// the record as what none sends). A summarizer that thinks spends its budget
// before it writes; on a server whose default thinks, that was thousands of
// tokens per fold. A staged fold (agentkit's own worker system prompt) and
// the rescue fold (rescue.go, its own system prompt too) send these: neither
// shares the session's cache, so thinking buys them nothing.
//
// The fold that carries the session's prefix (SessionPrefix) does not: it
// is sent with the session's own effort and thinking fields
// (prefixFoldOpts; USER 2026-12-08, reversing 2026-10-30's thinking off for
// this one case). Measured on basalt that day: the prefix fold went out with
// reasoning_effort "none" while the session ran at medium, and basalt's
// qwen4 template puts "Reasoning effort is set to <level>." ahead of the
// system prompt, so the fold shared no cache with the session and read 0%
// cached; the same fold replayed at medium read 95% cached. On Anthropic a
// changed thinking setting drops the cached messages too. The thinking a
// fold now pays for is small beside the input it no longer pays for, per
// 100k-token fold about $0.03 against $0.27 saved on Sonnet, $0.002 against
// $0.02 on DeepSeek.
func (h *Harness) foldOpts() *llm.ChatOpts { return h.roleOpts("fold") }

// prefixFoldOpts are opts (the fold's, with the summary's MaxTokens) for the
// fold request that carries the session's prefix: the effort and thinking
// fields the session's main rounds send (mainRoundOpts), so the rendered
// prompt and the cache identity are the session's, with MaxTokens raised to
// hold the thinking those fields allow on top of the summary. PromptCacheKey
// and the rest are opts' (agentkit fills the session's key). Before a main
// round has set its options there is no cache to match: opts with room to
// think when thinking cannot be off (foldThinkingRoom). opts is not changed.
//
// MaxTokens: thinking spends from the same cap as the summary, so the cap is
// the summary's (agent.SummaryCap, as agentkit set it) plus the thinking the
// session's fields allow — the round's explicit thinking budget
// (ReasoningBudgetTokens: agentkit caps the level's budget by it, and on
// llama.cpp it is the stop), else the round's whole output allowance (its
// MaxTokens: with no explicit budget the level's own budget is under it, or
// the server's default decides), else foldThinkingRoom's room (the summary's
// cap again, at least foldThinkMin). Held to foldOutLimit and never under
// the summary's cap. At effort none nothing is added. So a session thinking
// at its full budget still leaves the summary its cap, and the summary is not
// cut because thinking spent it; where the output limit binds, the cut retry
// (call) is what is left. The raise fits the window: agentkit cuts the
// prefix fold's history to the Shaper's budget (prefixCut), which is the
// window less outputReserve (shapingBudget), and foldOutLimit is at most
// maxOutputTokens, under that reserve.
func (h *Harness) prefixFoldOpts(opts *llm.ChatOpts) *llm.ChatOpts {
	main, ok := h.mainRoundOpts()
	if !ok {
		return h.foldThinkingRoom(opts)
	}
	o := llm.ChatOpts{}
	if opts != nil {
		o = *opts
	}
	o.Effort, o.ReasoningBudgetMessage = main.Effort, main.ReasoningBudgetMessage
	o.ReasoningBudgetTokens = nil
	if main.ReasoningBudgetTokens != nil {
		n := *main.ReasoningBudgetTokens
		o.ReasoningBudgetTokens = &n
	}
	if summary := o.MaxTokens; summary > 0 && o.Effort != llm.EffortNone {
		think := max(summary, foldThinkMin)
		switch {
		case main.ReasoningBudgetTokens != nil && *main.ReasoningBudgetTokens > 0:
			think = *main.ReasoningBudgetTokens
		case main.MaxTokens > 0:
			think = main.MaxTokens
		}
		o.MaxTokens = h.foldCapLimit(summary, summary+think)
	}
	return &o
}

// mainRoundOpts are the options the session's main rounds send, as the last
// round set them (roundOpts, on Session.ChatOpts, which every round copies);
// false before a round has. Read under foldMu, as roundOpts writes them.
func (h *Harness) mainRoundOpts() (llm.ChatOpts, bool) {
	if h.Session == nil || h.Session.ChatOpts == nil {
		return llm.ChatOpts{}, false
	}
	if _, set := h.sentEffort.Load().(string); !set { // sessionOpts(RoleMain) has run
		return llm.ChatOpts{}, false
	}
	return *h.Session.ChatOpts, true
}

// roleOpts are new request options with side call role's effort, clamped
// to the session's model.
func (h *Harness) roleOpts(role string) *llm.ChatOpts {
	o := &llm.ChatOpts{}
	h.sessionOpts(o, role)
	return o
}

// foldTask is what a fold is told the session is for (agent.Shaper.TaskFunc):
// the plan and the work in flight, from dun's own records rather than from
// the conversation being folded, which is what loses them. Empty when there
// is neither: agentkit then uses the system prompt.
func (h *Harness) foldTask() string {
	var parts []string
	// The current ask, before anything else: a fold reads only the oldest
	// entries, and on a long tool-heavy turn the ask is one of them (the
	// pristine tail fills with tool entries). Also puts it on the plan.
	if a := h.noteAsk(context.Background()); a.text != "" {
		parts = append(parts, "# Current ask (copy it verbatim into the summary)\n"+a.block())
	}
	if b := h.planOpenSansAsk(); b != "" {
		parts = append(parts, "# Plan\n"+b)
	}
	if f := h.inFlight(); f != "" {
		parts = append(parts, "# In flight\n"+f)
	}
	if r := h.recordFacts(); r != "" {
		parts = append(parts, "# Facts from records\n"+r)
	}
	return strings.Join(parts, "\n\n")
}

// testCmdRe matches a command that is a test run: "go test", "make test",
// "npm test", "cargo test", "pytest", "pytest-quickstart", etc.
var testCmdRe = regexp.MustCompile(`(?i)^\s*(go\s+test|make\s+(test|unit-test|integration-test)|npm\s+test|yarn\s+test|pnpm\s+test|cargo\s+test|pytest|python\s+-m\s+pytest|jest|vitest)`)

// recordFacts returns the facts dun can compute from its own records: files
// changed, commits, the last test verdict, and the folded span's sidecar
// paths. These go in from records, not from the summarizer.
func (h *Harness) recordFacts() string {
	var facts LedgerFacts
	// Accumulate from the open turn.
	h.ledger.mu.Lock()
	if h.ledger.open {
		facts.add(h.ledger.facts)
	}
	h.ledger.mu.Unlock()
	facts.capLists()

	var lines []string

	// Files changed.
	if len(facts.Files) > 0 {
		var files []string
		for _, f := range facts.Files {
			s := f.Path
			if f.Added > 0 || f.Removed > 0 {
				s += fmt.Sprintf(" (+%d −%d)", f.Added, f.Removed)
			}
			if f.Created {
				s += " [new]"
			}
			if f.Deleted {
				s += " [deleted]"
			}
			if f.MovedTo != "" {
				s += " → " + f.MovedTo
			}
			files = append(files, "- "+s)
		}
		sort.Strings(files)
		lines = append(lines, "Files changed:\n"+strings.Join(files, "\n"))
	}

	// Commits.
	if len(facts.Commits) > 0 {
		var commits []string
		for _, c := range facts.Commits {
			// A hash can be shorter than 8 (git's abbreviation is 7 by
			// default): cutting it blindly panicked the engine on every fold.
			h := c.Hash
			if len(h) > 8 {
				h = h[:8]
			}
			commits = append(commits, "- "+h+" "+c.Subject)
		}
		lines = append(lines, "Commits:\n"+strings.Join(commits, "\n"))
	}

	// Last test verdict.
	if v := lastTestVerdict(facts.Cmds); v != "" {
		lines = append(lines, "Last test: "+v)
	}

	// Folded span's sidecar paths.
	if paths := foldedSpanPaths(h.cfg.SessionFile); len(paths) > 0 {
		lines = append(lines, "Folded spans:\n"+strings.Join(paths, "\n"))
	}

	return strings.Join(lines, "\n\n")
}

// lastTestVerdict finds the last command that looks like a test run and
// returns its verdict ("pass", "fail (exit 1)", etc.).
func lastTestVerdict(cmds []LedgerCmd) string {
	for i := len(cmds) - 1; i >= 0; i-- {
		c := cmds[i]
		if !testCmdRe.MatchString(c.Command) {
			continue
		}
		switch {
		case c.Failed:
			if c.Verdict != "" {
				return fmt.Sprintf("fail (%s)", c.Verdict)
			}
			return fmt.Sprintf("fail (exit %d)", c.Exit)
		case c.Job > 0:
			return "test job #" + strconv.Itoa(c.Job)
		default:
			return "pass"
		}
	}
	return ""
}

// foldedSpanPaths lists the sidecar .md files in the session's folds
// directory, one per line.
func foldedSpanPaths(sessionFile string) []string {
	if sessionFile == "" {
		return nil
	}
	paths, _ := filepath.Glob(filepath.Join(foldsDir(sessionFile), "*.md"))
	sort.Strings(paths)
	var out []string
	for _, p := range paths {
		out = append(out, "- "+p)
	}
	return out
}

// inFlight is the work still running, one line each: background jobs not
// finished, and children not dismissed with their task.
func (h *Harness) inFlight() string {
	var lines []string
	for _, j := range h.bgJobList() {
		j.mu.Lock()
		done := j.done
		j.mu.Unlock()
		if !done {
			lines = append(lines, "- job "+j.status())
		}
	}
	for _, sa := range h.agentList() {
		if state, _, _, _ := sa.snapshot(); state == agentDismissed {
			continue
		}
		line := "- agent " + sa.line()
		if w := sa.where(); w != "" {
			line += " on " + w
		}
		lines = append(lines, line+" — task: "+oneLine(sa.prompt, 160))
	}
	return strings.Join(lines, "\n")
}

// foldRestoreCap is how much of a child's task, or a job's command, the
// after-fold notice quotes. The task is why the child exists; a one-line
// excerpt (inFlight's 160) is not enough to act on, and the whole of a long
// brief would cost every fold its size again.
const foldRestoreCap = 1000

// foldRestoreNote is what the model is told right after a fold: the work that
// is still alive, with each one's id, start time, how long it has run, and the
// command or task that started it. The summary may have lost all of it — the
// fold is TOLD what is in flight (foldTask), but nothing makes it write that
// down — and a model that does not know a job is running starts it again.
// Empty when nothing is in flight.
func (h *Harness) foldRestoreNote() string {
	now := time.Now()
	var head []string
	if a := h.askNow(); a.text != "" {
		head = append(head, "The current ask, verbatim:\n<ask>\n"+a.block()+"\n</ask>")
	}
	// Without the rolling ask node: the ask is printed above, once.
	if b := h.planOpenSansAsk(); b != "" {
		head = append(head, "Open plan:\n"+b)
	}
	var lines []string
	for _, j := range h.bgJobList() {
		j.mu.Lock()
		done, started, written, command := j.done, j.started, j.written, j.command
		j.mu.Unlock()
		if done {
			continue
		}
		lines = append(lines, fmt.Sprintf("- job #%d — RUNNING now · started %s · running %s · %d bytes out — `%s`",
			j.id, started.Format("15:04:05"), roundDur(now.Sub(started)), written, oneLine(command, foldRestoreCap)))
	}
	for _, sa := range h.agentList() {
		state, status, _, since := sa.snapshot()
		if state == agentDismissed {
			continue
		}
		sa.mu.Lock()
		started, prompt := sa.started, sa.prompt
		sa.mu.Unlock()
		what := string(state)
		if state == agentRunning {
			what = "RUNNING now"
		}
		line := fmt.Sprintf("- agent #%d — %s", sa.num, what)
		if !started.IsZero() {
			// since is this run's length: still growing while running, fixed
			// once the run ended (snapshot) — so "ran", not "idle for".
			verb := "ran"
			if state == agentRunning {
				verb = "running"
			}
			line += fmt.Sprintf(" · started %s · %s %s", started.Format("15:04:05"), verb, roundDur(since))
		}
		if status != "" {
			line += " · " + status
		}
		lines = append(lines, line+" — task: "+oneLine(prompt, foldRestoreCap))
	}
	if len(lines) > 0 {
		head = append(head, "This work is still alive; do not start it again. "+
			"jobs(...) reports on any of it.\n"+strings.Join(lines, "\n"))
	}
	if len(head) == 0 {
		return ""
	}
	return "Context was just compacted; the summary may have dropped detail.\n" + strings.Join(head, "\n\n")
}

// ── the current ask ─────────────────────────────────────────────────────

// foldAskCap is how much of the ask the after-fold note quotes, and
// foldLaterCap how much of each correction. Past it the note says so; the
// plan node holds the whole text.
const (
	foldAskCap   = 8000
	foldLaterCap = 2000
)

// askTag marks the one plan node that holds the current ask.
const askTag = proto.AskTag

// foldAsk is the turn's ask: the latest user message, and what the person
// typed mid-turn after it (kindDelivered).
type foldAsk struct {
	id    string
	text  string
	at    int64 // CreatedAt, to tell a newer message from the cached one
	later []askLater
}

// askLater is a message typed while the agent worked.
type askLater struct {
	id   string
	text string
	at   int64
}

func capText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + " …[truncated]"
}

// block is the ask as the model reads it: the first message, then each later
// one under "then, mid-turn:", each capped.
func (a foldAsk) block() string {
	b := capText(a.text, foldAskCap)
	for _, l := range a.later {
		b += "\n\nthen, mid-turn:\n" + capText(l.text, foldLaterCap)
	}
	return b
}

// full is the whole ask, uncapped, for the plan node.
func (a foldAsk) full() string {
	b := a.text
	for _, l := range a.later {
		b += "\n\nthen, mid-turn:\n" + l.text
	}
	return b
}

// askNow is the remembered ask, without reading the store.
func (h *Harness) askNow() foldAsk {
	h.askMu.Lock()
	defer h.askMu.Unlock()
	a := h.ask
	a.later = append([]askLater(nil), a.later...)
	return a
}

// noteAsk finds the turn's ask and remembers it, and writes it to the plan's
// one ask node. Mechanical: no model call.
//
// Remembered, not read each time: once a fold has subsumed the ask, the store
// no longer holds it, and the next fold of the same turn would look for it in
// vain. A user entry newer than the remembered one replaces it, and its
// corrections with it. Only agent.KindUser and kindDelivered count (a
// mid-turn user entry, midreply.go, is a correction like kindDelivered): asides,
// notices and the settle prompts are notifications, so they never read as the
// ask. A delivered message is never folded (Context leaves it out), so History
// still has it.
//
// A child has no ask of its own to protect: its brief is pinned (harness.go).
func (h *Harness) noteAsk(ctx context.Context) foldAsk {
	if h.isChild() || h.store == nil {
		return foldAsk{}
	}
	entries := h.store.History()
	h.askMu.Lock()
	for _, e := range entries {
		if !turnInput(e) || strings.TrimSpace(e.Content) == "" {
			continue
		}
		if e.CreatedAt > h.ask.at || (e.CreatedAt == h.ask.at && e.ID > h.ask.id) {
			h.ask = foldAsk{id: e.ID, text: e.Content, at: e.CreatedAt}
		}
	}
	if h.ask.text == "" {
		h.seedAskFromNode(entries)
	}
	if h.ask.text != "" {
		for _, e := range entries {
			if (e.Kind != kindDelivered && !midTurnUser(e)) || strings.TrimSpace(e.Content) == "" || e.CreatedAt < h.ask.at {
				continue
			}
			seen := false
			for _, l := range h.ask.later {
				seen = seen || l.id == e.ID
			}
			if !seen && e.ID != h.ask.id {
				h.ask.later = append(h.ask.later, askLater{id: e.ID, text: e.Content, at: e.CreatedAt})
			}
		}
		sort.SliceStable(h.ask.later, func(i, j int) bool { return h.ask.later[i].at < h.ask.later[j].at })
	}
	h.askMu.Unlock()
	a := h.askNow()
	if a.text != "" {
		h.planAsk(ctx, a)
	}
	return a
}

// seedAskFromNode restores the ask after a resume: the store holds no user
// entry for it once a fold took it, but the ask node's details still do. Its
// text splits back into the first message and the mid-turn ones. Everything
// in the store now is already in the node, so only delivered messages newer
// than the store's latest entry are added after this. Called with askMu held.
func (h *Harness) seedAskFromNode(entries []agent.Entry) {
	g, err := planStore{h}.View(context.Background())
	if err != nil {
		return
	}
	n := askNode(&g)
	if n == nil {
		return
	}
	body := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(n.Details), askTag))
	parts := strings.Split(body, "\n\nthen, mid-turn:\n")
	if strings.TrimSpace(parts[0]) == "" {
		return
	}
	var at int64
	for _, e := range entries {
		at = max(at, e.CreatedAt)
	}
	h.ask = foldAsk{id: "node-" + n.ID, text: parts[0], at: at}
	for i, l := range parts[1:] {
		h.ask.later = append(h.ask.later, askLater{id: "node-" + n.ID + "-" + strconv.Itoa(i), text: l, at: at})
	}
}

// askNode is the open plan node holding the ask, nil when there is none.
func askNode(g *taskgraph.Graph) *taskgraph.Node {
	for _, n := range g.Nodes {
		if planOpen(n) && strings.Contains(n.Details, askTag) {
			return n
		}
	}
	return nil
}

// planAsk writes the ask to the plan's one ask node, in progress: made when
// there is none open, rewritten when the ask changed. One per session, not
// one per ask. A node the model or the person closed is left closed, and the
// next ask makes a new one: at most one is ever open.
func (h *Harness) planAsk(ctx context.Context, a foldAsk) {
	details := strings.TrimSpace(a.full() + "\n\n" + askTag)
	title := "Current ask: " + oneLine(a.text, 100)
	// Unchanged: leave the file as it is (noteAsk calls this on every fold).
	if n := askNode(h.currentPlan()); n != nil && n.Details == details && n.Title == title {
		return
	}
	// Through planEdit, not the store alone: the plan file is the plan's
	// edit surface, so a store change that skips it leaves the ask node
	// out of the file dunctl plan show and the store both report.
	err := h.planEdit(func(g *taskgraph.Graph) error {
		if n := askNode(g); n != nil {
			if n.Details == details && n.Title == title {
				return nil
			}
			doing := taskgraph.Doing
			p := taskgraph.Patch{Title: &title, Details: &details}
			if n.Status == taskgraph.Todo {
				p.Status = &doing
			}
			return g.Update(n.ID, p)
		}
		n, err := g.Add(taskgraph.Node{
			Title:    title,
			Details:  details,
			DoneWhen: "the ask is answered or carried out",
		})
		if err != nil {
			return err
		}
		return g.SetStatus(n.ID, taskgraph.Doing, "")
	})
	if err != nil {
		log.Printf("dun: fold: ask not written to the plan: %v", err)
	}
}

// clearAsk forgets the ask and drops its plan node: the conversation it was
// asked in is gone (Reset).
func (h *Harness) clearAsk() {
	h.askMu.Lock()
	h.ask = foldAsk{}
	h.askMu.Unlock()
	if askNode(h.currentPlan()) == nil {
		return
	}
	// Through planEdit, as planAsk: the drop must reach the plan file too.
	_ = h.planEdit(func(g *taskgraph.Graph) error {
		if n := askNode(g); n != nil {
			return g.SetStatus(n.ID, taskgraph.Dropped, "the conversation was cleared")
		}
		return nil
	})
}

// planOpenSansAsk is planOpen without the ask node, for text that prints the
// ask itself.
func (h *Harness) planOpenSansAsk() string {
	g, err := planStore{h}.View(context.Background())
	if err != nil {
		return ""
	}
	var keep []*taskgraph.Node
	for _, n := range g.Nodes {
		if !strings.Contains(n.Details, askTag) {
			keep = append(keep, n)
		}
	}
	g.Nodes = keep
	return g.Brief("")
}

// ── the summary: what it must hold, and the check ───────────────────────

// foldSections are the headings a fold summary must have, in this order.
var foldSections = []string{"## Ask", "## Done", "## Learned", "## Next"}

// foldSummaryPrompt is the fold's instructions (agent.Shaper.SummaryPrompt):
// the task, then the four sections, then the size.
func foldSummaryPrompt(task string, budget int) string {
	var b strings.Builder
	// First, before the task: on the prefix path this message follows the
	// whole agentic history with the session's tools attached, and a model
	// that reads the task first takes its next step (a tool call, no text)
	// instead of summarizing (TB2 mailman, 2026-12-05).
	b.WriteString("STOP working on the task. This message asks only for a written summary of the session's events " +
		"(the conversation above, or the numbered list below). Do not call any tool; reply with text only.\n\n")
	if task = strings.TrimSpace(task); task != "" {
		b.WriteString("The session these events belong to has this task:\n<task>\n" + task + "\n</task>\n\n")
	}
	fmt.Fprintf(&b, "Summarize the events in about %d tokens, no more. Shorter is better: "+
		"every line must be something the work needs after the events are gone. "+
		"Write exactly these four sections, with these headings:\n"+
		"## Ask\nThe current ask, copied word for word from the task above (or from the user's latest request below if the task has none). Never paraphrase it. Add any mid-turn correction after it.\n"+
		"## Done\nWhat was changed, run or decided, one line each.\n"+
		"## Learned\nFacts, causes, decisions with their reason, approaches ruled out, and file:line, identifier and commit references.\n"+
		"## Next\nThe next concrete steps, in order, including work still running.\n"+
		"Drop tool output that bears on none of these. Output the summary only, no preamble, starting with ## Ask.\n\n", budget)
	return b.String()
}

// foldSummaryProblems is what is wrong with a fold summary, nil when nothing:
// a section missing, or the ask not in it. The ask is matched on its first
// 300 characters with whitespace folded, so a summary that re-wraps it passes
// and one that paraphrases it does not. Later corrections are not required
// (foldRestoreNote carries them). With no ask, only the sections count.
func foldSummaryProblems(summary string, ask string) []string {
	var bad []string
	low := strings.ToLower(summary)
	for _, s := range foldSections {
		if !strings.Contains(low, strings.ToLower(s)) {
			bad = append(bad, "the section "+s+" is missing")
		}
	}
	if a := strings.Join(strings.Fields(ask), " "); a != "" {
		if r := []rune(a); len(r) > 300 {
			a = string(r[:300])
		}
		if !strings.Contains(strings.Join(strings.Fields(summary), " "), a) {
			bad = append(bad, "the ask is not copied word for word under ## Ask")
		}
	}
	return bad
}

// foldRunner wraps the Shaper's Runner, which carries only the fold calls.
// agentkit v0.29.0 gives the host no hook between the summary and its commit
// (OnCompactionComplete fires after Store.Compact), so the check sits here, on
// the call itself: a summary that fails is asked for once more, with the
// failure stated. A second failure is kept: foldRestoreNote carries the ask
// and the plan whatever the summary holds.
type foldRunner struct {
	inner agent.LLMRunner
	h     *Harness
	// sh is the Shaper whose folds these are: its SessionPrefix tells the
	// prefix fold's request (prefixFold). nil: none is.
	sh *agent.Shaper
}

// prefixFold reports msgs is the fold request that carries the session's
// prefix: its system message is the session's (SessionPrefix.System). A
// staged fold sends agentkit's own worker system prompt.
func (r foldRunner) prefixFold(msgs []llm.Message) bool {
	if r.sh == nil || r.sh.SessionPrefix.System == "" || len(msgs) == 0 {
		return false
	}
	return msgs[0].Role == "system" && msgs[0].Content == r.sh.SessionPrefix.System
}

// ChatStream checks a fold request; any other passes through. agent.IsFold
// tells them apart (agentkit v0.34.0): a fold's first request sends the
// session's own system, so the system prompt does not.
func (r foldRunner) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	if !agent.IsFold(ctx) {
		return r.inner.ChatStream(ctx, msgs, tools, opts)
	}
	// The model-free rung (shapedBuild, foldfallback.go): no call, a summary from dun's own
	// records.
	if why, ok := r.h.foldNoModelWhy(); ok {
		return replay(r.h.recordsSummary(why, msgs), ""), nil
	}
	ask := r.h.askNow().text
	if r.prefixFold(msgs) {
		opts = r.h.prefixFoldOpts(opts) // the session's effort, for its cache (foldOpts)
	} else {
		opts = r.h.foldThinkingRoom(opts)
	}
	text, calls, errMsg, err := r.call(ctx, msgs, tools, opts)
	blank := err == nil && errMsg == "" && strings.TrimSpace(text) == ""
	if err == nil && (errMsg == sideEmptyReply || errMsg == foldCutEmpty || blank) {
		// Nothing but thinking, cut twice with nothing written (call retries
		// a cut and keeps a cut summary that has text), or no text at all: once more
		// with thinking off, twice the room, and no tools. A prefix fold
		// sends the session's tools (tool_choice none), and after a long
		// agentic history the model may take the next step of the task
		// instead of summarizing: a tool call and no text (TB2 mailman,
		// 2026-12-05). A fold that fails anyway fails the build, which has
		// its own fallback (foldfallback.go).
		why := errMsg
		if blank {
			why = "no text"
			if calls > 0 {
				why = fmt.Sprintf("no text, %d tool call(s): the model went on with the task", calls)
			}
		}
		retry := r.h.foldRetryOpts(opts)
		retry.ToolChoice = ""
		log.Printf("dun: fold summary failed (%s) at max_tokens %d; retrying once with thinking off, no tools and max_tokens %d",
			why, optsMax(opts), optsMax(retry))
		opts, tools, msgs = retry, nil, withLastNote(msgs, foldTextOnly)
		text, _, errMsg, err = r.call(ctx, msgs, tools, opts)
	}
	if err != nil || errMsg != "" {
		return replay(text, errMsg), err
	}
	if strings.TrimSpace(text) == "" {
		// An error, not a blank summary: agentkit would refuse it with a less
		// useful one ("model returned empty summary"), and the build's
		// fallback is what follows either way.
		return replay("", sideEmptyReply), nil
	}
	// The Shaper sends a long fold in stages and the runner cannot tell the
	// last from the others (the call carries no marker), so every stage is
	// held to the full check; a stage that fails costs one more call.
	if first := foldSummaryProblems(text, ask); len(first) > 0 && len(msgs) > 0 {
		log.Printf("dun: fold summary rejected (%s); the reply began %q; asking once more", strings.Join(first, "; "), oneLine(text, 160))
		retry := withLastNote(msgs, "Your previous summary was rejected: "+strings.Join(first, "; ")+
			". Write it again with the four sections and the ask copied word for word. "+foldTextOnly)
		t2, _, e2, err2 := r.call(ctx, retry, tools, opts)
		switch {
		case err2 != nil || e2 != "":
			log.Printf("dun: fold summary retry failed (%v %s); keeping the first", err2, e2)
		case strings.TrimSpace(t2) == "":
			log.Printf("dun: fold summary retry was empty; keeping the first")
		default:
			// The retry stands only if it is better: it passes, or has
			// strictly fewer problems than the first.
			second := foldSummaryProblems(t2, ask)
			if len(second) == 0 || len(second) < len(first) {
				text = t2
			}
			if len(second) > 0 {
				log.Printf("dun: fold summary still rejected (%s); kept, the restore note covers it", strings.Join(second, "; "))
			}
		}
	}
	return replay(text, ""), nil
}

// foldThinkMin is the least room foldThinkingRoom adds for thinking.
const foldThinkMin = 4096

// foldThinkingRoom is opts with room for thinking on top of the summary's
// cap when the fold cannot turn thinking off: its effort is not none (the
// model refuses none, or the provider's effort_off pins a level). Thinking
// spends from the same max_tokens as the summary, and agent.SummaryCap sizes
// the summary alone: Qwen at reasoning_effort low spent all of it, and the
// fold was cut (Terminal-Bench, 2026-12-05). opts is not changed.
func (h *Harness) foldThinkingRoom(opts *llm.ChatOpts) *llm.ChatOpts {
	if opts == nil || opts.MaxTokens <= 0 || opts.Effort == llm.EffortNone {
		return opts
	}
	o := *opts
	o.MaxTokens = h.foldCapLimit(o.MaxTokens, o.MaxTokens+max(o.MaxTokens, foldThinkMin))
	return &o
}

// foldRetryOpts are a failed fold's second request: cutRetryOpts (thinking
// off, twice the cap) held to the session's response cap and the model's
// output limit. opts is not changed.
func (h *Harness) foldRetryOpts(opts *llm.ChatOpts) *llm.ChatOpts {
	return cutRetryOpts(opts, h.foldOutLimit())
}

// foldOutLimit is the most a fold's reply may be: the session's response
// cap, or the model's output limit when that is lower.
func (h *Harness) foldOutLimit() int {
	lim := maxOutputTokens()
	if l := h.outputLimit(); l > 0 && l < lim {
		lim = l
	}
	return lim
}

// foldCapLimit is want, bounded by foldOutLimit, and never under was.
func (h *Harness) foldCapLimit(was, want int) int {
	return max(was, min(want, h.foldOutLimit()))
}

// sessionPrefix is the prefix a fold's first request sends ahead of the
// history (agent.Shaper.SessionPrefix, agentkit v0.33.1; a fold too big for
// one request since v0.34.0), so the provider serves the history from the
// session's cache; before, the fold read all of it uncached under the
// compaction worker's own prompt. system is the string
// agent.Session passes to Build: Turn's effective system, heredoc tool text
// and slot note included, the bytes the round sends. The tools are the
// round's (forkTools): the session's tools on the native transport, none on
// heredoc, where the schemas are in the system prompt. Set at every build
// (measuredBuild), so a change to the tools or the prompt (a server
// starting, /rag on) reaches the next fold.
func sessionPrefix(s *agent.Session, system string) agent.SessionPrefix {
	tools, _ := forkTools(s)
	return agent.SessionPrefix{System: system, Tools: tools}
}

// call is one summarizer call, measured as side-call kind "fold" (USER
// 2026-11-18): a shaper fold stage is up to two calls (the first and its
// retry), and neither showed in /usage or any spend view before.
// toolCalls counts the tool calls in the replies (a fold that went on with
// the task instead of summarizing).
func (r foldRunner) call(ctx context.Context, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (text string, toolCalls int, errMsg string, err error) {
	var n atomic.Int64
	r.inner = toolCallCounter{inner: r.inner, n: &n}
	text, errMsg, cut, err := r.once(ctx, msgs, tools, opts)
	if err != nil || errMsg != "" || !cut {
		return text, int(n.Load()), errMsg, err
	}
	// Cut at the length ceiling (thinking shares max_tokens on OpenAI-style
	// APIs, so a thinking model can spend the cap before it writes): once
	// more with thinking off and a larger cap. The first reply stays if the
	// retry fails, is empty, or is cut again.
	retry := cutRetryOpts(opts, r.h.outputLimit())
	log.Printf("dun: fold summary was cut at %d tokens; once more with thinking off and %d", optsMax(opts), optsMax(retry))
	t2, e2, cut2, err2 := r.once(ctx, msgs, tools, retry)
	if err2 == nil && e2 == "" && strings.TrimSpace(t2) != "" {
		text, opts, cut = t2, retry, cut2
	}
	if cut {
		if strings.TrimSpace(text) == "" {
			return "", int(n.Load()), foldCutEmpty, nil
		}
		r.h.noteCutSummary("fold", optsMax(opts))
	}
	return text, int(n.Load()), "", nil
}

// foldCutEmpty is call's error for a summary cut at the length ceiling,
// retried, and still without text.
const foldCutEmpty = "the reply was cut at the length limit and had nothing in it"

// once is one request of call, measured as side-call kind "fold"; cut says
// the reply ended at the length ceiling (sideGuard lets that through).
func (r foldRunner) once(ctx context.Context, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (string, string, bool, error) {
	start := time.Now()
	text, errMsg, usage, cut, err := collectReply(ctx, r.h.sideRunner("fold", r.inner), msgs, tools, opts)
	r.h.noteSideCall("fold", start, usage)
	r.h.foldUse.add(usage)
	return text, errMsg, cut, err
}

// foldUsage sums a fold's summary calls for its ledger line: a fold is up
// to two calls a stage, and the line (noteCompactionCause, foldEnd) is
// written once, after them. The rounds are in the ledger too, under role
// fold (RoleFold); this puts cached/prompt on the fold's own line.
type foldUsage struct {
	mu                         sync.Mutex
	prompt, cached, completion int
	trace                      string
}

// add counts one call's usage; nil (no usage reported) adds nothing.
func (f *foldUsage) add(u *llm.Usage) {
	if u == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompt += u.PromptTokens
	f.cached += u.CachedPromptTokens()
	f.completion += u.CompletionTokens
	if u.TraceID != "" {
		f.trace = u.TraceID
	}
}

// take puts the sums on e and starts over.
func (f *foldUsage) take(e *RoundEvent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e.Prompt, e.Cached, e.Completion, e.Trace = f.prompt, f.cached, f.completion, f.trace
	f.prompt, f.cached, f.completion, f.trace = 0, 0, 0, ""
}

func optsMax(o *llm.ChatOpts) int {
	if o == nil {
		return 0
	}
	return o.MaxTokens
}

// cutRetryOpts are opts for the second try of a cut summary: thinking off
// (a tier's runner clamps it to its model, so a model that cannot turn it
// off gets its lowest) and twice the cap, held to limit when that is known.
// A cap that is unset stays unset.
func cutRetryOpts(opts *llm.ChatOpts, limit int) *llm.ChatOpts {
	o := llm.ChatOpts{}
	if opts != nil {
		o = *opts
	}
	efforts.Apply(&o, EffortOff)
	if o.MaxTokens > 0 {
		first := o.MaxTokens
		o.MaxTokens *= 2
		if limit > 0 && o.MaxTokens > limit {
			o.MaxTokens = max(limit, first)
		}
	}
	return &o
}

// noteCutSummary logs and tells the person that a summary was kept cut: the
// tail of it is missing.
func (h *Harness) noteCutSummary(kind string, tokens int) {
	msg := fmt.Sprintf("compaction summary was cut at %d tokens; kept as is", tokens)
	log.Printf("dun: %s: %s", kind, msg)
	if h.cfg.OnNotify != nil {
		h.cfg.OnNotify(msg)
	}
}

// foldTextOnly is said to a fold whose reply had no text.
const foldTextOnly = "Reply with the summary as plain text, starting with ## Ask. Do not call a tool and do not continue the task."

// withLastNote is msgs with note added to the last message; msgs is not
// changed.
func withLastNote(msgs []llm.Message, note string) []llm.Message {
	out := append([]llm.Message(nil), msgs...)
	if len(out) > 0 {
		out[len(out)-1].Content += "\n\n" + note
	}
	return out
}

// toolCallCounter counts the tool calls in a reply that is read for its text.
type toolCallCounter struct {
	inner agent.LLMRunner
	n     *atomic.Int64
}

func (c toolCallCounter) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	ch, err := c.inner.ChatStream(ctx, msgs, tools, opts)
	if err != nil {
		return nil, err
	}
	out := make(chan llm.StreamChunk, cap(ch)+1)
	go func() {
		defer close(out)
		for chunk := range ch {
			if chunk.ToolCall != nil {
				c.n.Add(1)
			}
			out <- chunk
		}
	}()
	return out, nil
}

// collectText reads one reply whole. After the finish it reads on to the
// close, as askOnce does: the usage can arrive after it, in a usage-only
// chunk, and usage is the last one any chunk carried (nil if none did).
func collectText(ctx context.Context, r agent.LLMRunner, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (text, errMsg string, usage *llm.Usage, err error) {
	text, errMsg, usage, _, err = collectReply(ctx, r, msgs, tools, opts)
	return
}

// collectReply is collectText and whether the reply was cut at the length
// ceiling.
func collectReply(ctx context.Context, r agent.LLMRunner, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (text, errMsg string, usage *llm.Usage, cut bool, err error) {
	ch, err := r.ChatStream(ctx, msgs, tools, opts)
	if err != nil {
		return "", "", nil, false, err
	}
	var b strings.Builder
	done := false
	for c := range ch {
		if c.Usage != nil {
			usage = c.Usage
		}
		if done {
			continue // past the finish only the usage counts
		}
		if c.Error != "" {
			errMsg = c.Error
			go func() {
				for range ch {
				}
			}()
			break
		}
		b.WriteString(c.Content)
		if c.Done {
			done, cut = true, isCut(c)
		}
	}
	return b.String(), errMsg, usage, cut, nil
}

// replay is a finished reply as a stream.
func replay(text, errMsg string) <-chan llm.StreamChunk {
	ch := make(chan llm.StreamChunk, 1)
	ch <- llm.StreamChunk{Content: text, Error: errMsg, Done: true}
	close(ch)
	return ch
}

// foldWire sets the Shaper's fold knobs: thinking off (the prefix fold's
// runner sends the session's effort instead, prefixFoldOpts), the task, the
// summary instructions, and the check.
func (h *Harness) foldWire(sh *agent.Shaper) {
	sh.SummaryOpts = h.foldOpts()
	sh.TaskFunc = h.foldTask
	sh.SummaryPrompt = foldSummaryPrompt
	sh.Runner = foldRunner{inner: sh.Runner, h: h, sh: sh}
}
