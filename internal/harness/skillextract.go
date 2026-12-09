package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/memory"
	"github.com/iodesystems/dun/internal/project"
)

// skillextract.go — skill extraction (docs/lean.md "Skill extraction";
// Carl 2026-11-30: "configurable - either it's post churn, or post task - we
// need stats on how much tokens/spend is on skill extraction, and how often
// it happens"). Off by default; skills.extract in dun.json (or
// DUN_SKILL_EXTRACT) turns it on: churn (the recommended setting) or task.
//
// Episodes, recorded at every tool result of the root and its sub-agents
// (withLeanWatch):
//   - churn: at least skillChurnMin failed results in a row from one agent,
//     ended by a result that worked on the target of one of the failed calls
//     (skillTarget: the tool and its path, or the command's first words).
//     A streak ended on another target, or never ended, is nothing: a skill
//     comes from a resolution.
//   - task: a plan step closed done (leanSaveAs) after at least
//     skillTaskMin calls made for it; the step's title, done-when and
//     account, and its last calls.
//
// Gate: episodes are held in memory (at most skillHoldMax, the oldest go)
// until a root turn ends without an error with the plan verified: at least
// one step done and none open (todo, doing, blocked). Then, in the
// background, one side call per episode (kind "learn", on its tier: low by
// default), at most skillCap per session. A session that never verifies
// drops its episodes.
//
// The call returns a draft {name, description, when, steps} or skip. The
// draft is checked: its shape (skillShapeError), what is specific to this
// task (memory.SkillSpecific: paths, file names, URLs, hashes, the task's
// marked words, the episode's identifiers, the workspace's file names), and
// whether it repeats a skill in reach, a pending draft or a rejected one
// (name, or memory.TermOverlap of name and description at least
// skillOverlap). dund indexes no skills, so the duplicate check runs over
// the loaded list, not dunctl search. A draft that passes is written as
// <name>/SKILL.md under the drafts directory (skillDraftsDir: the project's
// state dir, never the repo) and is not loaded until the user approves it
// (skilldrafts.go).
//
// Every outcome is counted (SkillStats: the usage event, /usage) and is one
// "skill_extract" line in the stats ledger, with the call's tokens and cost.

const (
	skillChurnMin  = 3   // failed results in a row that make a churn episode
	skillTaskMin   = 4   // calls a step needs for a task episode
	skillKeep      = 6   // calls an episode holds: the last ones
	skillCap       = 3   // extraction calls a session makes
	skillHoldMax   = 12  // episodes held until the task verifies
	skillMaxTokens = 900 // the draft's answer
	skillArgsMax   = 240 // a call's arguments in the prompt, bytes
	skillOutMax    = 320 // a call's result in the prompt, bytes
	skillTimeout   = 90 * time.Second

	// The draft's shape.
	skillDescMaxB  = 200
	skillWhenMaxB  = 300
	skillStepMaxB  = 240
	skillStepsMin  = 2
	skillStepsMax  = 8
	skillNameWords = 6
	// skillOverlap is the share of words a draft shares with a skill to be
	// the same skill.
	skillOverlap = 0.7
)

// skillCall is one tool call in brief.
type skillCall struct {
	Tool, Target, Args, Out string
	Failed                  bool
}

// skillEpisode is what one extraction is asked about.
type skillEpisode struct {
	Trigger string // churn or task
	// churn: the streak's length, its last failed calls and the call that
	// worked.
	Fails int
	Tried []skillCall
	Fix   skillCall
	// task: the step, and its last calls in Tried.
	Step, DoneWhen, Account string
}

