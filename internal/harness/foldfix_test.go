package harness

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/foldfix"
)

// Fold fixtures (internal/foldfix): real sessions cut just before a fold,
// run through dun's fold here.
//
// Offline (always): a fake summarizer that writes a well-formed summary of
// the size it is asked for. Checked per fixture: the build does not fail;
// after a fold the prompt is under budget; the work's next rounds (stand-ins
// the size of the fixture's median tool result) do not fold again within
// compactionThrashRounds; and with a summarizer that is always cut, the build
// still succeeds (foldfallback.go).
//
// Live (DUN_FOLD_EVAL_URL, _MODEL, and _KEY or _KEY_FILE): the fold calls go
// to that endpoint, and each fixture's first build is reported: folds, summary
// tokens, finish_reason, completion and thinking tokens, whether the ask and
// the plan survived verbatim, and the rebuilt prompt against the budget.
// DUN_FOLD_EVAL_ONLY is a regexp over fixture names; DUN_FOLD_EVAL_EFFORT
// sends that effort instead of the fold's own (none), e.g. low to reproduce
// 2026-12-05. A fold is one to a few calls per fixture.
//
//	DUN_FOLD_EVAL_URL=http://192.168.1.76:8111/v1 DUN_FOLD_EVAL_MODEL=local-qwen4-35b-a3b \
//	DUN_FOLD_EVAL_KEY_FILE=~/.dun/corrallm.key DUN_FOLD_EVAL_ONLY=fatal \
//	go test ./internal/harness -run TestFoldFixtures -v
//
// A fixture of your own: DUN_FOLD_FIXTURES is a glob of more.
func TestFoldFixtures(t *testing.T) {
	parallel(t)
	glob := "testdata/foldfix/*.json.gz"
	if g := os.Getenv("DUN_FOLD_FIXTURES"); g != "" {
		glob = g
	}
	fixtures, err := foldfix.LoadGlob(glob)
	if err != nil {
		t.Fatal(err)
	}
	if len(fixtures) == 0 {
		t.Skip("no fixtures at " + glob)
	}
	live := liveFoldRunner(t)
	only := regexp.MustCompile(os.Getenv("DUN_FOLD_EVAL_ONLY"))
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			if live != nil {
				if !only.MatchString(f.Name) {
					t.Skip("DUN_FOLD_EVAL_ONLY")
				}
				live.calls = nil
				rep := runFoldFixture(t, f, live, liveRounds())
				t.Log(rep.String() + live.String())
				return
			}
			rep := runFoldFixture(t, f, nil, 8)
			t.Log(rep.String())
			if rep.err != nil {
				t.Fatalf("the build failed: %v", rep.err)
			}
			if rep.folds > 0 && rep.promptAfter > f.Budget {
				t.Errorf("after the fold the prompt is %d tokens, over the budget %d", rep.promptAfter, f.Budget)
			}
			if rep.thrashAt > 0 {
				t.Errorf("folded again %d round(s) after the first fold: thrashing", rep.thrashAt)
			}
			if rep.folds > 0 && !rep.askKept && f.Ask != "" {
				t.Error("the ask did not survive the fold verbatim")
			}
			// A summarizer that is always cut must not fail the build.
			cut := runFoldFixture(t, f, &cutFake{script: []string{"cut"}}, 8)
			if cut.err != nil {
				t.Errorf("with every fold call cut, the build failed: %v", cut.err)
			}
			if cut.folds > 0 && !strings.Contains(cut.summary, "summary call failed") {
				t.Errorf("with every fold call cut, the fold is not the records summary:\n%s", cut.summary)
			}
		})
	}
}

// foldReport is one fixture's run.
type foldReport struct {
	name              string
	entries, before   int // the history going in, in tokens
	budget            int
	folds             int
	summaryTokens     int
	promptAfter       int
	askKept, planKept bool
	plan              int // open plan rows
	foldRound         int // the round of the first fold (0: the fixture as cut)
	summary           string
	thrashAt          int // rounds after the first fold that folded again; 0 none
	nextFold          int // the round of the second fold, 0 none in the rounds run
	rounds            int
	err               error
	note              string
}

