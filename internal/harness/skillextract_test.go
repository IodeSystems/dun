package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/repairs"
)

// skillHarness is a harness with extraction set to mode, whose model
// answers each extraction with the next of replies.
func skillHarness(t *testing.T, mode string, replies ...string) (*Harness, *scriptRunner) {
	t.Helper()
	sr := &scriptRunner{}
	for _, r := range replies {
		sr.rounds = append(sr.rounds, func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
			out <- llm.StreamChunk{Content: r}
			out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{PromptTokens: 500, CompletionTokens: 120,
				Cost: llm.Cost{Amount: 0.0012, Currency: "USD", Reported: true}}}
		})
	}
	h, _ := harness(t, func(c *Config) { c.SkillExtract = mode; c.Client = sr })
	return h, sr
}

func skillExec(cmd string) llm.ToolCall {
	var tc llm.ToolCall
	tc.Function.Name = "exec"
	b, _ := json.Marshal(map[string]string{"command": cmd})
	tc.Function.Arguments = string(b)
	return tc
}

func TestSkillTarget(t *testing.T) {
	parallel(t)
	for _, c := range []struct{ tool, args, want string }{
		{"exec", `{"command":"go test ./internal/x -run Foo"}`, "exec go test"},
		{"exec", `{"command":"./build.sh --fast"}`, "exec ./build.sh"},
		{"file_edit", `{"path":"a/b.go","old":"x"}`, "file_edit a/b.go"},
		{"exec", `{}`, "exec"},
	} {
		if got := skillTarget(c.tool, c.args); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.tool, c.args, got, c.want)
		}
	}
}

// Churn: three failed results, then one that works on a failed call's
// target, is an episode; a streak ended on another target, or too short, is
// not. Off: nothing is recorded.
func TestSkillChurnEpisode(t *testing.T) {
	parallel(t)
	h, _ := skillHarness(t, "churn")
	for range 3 {
		h.skillNoteCall(skillExec("go test ./..."), "FAIL", true)
	}
	h.skillNoteCall(skillExec("ls"), "ok", false) // another target: nothing
	for range 2 {
		h.skillNoteCall(skillExec("go test ./..."), "FAIL", true)
	}
	h.skillNoteCall(skillExec("go test ./..."), "ok", false) // 2: too short
	if n := len(h.skill.pending); n != 0 {
		t.Fatalf("pending %d, want 0", n)
	}
	for range 4 {
		h.skillNoteCall(skillExec("go vet ./..."), "error", true)
	}
	h.skillNoteCall(skillExec("go vet ./x"), "ok", false)
	if len(h.skill.pending) != 1 || h.skill.pending[0].Fails != 4 || h.skill.pending[0].Fix.Target != "exec go vet" {
		t.Fatalf("episode %+v", h.skill.pending)
	}

	off, _ := skillHarness(t, "")
	for range 3 {
		off.skillNoteCall(skillExec("go test"), "FAIL", true)
	}
	off.skillNoteCall(skillExec("go test"), "ok", false)
	if len(off.skill.pending) != 0 || off.SkillStats() != nil {
		t.Errorf("off: %v %v", off.skill.pending, off.SkillStats())
	}
}

// Task: a step closed done after enough calls is an episode; one with too
// few is not.
func TestSkillTaskEpisode(t *testing.T) {
	parallel(t)
	h, _ := skillHarness(t, "task")
	add := func(title string) {
		_ = h.planEdit(func(p *taskgraph.Graph) error {
			n, err := planfile.Add(p, title, "low", nil, "it builds", "", "")
			if err != nil {
				return err
			}
			return planfile.SetStatus(p, n.ID, taskgraph.Doing, "")
		})
	}
	add("a")
	for range 4 {
		h.skillNoteCall(skillExec("make"), "ok", false)
	}
	_ = h.planEdit(func(p *taskgraph.Graph) error { return planfile.SetStatus(p, "1", taskgraph.Done, "make passed") })
	add("b")
	h.skillNoteCall(skillExec("make"), "ok", false)
	_ = h.planEdit(func(p *taskgraph.Graph) error { return planfile.SetStatus(p, "2", taskgraph.Done, "done") })
	if len(h.skill.pending) != 1 || h.skill.pending[0].Step != "a" || h.skill.pending[0].Account != "make passed" || len(h.skill.pending[0].Tried) != 4 {
		t.Fatalf("pending %+v", h.skill.pending)
	}
}

const goodDraft = `{"name": "Bisect Failing Build", "description": "Find which change broke a build by halving the range of changes.", "when": "A build that used to pass now fails and the cause is not obvious.", "steps": ["Find the last change where the build passed.", "Test the change halfway between that one and the current one.", "Repeat on the half that holds the break until one change is left."]}`