// SkillStats is the session's skill extraction, for the usage event and
// /usage: the episodes held, the extraction calls made and what came of
// them, what the calls cost, and the user's review.
type SkillStats struct {
	Mode      string  `json:"mode"`
	Episodes  int     `json:"episodes"`            // held for extraction
	Dropped   int     `json:"dropped,omitempty"`   // over the hold or the cap
	Fired     int     `json:"fired"`               // extraction calls made
	Drafted   int     `json:"drafted"`             // passed the checks: a draft written
	Rejected  int     `json:"rejected"`            // too specific to the task, or the wrong shape
	Duplicate int     `json:"duplicate,omitempty"` // repeats a skill or a draft
	Skipped   int     `json:"skipped,omitempty"`   // the model found nothing general
	Failed    int     `json:"failed,omitempty"`    // the call failed or did not parse
	Approved  int     `json:"approved,omitempty"`  // by the person, this session
	Declined  int     `json:"declined,omitempty"`  // rejected by the user, this session
	Prompt    int     `json:"prompt,omitempty"`    // the calls' prompt tokens
	Cached    int     `json:"cached,omitempty"`
	Generated int     `json:"generated,omitempty"`
	Cost      float64 `json:"cost,omitempty"` // reported by the endpoint; 0 is not reported
	Currency  string  `json:"cur,omitempty"`
	CostCalls int     `json:"cost_calls,omitempty"` // calls that reported a cost
}

// skillState is the root's: the episodes held, the calls by step, the
// stats. streak is each agent's own (a sub-agent's failures are not the
// root's).
type skillState struct {
	mu      sync.Mutex
	byStep  map[string][]skillCall
	pending []skillEpisode
	stats   SkillStats
	run     sync.Mutex // one flush at a time
	wg      sync.WaitGroup
}

// skillStreak is one agent's current failure streak.
type skillStreak struct {
	mu    sync.Mutex
	fails int
	tried []skillCall
}

// skillMode is the session's setting: off, churn or task.
func (h *Harness) skillMode() string {
	m := h.leanRoot().cfg.SkillExtract
	if m == "" {
		return mcpserver.SkillExtractOff
	}
	return m
}

// skillOn: extraction is on and there is a model to ask.
func (h *Harness) skillOn() bool { return h.skillMode() != mcpserver.SkillExtractOff }

// skillNoteCall records one tool result: for the step it was made for (task
// mode) and for the agent's failure streak (churn mode).
func (h *Harness) skillNoteCall(tc llm.ToolCall, out string, failed bool) {
	if !h.skillOn() {
		return
	}
	c := skillCall{Tool: tc.Function.Name, Target: skillTarget(tc.Function.Name, tc.Function.Arguments),
		Args: clipBytes(tc.Function.Arguments, skillArgsMax), Out: clipBytes(out, skillOutMax), Failed: failed}
	r := h.leanRoot()
	switch h.skillMode() {
	case mcpserver.SkillExtractTask:
		step, _ := h.leanStep()
		if step == "" {
			return
		}
		r.skill.mu.Lock()
		if r.skill.byStep == nil {
			r.skill.byStep = map[string][]skillCall{}
		}
		calls := append(r.skill.byStep[step], c)
		if len(calls) > skillKeep*4 { // keep a count's worth, not the whole step
			calls = calls[len(calls)-skillKeep*4:]
		}
		r.skill.byStep[step] = calls
		r.skill.mu.Unlock()
	case mcpserver.SkillExtractChurn:
		s := &h.skillStreak
		s.mu.Lock()
		if failed {
			s.fails++
			s.tried = append(s.tried, c)
			if len(s.tried) > skillKeep {
				s.tried = s.tried[len(s.tried)-skillKeep:]
			}
			s.mu.Unlock()
			return
		}
		fails, tried := s.fails, s.tried
		s.fails, s.tried = 0, nil
		s.mu.Unlock()
		if fails < skillChurnMin || !slices.ContainsFunc(tried, func(t skillCall) bool { return t.Target == c.Target }) {
			return
		}
		r.skillHold(skillEpisode{Trigger: mcpserver.SkillExtractChurn, Fails: fails, Tried: tried, Fix: c})
	}
}