func (r foldReport) String() string {
	s := fmt.Sprintf("%s: %d entries ~%dk tokens, budget %dk → %d fold(s) in %d round(s)",
		r.name, r.entries, r.before/1000, r.budget/1000, r.folds, r.rounds+1)
	if r.summary != "" {
		s += fmt.Sprintf("; first at round %d: summary %d tok, prompt after %dk (%d%% of budget), ask kept %v, plan kept %v (%d open)",
			r.foldRound, r.summaryTokens, r.promptAfter/1000, pct(r.promptAfter, r.budget), r.askKept, r.planKept, r.plan)
	}
	if r.nextFold > 0 {
		s += fmt.Sprintf("; second at round %d", r.nextFold)
	}
	if r.err != nil {
		s += "; ERROR " + r.err.Error()
	}
	return s + "\n  source: " + r.note
}

func pct(a, b int) int {
	if b <= 0 {
		return 0
	}
	return a * 100 / b
}

// runFoldFixture loads f into a harness, builds once (folding as the Shaper
// decides), then runs rounds stand-in rounds, building after each. inner nil
// is the fake summarizer.
func runFoldFixture(t *testing.T, f *foldfix.Fixture, inner agent.LLMRunner, rounds int) foldReport {
	t.Helper()
	ctx := context.Background()
	h := newNoteHarness(t)
	h.window.Store(int64(f.Window))
	est := foldfix.RatioEstimator(f.CharsPerToken)
	rep := foldReport{name: f.Name, entries: len(f.Entries), budget: f.Budget, note: f.Note}
	maxAt := int64(0)
	var results []int
	for _, e := range f.Entries {
		h.store.Append(ctx, "dun", e.Agent())
		maxAt = max(maxAt, e.CreatedAt)
		rep.before += est.Estimate(e.Content)
		if e.Kind == string(agent.KindToolResult) {
			results = append(results, len(e.Content))
		}
	}
	h.ask = foldAsk{id: "fixture-ask", text: f.Ask}
	for i, l := range f.Later {
		h.ask.later = append(h.ask.later, askLater{id: "fixture-later-" + strconv.Itoa(i), text: l})
	}
	for _, p := range f.Plan {
		// The ask's own node is the ask, which the harness writes itself.
		if p.Status == "done" || p.Status == "dropped" || strings.HasPrefix(p.Title, "Current ask:") {
			continue
		}
		rep.plan++
		_ = planStore{h}.Update(ctx, func(g *taskgraph.Graph) error {
			n, err := g.Add(taskgraph.Node{Title: p.Title, DoneWhen: orStr(p.DoneWhen, "done")})
			if err == nil && p.Status != "" && p.Status != string(taskgraph.Todo) {
				err = g.SetStatus(n.ID, taskgraph.Status(p.Status), "")
			}
			return err
		})
	}
	if inner == nil {
		inner = &fixtureSummarizer{h: h, est: est}
	}
	policy := shaperPolicy(f.Window, false)
	policy.BudgetTokens = f.Budget
	if f.FoldKeepPct > 0 {
		policy.FoldKeepPct = f.FoldKeepPct
	}
	if f.LODChars > 0 {
		policy.LODTruncateAboveChars = f.LODChars
	}
	// Rehead as a session wires it (harness.go): reads re-headed and
	// oversized entries clipped before a fold (foldclip.go).
	sh := &agent.Shaper{Store: h.store, Runner: inner, Estimate: est, Policy: policy,
		Pause: h.foldPause, ToolLOD: toolLOD(), Rehead: h.rehead}
	if f.System != "" {
		sh.SessionPrefix = agent.SessionPrefix{System: f.System}
	}
	// DUN_FOLD_EVAL_TOOLS=1: the prefix path as a session sends it, with tools
	// (tool_choice none). A fixture cut from an event log has no system
	// prompt and no tool schemas; stand-ins are used.
	if os.Getenv("DUN_FOLD_EVAL_TOOLS") == "1" {
		sh.SessionPrefix = agent.SessionPrefix{System: orStr(f.System, standInSystem), Tools: standInTools()}
	}
	// DUN_FOLD_EVAL_OLDPROMPT=1: the fold prompt before 2026-12-05 (no STOP
	// lead), for comparison.
	oldPrompt := os.Getenv("DUN_FOLD_EVAL_OLDPROMPT") == "1"
	h.foldWire(sh)
	if oldPrompt {
		sh.SummaryPrompt = func(task string, budget int) string {
			_, rest, _ := strings.Cut(foldSummaryPrompt(task, budget), "\n\n")
			rest = strings.Replace(rest, "Summarize the events", "Summarize the following events", 1)
			return strings.Replace(rest, ", starting with ## Ask.", ".", 1)
		}
	}
	h.shaper = sh

	markers := map[string]bool{}
	newMarkers := func() []agent.Entry {
		es, _ := h.store.Context(ctx, "dun")
		var out []agent.Entry
		for _, e := range es {
			if e.Kind == agent.KindCompaction && !markers[e.ID] {
				markers[e.ID] = true
				out = append(out, e)
			}
		}
		return out
	}
	newMarkers() // the fixture's own stand-ins
	build := func() ([]llm.Message, []agent.Entry, error) {
		h.foldMu.Lock()
		defer h.foldMu.Unlock()
		msgs, err := h.shapedBuild(ctx, sh, "dun", f.System)
		got := newMarkers()
		for _, m := range got {
			h.noteCompaction(agent.CompactionInfo{MarkerID: m.ID, Summary: m.Content})
		}
		return msgs, got, err
	}
	tokens := func(msgs []llm.Message) int {
		n := 0
		for _, m := range msgs {
			n += est.Estimate(m.Content)
		}
		return n
	}

	// Round 0 is the fixture as cut; rounds 1..rounds are the work going on,
	// each a tool result of the fixture's median size. The first fold, at
	// whichever round, is the one scored.
	sort.Ints(results)
	size := 2000
	if len(results) > 0 {
		size = max(size, results[len(results)/2])
	}
	rep.rounds = rounds
	firstFoldRound := -1
	for r := 0; r <= rounds; r++ {
		if r > 0 {
			h.turnRounds.n.Store(int64(r))
			at := maxAt + int64(r)*10
			id := "fx-" + strconv.Itoa(r)
			h.store.Append(ctx, "dun", agent.Entry{ID: id + "c", Kind: agent.KindToolCall, ToolName: "exec",
				ToolCallID: id, Content: `{"command":"make test"}`, CreatedAt: at})
			h.store.Append(ctx, "dun", agent.Entry{ID: id + "r", Kind: agent.KindToolResult, ToolName: "exec",
				ToolCallID: id, Content: strings.Repeat("output line of round "+strconv.Itoa(r)+"\n", size/24+1), CreatedAt: at + 1})
		}
		msgs, got, err := build()
		if err != nil {
			rep.err = err
			return rep
		}
		if len(got) == 0 {
			continue
		}
		rep.folds += len(got)
		if firstFoldRound >= 0 {
			if rep.thrashAt == 0 && r-firstFoldRound < compactionThrashRounds {
				rep.thrashAt = r - firstFoldRound
			}
			if rep.nextFold == 0 {
				rep.nextFold = r
			}
			continue
		}
		firstFoldRound = r
		rep.foldRound = r
		rep.promptAfter = tokens(msgs)
		last := got[len(got)-1].Content
		rep.summary = last
		rep.summaryTokens = est.Estimate(last)
		rep.askKept = f.Ask == "" || !strings.Contains(strings.Join(foldSummaryProblems(last, f.Ask), ";"), "ask")
		rep.planKept = true
		for _, p := range f.Plan {
			if p.Status != "done" && p.Status != "dropped" && !strings.HasPrefix(p.Title, "Current ask:") && !strings.Contains(last, p.Title) {
				rep.planKept = false
			}
		}
	}
	return rep
}