// The held episodes go out once a turn verifies: a draft that passes is
// written to the drafts dir; a specific one is rejected; one like an
// existing draft is a duplicate; skip is counted. The stats count each,
// with the calls' tokens and cost, and the cap holds.
func TestSkillFlush_Outcomes(t *testing.T) {
	parallel(t)
	specific := `{"name": "fix-widget", "description": "Fix the build of internal/widget/build.go.", "when": "always", "steps": ["Open internal/widget/build.go.", "Fix it."]}`
	h, sr := skillHarness(t, "churn", goodDraft, specific, goodDraft, `{"skip": true}`)
	ep := skillEpisode{Trigger: "churn", Fails: 3, Tried: []skillCall{{Tool: "exec", Args: `{"command":"make"}`, Out: "error", Failed: true}},
		Fix: skillCall{Tool: "exec", Args: `{"command":"make"}`, Out: "ok"}}
	for range 4 {
		h.skillHold(ep)
	}
	outs := h.skillFlush(context.Background())
	if len(outs) != skillCap || sr.calls() != skillCap {
		t.Fatalf("outs %v, calls %d: the cap is %d", outs, sr.calls(), skillCap)
	}
	st := h.SkillStats()
	if st.Fired != 3 || st.Drafted != 1 || st.Rejected != 1 || st.Duplicate != 1 || st.Dropped != 1 || st.Episodes != 4 {
		t.Errorf("stats %+v", *st)
	}
	if st.Generated != 360 || st.Currency != "USD" || st.CostCalls != 3 || st.Cost < 0.0035 {
		t.Errorf("usage %+v", *st)
	}
	if !strings.Contains(outs[1], "a path") && !strings.Contains(outs[1], "file name") {
		t.Errorf("specific: %q", outs[1])
	}
	drafts := h.skillDrafts(false)
	if len(drafts) != 1 || drafts[0].Name != "bisect-failing-build" || !strings.HasPrefix(drafts[0].Extracted, "churn ") {
		t.Fatalf("drafts %+v", drafts)
	}
	b, _ := os.ReadFile(filepath.Join(drafts[0].Dir, "SKILL.md"))
	for _, want := range []string{"name: bisect-failing-build", "## When to use", "## Steps", "3. Repeat"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("SKILL.md lacks %q:\n%s", want, b)
		}
	}
	// A draft is not a loaded skill.
	for _, s := range h.Skills() {
		if s.Name == "bisect-failing-build" {
			t.Error("a draft is loaded as a skill")
		}
	}
	if side := h.SideCalls()["learn"]; side == nil || side["calls"] != 3 {
		t.Errorf("learn side calls: %v", side)
	}
}

// The gate: no flush until the plan has a done step and none open.
func TestSkillAfterTurn_Gate(t *testing.T) {
	parallel(t)
	h, sr := skillHarness(t, "churn", goodDraft)
	h.skillHold(skillEpisode{Trigger: "churn", Fails: 3, Fix: skillCall{Tool: "exec"}})
	_ = h.planEdit(func(p *taskgraph.Graph) error {
		if _, err := planfile.Add(p, "a", "low", nil, "x", "", ""); err != nil {
			return err
		}
		return planfile.SetStatus(p, "1", taskgraph.Doing, "")
	})
	h.skillAfterTurn(context.Background(), nil)
	h.skill.wg.Wait()
	if sr.calls() != 0 {
		t.Fatalf("flushed with a step open")
	}
	_ = h.planEdit(func(p *taskgraph.Graph) error { return planfile.SetStatus(p, "1", taskgraph.Done, "ok") })
	h.skillAfterTurn(context.Background(), context.Canceled)
	h.skill.wg.Wait()
	if sr.calls() != 0 {
		t.Fatalf("flushed after a failed turn")
	}
	h.skillAfterTurn(context.Background(), nil)
	h.skill.wg.Wait()
	if sr.calls() != 1 || h.SkillStats().Drafted != 1 {
		t.Fatalf("calls %d, stats %+v", sr.calls(), h.SkillStats())
	}
}

func TestSkillPrompt_NoTaskText(t *testing.T) {
	parallel(t)
	p := skillPrompt(skillEpisode{Trigger: "task", Step: "add the parser", DoneWhen: "tests pass", Account: "ran them",
		Tried: []skillCall{{Tool: "exec", Args: "make", Out: "ok"}}})
	for _, want := range []string{"finished a step", "The step: add the parser", "Done when: tests pass", "1. exec: make"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
}

// Each extraction and review is a line in the stats ledger, and the month's
// report counts them with their tokens and cost.
func TestSkillLedger(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	sr := &scriptRunner{}
	for _, r := range []string{goodDraft, `{"skip": true}`} {
		sr.rounds = append(sr.rounds, func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
			out <- llm.StreamChunk{Content: r}
			out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{PromptTokens: 500, CompletionTokens: 100,
				Cost: llm.Cost{Amount: 0.002, Currency: "USD", Reported: true}}}
		})
	}
	h, _ := harness(t, func(c *Config) { c.SkillExtract = "task"; c.Client = sr; c.StatsLedger = NewStatsLedger(dir) })
	h.skillHold(skillEpisode{Trigger: "task", Step: "s", Tried: []skillCall{{Tool: "exec"}}})
	h.skillHold(skillEpisode{Trigger: "task", Step: "s", Tried: []skillCall{{Tool: "exec"}}})
	h.skillFlush(context.Background())
	if _, err := h.SkillDraftsCommand("approve bisect-failing-build"); err != nil {
		t.Fatal(err)
	}
	rep := repairs.Read(dir, time.Now())
	s := rep.Skills
	if s == nil || s.Fired != 2 || s.ByOutcome["drafted"] != 1 || s.ByOutcome["skipped"] != 1 || s.ByTrigger["task"] != 2 ||
		s.Tokens != 1200 || s.CostCalls != 2 || s.Approved != 1 {
		t.Fatalf("month: %+v", s)
	}
	if side := h.SideCalls()["learn"]; side["cost_calls"] != 2 || side["cur"] != "USD" {
		t.Errorf("learn side-call cost: %v", side)
	}
	if got := repairs.RenderSkills(s, repairs.Plain); !strings.Contains(got, "2 extraction calls") || !strings.Contains(got, "1 approved") {
		t.Errorf("render: %q", got)
	}
}