// skillStepsDone makes a task episode of each step that went to done
// between stored and next. The caller holds lean.mu (leanSaveAs); this
// takes skill.mu only.
func (r *Harness) skillStepsDone(stored, next *taskgraph.Graph) {
	if r.parent != nil || r.skillMode() != mcpserver.SkillExtractTask || next == nil {
		return
	}
	for _, n := range next.Nodes {
		if n.Status != taskgraph.Done {
			continue
		}
		if stored != nil {
			if s := stored.Get(n.ID); s != nil && s.Status == taskgraph.Done {
				continue
			}
		}
		r.skill.mu.Lock()
		calls := r.skill.byStep[n.ID]
		delete(r.skill.byStep, n.ID)
		r.skill.mu.Unlock()
		if len(calls) < skillTaskMin {
			continue
		}
		if len(calls) > skillKeep {
			calls = calls[len(calls)-skillKeep:]
		}
		r.skillHold(skillEpisode{Trigger: mcpserver.SkillExtractTask, Step: n.Title, DoneWhen: n.DoneWhen,
			Account: n.Account, Tried: calls})
	}
}

// skillHold keeps an episode until the task verifies.
func (r *Harness) skillHold(ep skillEpisode) {
	r.skill.mu.Lock()
	defer r.skill.mu.Unlock()
	r.skill.stats.Episodes++
	r.skill.pending = append(r.skill.pending, ep)
	if over := len(r.skill.pending) - skillHoldMax; over > 0 {
		r.skill.pending = r.skill.pending[over:]
		r.skill.stats.Dropped += over
	}
}

// skillAfterTurn releases the held episodes when the root's turn ended
// without an error and the plan verified.
func (h *Harness) skillAfterTurn(ctx context.Context, err error) {
	if h.parent != nil || err != nil || !h.skillOn() || !h.skillVerified() {
		return
	}
	h.skill.mu.Lock()
	n := len(h.skill.pending)
	h.skill.mu.Unlock()
	if n == 0 {
		return
	}
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), skillTimeout*skillCap)
	h.skill.wg.Add(1)
	go func() {
		defer RecoverSide("learn")
		defer h.skill.wg.Done()
		defer cancel()
		for _, out := range h.skillFlush(fctx) {
			log.Printf("dun: skill extraction: %s", out)
		}
	}()
}

// skillVerified: the plan has a done step and none open.
func (h *Harness) skillVerified() bool {
	g := h.leanPlanNow()
	if g == nil {
		return false
	}
	done := false
	for _, n := range g.Nodes {
		switch n.Status {
		case taskgraph.Done:
			done = true
		case taskgraph.Dropped:
		default:
			return false
		}
	}
	return done
}

// skillFlush makes one extraction per held episode, up to the cap, and says
// what came of each.
func (h *Harness) skillFlush(ctx context.Context) []string {
	h.skill.run.Lock()
	defer h.skill.run.Unlock()
	var outs []string
	for {
		h.skill.mu.Lock()
		if len(h.skill.pending) == 0 {
			h.skill.mu.Unlock()
			return outs
		}
		if h.skill.stats.Fired >= skillCap {
			h.skill.stats.Dropped += len(h.skill.pending)
			h.skill.pending = nil
			h.skill.mu.Unlock()
			return outs
		}
		ep := h.skill.pending[0]
		h.skill.pending = h.skill.pending[1:]
		h.skill.stats.Fired++
		h.skill.mu.Unlock()
		outs = append(outs, h.skillExtract(ctx, ep))
	}
}

// The outcomes of one extraction: the stats ledger's words.
const (
	skillDrafted   = "drafted"
	skillRejected  = "rejected"
	skillDuplicate = "duplicate"
	skillSkipped   = "skipped"
	skillFailed    = "failed"
)