// fixtureSummarizer is the offline fold: a well-formed summary, the ask
// verbatim and the plan's titles, padded to the size the fold asked for.
type fixtureSummarizer struct {
	h   *Harness
	est foldfix.RatioEstimator
}

var summaryBudgetRe = regexp.MustCompile(`in about (\d+) tokens`)

func (s *fixtureSummarizer) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	budget := agent.SummaryMinTokens
	if m := summaryBudgetRe.FindStringSubmatch(msgs[len(msgs)-1].Content); m != nil {
		budget, _ = strconv.Atoi(m[1])
	}
	var b strings.Builder
	b.WriteString("## Ask\n" + s.h.askNow().block() + "\n## Done\n- the earlier work\n## Learned\n- what it found\n## Next\n")
	b.WriteString(s.h.planOpenSansAsk() + "\n")
	for s.est.Estimate(b.String()) < budget*9/10 {
		b.WriteString("- a line the summary kept from the folded events\n")
	}
	return replay(b.String(), ""), nil
}

// liveRounds is how many stand-in rounds a live run goes on for, to reach a
// fold when the fixture as cut does not fold: DUN_FOLD_EVAL_ROUNDS, default 8.
// A round that does not fold makes no call.
func liveRounds() int {
	if n, err := strconv.Atoi(os.Getenv("DUN_FOLD_EVAL_ROUNDS")); err == nil && n >= 0 {
		return n
	}
	return 8
}