// skillExtract is one episode's call, checks and write.
func (h *Harness) skillExtract(ctx context.Context, ep skillEpisode) string {
	cctx, cancel := context.WithTimeout(ctx, skillTimeout)
	reply, usage, err := h.skillAsk(cctx, skillPrompt(ep))
	cancel()
	h.skillNoteUsage(usage)
	outcome, name, why := skillFailed, "", ""
	if err != nil {
		why = "the call failed: " + err.Error()
	} else {
		outcome, name, why = h.skillDraft(reply, ep)
	}
	h.skill.mu.Lock()
	switch outcome {
	case skillDrafted:
		h.skill.stats.Drafted++
	case skillRejected:
		h.skill.stats.Rejected++
	case skillDuplicate:
		h.skill.stats.Duplicate++
	case skillSkipped:
		h.skill.stats.Skipped++
	default:
		h.skill.stats.Failed++
	}
	h.skill.mu.Unlock()
	e := RoundEvent{Kind: "skill_extract", Cause: ep.Trigger, Outcome: outcome, Key: name, Reason: why}
	if usage != nil {
		e.Prompt, e.Completion = usage.PromptTokens, usage.CompletionTokens
		if usage.Cost.Reported {
			e.Cost, e.Currency = usage.Cost.Amount, usage.Cost.Currency
		}
	}
	h.noteRoundEvent(e)
	if outcome == skillDrafted && h.cfg.OnNotify != nil {
		h.cfg.OnNotify("drafted a skill: " + name + " — /skill drafts to see it, /skill approve " + name + " to use it")
	}
	return strings.TrimSpace(outcome + " " + name + ": " + why)
}

// skillNoteUsage adds one call's tokens and reported cost to the stats.
func (h *Harness) skillNoteUsage(u *llm.Usage) {
	if u == nil {
		return
	}
	h.skill.mu.Lock()
	defer h.skill.mu.Unlock()
	s := &h.skill.stats
	s.Prompt += u.NewPromptTokens()
	s.Cached += u.CachedPromptTokens()
	s.Generated += u.CompletionTokens
	if u.Cost.Reported {
		switch {
		case s.Currency == "" || s.Currency == u.Cost.Currency:
			s.Cost += u.Cost.Amount
			s.Currency = u.Cost.Currency
		default:
			s.Currency = "mixed"
		}
		s.CostCalls++
	}
}

// SkillStats is the session's skill extraction so far; nil when it is off
// and nothing happened.
func (h *Harness) SkillStats() *SkillStats {
	r := h.leanRoot()
	r.skill.mu.Lock()
	defer r.skill.mu.Unlock()
	s := r.skill.stats
	s.Mode = r.skillMode()
	if s.Mode == mcpserver.SkillExtractOff && s == (SkillStats{Mode: s.Mode}) {
		return nil
	}
	return &s
}

// SkillStatsMap is SkillStats for the usage event (proto.Usage.Skills);
// nil when there is nothing to say.
func (h *Harness) SkillStatsMap() map[string]any {
	s := h.SkillStats()
	if s == nil {
		return nil
	}
	b, _ := json.Marshal(s)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// skillAsk is the extraction call: kind learn, outside the conversation.
func (h *Harness) skillAsk(ctx context.Context, prompt string) (string, *llm.Usage, error) {
	if h.Session == nil || h.Session.Runner == nil {
		return "", nil, fmt.Errorf("no model to ask")
	}
	start := time.Now()
	ch, err := h.sideRunner("learn", untee(h.Session.Runner)).ChatStream(ctx, []llm.Message{{Role: "user", Content: prompt}}, nil, &llm.ChatOpts{MaxTokens: skillMaxTokens})
	if err != nil {
		h.noteSideCall("learn", start, nil)
		return "", nil, err
	}
	var out strings.Builder
	var usage *llm.Usage
	for c := range ch {
		if c.Error != "" {
			h.noteSideCall("learn", start, usage)
			return "", usage, fmt.Errorf("%s", c.Error)
		}
		out.WriteString(c.Content)
		if c.Usage != nil {
			usage = c.Usage
		}
	}
	h.noteSideCall("learn", start, usage)
	return out.String(), usage, nil
}

// skillInstruction is the churn prompt's head. Model-facing.
const skillInstruction = `A coding agent made several tool calls in a row that failed, then a call that worked. Write a skill another agent could use on a DIFFERENT task in another project: a general procedure that would have avoided the failures, not this task's answer.

Rules:
- No file paths, file names, URLs, function, variable or project names, and no values from this task.
- No quoted code or output; a command name in backticks is fine.
- description: one sentence, at most 200 characters: what the skill is for.
- when: when to use it, at most 2 sentences.
- steps: 2 to 8 short imperative steps.
- If nothing here holds beyond this task, answer {"skip": true}.

Answer with one JSON object and nothing else:
{"name": "<2 to 5 words, kebab-case>", "description": "<one sentence>", "when": "<when to use it>", "steps": ["<step>", "..."]}
`

// skillTaskInstruction is skillInstruction for a closed step. Model-facing.
var skillTaskInstruction = strings.Replace(skillInstruction,
	"made several tool calls in a row that failed, then a call that worked. Write a skill another agent could use on a DIFFERENT task in another project: a general procedure that would have avoided the failures, not this task's answer.",
	"finished a step of its plan. Write a skill another agent could use on a DIFFERENT task in another project: the general procedure the step followed, not this task's answer. Most steps hold no such procedure: then skip.", 1)

// skillPrompt is the instruction and the episode in brief. The task's own
// text is not in it.
func skillPrompt(ep skillEpisode) string {
	var b strings.Builder
	if ep.Trigger == skillTriggerReview {
		b.WriteString(skillReviewInstruction)
		fmt.Fprintf(&b, "\nThe proposed skill: %s\n", flatLine(ep.Step))
		if ep.Account != "" {
			fmt.Fprintf(&b, "\nThe review's fixes:\n%s\n", ep.Account)
		}
		if len(ep.Tried) > 0 {
			fmt.Fprintf(&b, "\nFailed calls the review was about (oldest first):\n")
			writeSkillCalls(&b, ep.Tried)
		}
		return b.String()
	}
	if ep.Trigger == mcpserver.SkillExtractTask {
		b.WriteString(skillTaskInstruction)
		fmt.Fprintf(&b, "\nThe step: %s\n", flatLine(ep.Step))
		if ep.DoneWhen != "" {
			fmt.Fprintf(&b, "Done when: %s\n", flatLine(ep.DoneWhen))
		}
		if ep.Account != "" {
			fmt.Fprintf(&b, "How it was met: %s\n", flatLine(ep.Account))
		}
		fmt.Fprintf(&b, "\nIts last calls (oldest first):\n")
		writeSkillCalls(&b, ep.Tried)
		return b.String()
	}
	b.WriteString(skillInstruction)
	fmt.Fprintf(&b, "\nFailed calls (%d in a row; the last %d, oldest first):\n", ep.Fails, len(ep.Tried))
	writeSkillCalls(&b, ep.Tried)
	fmt.Fprintf(&b, "\nThe call that worked:\n%s: %s\n   result: %s\n", ep.Fix.Tool, flatLine(ep.Fix.Args), flatLine(ep.Fix.Out))
	return b.String()
}

func writeSkillCalls(b *strings.Builder, calls []skillCall) {
	for i, t := range calls {
		mark := ""
		if t.Failed {
			mark = " (failed)"
		}
		fmt.Fprintf(b, "%d. %s%s: %s\n   result: %s\n", i+1, t.Tool, mark, flatLine(t.Args), flatLine(t.Out))
	}
}

func flatLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clipBytes is s cut to n bytes on a rune boundary, with … when cut.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// skillTarget is what a call works on: the tool and its path, or for a
// command its first word and, when it is a word, its second (go test, npm
// run).
func skillTarget(tool, args string) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(args), &m)
	if p, _ := m["path"].(string); p != "" {
		return tool + " " + p
	}
	cmd, _ := m["command"].(string)
	if cmd == "" {
		cmd, _ = m["cmd"].(string)
	}
	f := strings.Fields(cmd)
	switch {
	case len(f) == 0:
		return tool
	case len(f) >= 2 && skillWordRe.MatchString(f[1]):
		return tool + " " + f[0] + " " + f[1]
	}
	return tool + " " + f[0]
}