// liveRunner is the live fold: an endpoint, with each call's numbers kept.
type liveRunner struct {
	inner  agent.LLMRunner
	effort string
	mu     sync.Mutex
	calls  []liveCall
}

type liveCall struct {
	maxTokens, completion, reasoningChars, reasoningTokens, toolCalls, toolsSent int
	effort, finish, err                                                          string
}

func liveFoldRunner(t *testing.T) *liveRunner {
	url := os.Getenv("DUN_FOLD_EVAL_URL")
	if url == "" {
		return nil
	}
	key := os.Getenv("DUN_FOLD_EVAL_KEY")
	if p := os.Getenv("DUN_FOLD_EVAL_KEY_FILE"); key == "" && p != "" {
		if strings.HasPrefix(p, "~/") {
			home, _ := os.UserHomeDir()
			p = home + p[1:]
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("DUN_FOLD_EVAL_KEY_FILE: %v", err) // the path, never the key
		}
		key = strings.TrimSpace(string(b))
	}
	model := os.Getenv("DUN_FOLD_EVAL_MODEL")
	c := llm.NewClient(url, key, model)
	return &liveRunner{inner: c, effort: os.Getenv("DUN_FOLD_EVAL_EFFORT")}
}

func (r *liveRunner) ChatStream(ctx context.Context, msgs []llm.Message, tools []llm.ToolDef, opts *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	var o llm.ChatOpts
	if opts != nil {
		o = *opts
	}
	if r.effort != "" {
		o.Effort = llm.Effort(r.effort)
	}
	call := liveCall{maxTokens: o.MaxTokens, effort: string(o.Effort), toolsSent: len(tools)}
	ch, err := r.inner.ChatStream(ctx, msgs, tools, &o)
	if err != nil {
		call.err = err.Error()
		r.add(call)
		return nil, err
	}
	out := make(chan llm.StreamChunk, 16)
	go func() {
		defer close(out)
		for c := range ch {
			call.reasoningChars += len(c.Reasoning)
			if c.ToolCall != nil {
				call.toolCalls++
			}
			if c.FinishReason != "" {
				call.finish = c.FinishReason
			}
			if c.Error != "" {
				call.err = c.Error
			}
			if c.Usage != nil {
				call.completion = c.Usage.CompletionTokens
				if n, ok := c.Usage.ReportedReasoningTokens(); ok {
					call.reasoningTokens = n
				}
			}
			out <- c
		}
		r.add(call)
	}()
	return out, nil
}

func (r *liveRunner) add(c liveCall) {
	r.mu.Lock()
	r.calls = append(r.calls, c)
	r.mu.Unlock()
}

func (r *liveRunner) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var b strings.Builder
	for i, c := range r.calls {
		fmt.Fprintf(&b, "\n  call %d: effort %q max_tokens %d → finish %q, completion %d, thinking %d tok (%d chars streamed), %d tool call(s), %d tools sent",
			i+1, c.effort, c.maxTokens, c.finish, c.completion, c.reasoningTokens, c.reasoningChars, c.toolCalls, c.toolsSent)
		if c.err != "" {
			b.WriteString(", error " + c.err)
		}
	}
	return b.String()
}

const standInSystem = "You are dun, a coding agent working in a terminal on the user's task. " +
	"Use the tools to read, run and edit; finish the task, then say what you did."

// standInTools are the shapes of dun's main tools, for a live prefix fold.
func standInTools() []llm.ToolDef {
	def := func(name, desc string, props map[string]any, req ...string) llm.ToolDef {
		var d llm.ToolDef
		d.Type = "function"
		d.Function.Name = name
		d.Function.Description = desc
		d.Function.Parameters = map[string]any{"type": "object", "properties": props, "required": req}
		return d
	}
	str := map[string]any{"type": "string"}
	return []llm.ToolDef{
		def("exec", "Run a shell command.", map[string]any{"command": str}, "command"),
		def("file_read", "Read a file.", map[string]any{"path": str}, "path"),
		def("file_write", "Write a file.", map[string]any{"path": str, "content": str}, "path", "content"),
		def("plan_update", "Update a plan item.", map[string]any{"id": str, "status": str}, "id"),
	}
}