var skillWordRe = regexp.MustCompile(`^[a-z][a-z-]*$`)

// skillReply is the model's answer.
type skillReply struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	When        string   `json:"when"`
	Steps       []string `json:"steps"`
	Skip        bool     `json:"skip"`
}

// skillDraft reads a reply, checks it and writes the draft: the outcome,
// the draft's name, and why.
func (h *Harness) skillDraft(reply string, ep skillEpisode) (outcome, name, why string) {
	d, err := parseSkillReply(reply)
	if err != nil {
		return skillFailed, "", err.Error()
	}
	if d.Skip {
		return skillSkipped, "", "the model found nothing that holds beyond this task"
	}
	if err := skillShapeError(d); err != nil {
		return skillRejected, d.Name, err.Error()
	}
	if err := memory.SkillSpecific(skillText(d), h.skillTaskText(), episodeText(ep), h.cfg.Workspace); err != nil {
		return skillRejected, d.Name, err.Error()
	}
	if dup := h.skillDuplicate(d); dup != "" {
		return skillDuplicate, d.Name, dup
	}
	dir := filepath.Join(h.skillDraftsDir(), d.Name)
	if err := writeSkillDraft(dir, d, ep.Trigger, h.sessionName()); err != nil {
		return skillFailed, d.Name, "not saved: " + err.Error()
	}
	return skillDrafted, d.Name, dir
}

// parseSkillReply reads the JSON object, fenced or not.
func parseSkillReply(reply string) (skillReply, error) {
	var d skillReply
	i, j := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if i < 0 || j < i {
		return d, fmt.Errorf("the answer holds no JSON object")
	}
	if err := json.Unmarshal([]byte(reply[i:j+1]), &d); err != nil {
		return d, fmt.Errorf("the answer is not the JSON asked for: %v", err)
	}
	if d.Skip {
		return d, nil
	}
	d.Name = skillSlug(d.Name)
	d.Description, d.When = flatLine(d.Description), flatLine(d.When)
	steps := d.Steps[:0]
	for _, s := range d.Steps {
		if s = flatLine(s); s != "" {
			steps = append(steps, s)
		}
	}
	d.Steps = steps
	if d.Name == "" || d.Description == "" {
		return d, fmt.Errorf("the answer has no name or no description")
	}
	return d, nil
}

var skillSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

// skillSlug is a kebab-case name: lower case letters and digits.
func skillSlug(s string) string {
	return strings.Trim(skillSlugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

// skillShapeError checks the draft's lengths.
func skillShapeError(d skillReply) error {
	switch {
	case len(strings.Split(d.Name, "-")) > skillNameWords:
		return fmt.Errorf("the name is more than %d words", skillNameWords)
	case len(d.Description) > skillDescMaxB:
		return fmt.Errorf("the description is %d bytes; at most %d", len(d.Description), skillDescMaxB)
	case len(d.When) > skillWhenMaxB:
		return fmt.Errorf("when is %d bytes; at most %d", len(d.When), skillWhenMaxB)
	case len(d.Steps) < skillStepsMin || len(d.Steps) > skillStepsMax:
		return fmt.Errorf("%d steps; %d to %d", len(d.Steps), skillStepsMin, skillStepsMax)
	}
	for i, s := range d.Steps {
		if len(s) > skillStepMaxB {
			return fmt.Errorf("step %d is %d bytes; at most %d", i+1, len(s), skillStepMaxB)
		}
	}
	return nil
}

// skillText is everything a draft says, for the checks.
func skillText(d skillReply) string {
	return strings.Join(append([]string{strings.ReplaceAll(d.Name, "-", " "), d.Description, d.When}, d.Steps...), "\n")
}

// skillDuplicate names what the draft repeats: a skill in reach, a pending
// draft, a rejected one; "" when it is new.
func (h *Harness) skillDuplicate(d skillReply) string {
	text := d.Name + " " + d.Description
	for _, s := range h.Skills() {
		if s.Name == d.Name || memory.TermOverlap(text, s.Name+" "+s.Description) >= skillOverlap {
			return "like the skill " + s.Name
		}
	}
	for _, dr := range h.skillDrafts(true) {
		if dr.Name == d.Name || memory.TermOverlap(text, dr.Name+" "+dr.Description) >= skillOverlap {
			if dr.Rejected {
				return "like the rejected draft " + dr.Name
			}
			return "like the draft " + dr.Name
		}
	}
	return ""
}

// skillTaskText is the session's user messages: the task, for the check.
func (h *Harness) skillTaskText() string {
	if h.store == nil {
		return ""
	}
	var b strings.Builder
	for _, e := range h.store.History() {
		if e.Kind == agent.KindUser {
			b.WriteString(e.Content + "\n")
		}
	}
	return b.String()
}

// episodeText is everything the episode's calls said.
func episodeText(ep skillEpisode) string {
	var b strings.Builder
	for _, t := range append(slices.Clone(ep.Tried), ep.Fix) {
		b.WriteString(t.Args + "\n" + t.Out + "\n")
	}
	return b.String() + ep.Step + "\n" + ep.DoneWhen + "\n" + ep.Account
}

// skillDraftsDir is where this session's drafts are kept: the project's
// state dir ($DUN_HOME/projects/<id>/skill-drafts), never the repo (dun
// never creates .dun); with no project, $DUN_HOME/skill-drafts.
func (h *Harness) skillDraftsDir() string {
	if dir := h.leanRoot().configDir(); dir != "" {
		if p, err := project.Ensure(dir); err == nil {
			return filepath.Join(p.StateDir, "skill-drafts")
		}
	}
	return filepath.Join(DunHome(), "skill-drafts")
}

// writeSkillDraft writes d as dir/SKILL.md.
func writeSkillDraft(dir string, d skillReply, trigger, session string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(skillMarkdown(d, trigger, session, time.Now())), 0o600)
}

// skillMarkdown is the draft as SKILL.md: Agent Skills frontmatter, then
// when to use it and the steps. extracted and extracted-from say where it
// came from.
func skillMarkdown(d skillReply, trigger, session string, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "---\nname: %s\ndescription: %s\nextracted: %s %s\n", d.Name, yamlLine(d.Description), trigger, now.Format("2006-01-02"))
	if session != "" {
		fmt.Fprintf(&b, "extracted-from: %s\n", yamlLine(session))
	}
	fmt.Fprintf(&b, "---\n\n# %s\n\n", strings.ReplaceAll(d.Name, "-", " "))
	if d.When != "" {
		fmt.Fprintf(&b, "## When to use\n\n%s\n\n", d.When)
	}
	b.WriteString("## Steps\n\n")
	for i, s := range d.Steps {
		fmt.Fprintf(&b, "%d. %s\n", i+1, s)
	}
	return b.String()
}

// yamlLine is s as one YAML scalar: quoted when it holds what YAML reads.
func yamlLine(s string) string {
	if strings.ContainsAny(s, ":#'\"{}[]&*!|>%@`") || strings.HasPrefix(s, "-") {
		b, _ := json.Marshal(s)
		return string(b)
	}
	return s
}
