package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
)

// reviewLogB builds a synthetic session log, a second apart an entry.
type reviewLogB struct {
	entries []agent.Entry
	at      time.Time
	n       int
}

func (b *reviewLogB) add(e agent.Entry) {
	b.n++
	b.at = b.at.Add(time.Second)
	if e.ID == "" {
		e.ID = fmt.Sprintf("e%d", b.n)
	}
	e.CreatedAt = b.at.UnixNano()
	b.entries = append(b.entries, e)
}

func (b *reviewLogB) user(text string) { b.add(agent.Entry{Kind: agent.KindUser, Content: text}) }

// call adds a call and its result.
func (b *reviewLogB) call(tool string, args map[string]string, out string) {
	raw, _ := json.Marshal(args)
	id := fmt.Sprintf("c%d", b.n)
	b.add(agent.Entry{Kind: agent.KindToolCall, ToolName: tool, ToolCallID: id, Content: string(raw)})
	b.add(agent.Entry{Kind: agent.KindToolResult, ToolName: tool, ToolCallID: id, Content: out})
}

// synthLog is a session that thrashed every way the facts look for.
func synthLog() []agent.Entry {
	b := &reviewLogB{at: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}
	b.user("make the parser accept tabs")
	b.add(agent.Entry{Kind: agent.KindAssistant, Content: "looking", Usage: &agent.EntryUsage{Processed: 1000, Cached: 3000, Generated: 200}})
	// A test that keeps failing the same way, then passes: failing runs
	// and a fail streak resolved on its target.
	for range 3 {
		b.call("bash", map[string]string{"command": "go test ./parser"}, "--- FAIL: TestTabs (0.00s)\n    parser_test.go:12: got 1\n[exit: status 1]")
	}
	b.call("bash", map[string]string{"command": "go test ./parser"}, "ok  parser 0.1s")
	// An edit and its revert.
	b.call("write", map[string]string{"path": "parser.go", "old": "a := 1", "new": "a := 2"}, "edited parser.go: +1 -1")
	b.call("write", map[string]string{"path": "parser.go", "old": "a := 2", "new": "a := 1"}, "edited parser.go: +1 -1")
	b.user("still broken")
	// A read that fails the same way three times, a loop cut between.
	for range 3 {
		b.call("read", map[string]string{"path": "lexer.go"}, "ERROR: open lexer.go: no such file or directory")
	}
	b.call("read", map[string]string{"path": "lexer.go"}, loopRefusal("read", "ERROR: open lexer.go"))
	b.call("bash", map[string]string{"command": "git checkout -- parser.go"}, "")
	b.add(agent.Entry{Kind: agent.KindNotification, Tag: "tool_loop", Content: "the same call 4 times"})
	b.add(agent.Entry{Kind: agent.KindNotification, Tag: agent.EmptyReplyTag, Content: "your reply was empty"})
	b.add(agent.Entry{Kind: kindTurnError, Content: "context deadline exceeded"})
	b.user("try again")
	// One file changed five times; then a long stretch that changes none.
	for i := range 5 {
		b.call("write", map[string]string{"path": "lexer_tab.go", "content": fmt.Sprintf("package p // %d", i)}, "wrote lexer_tab.go (1 line, new)")
	}
	for i := range reviewIdleCalls {
		b.call("bash", map[string]string{"command": fmt.Sprintf("grep -n tab file%d.go", i)}, "nothing")
	}
	b.add(agent.Entry{Kind: kindCommand, Content: "/session-review"}) // the person's: not the session's work
	return b.entries
}

func episodesOf(f ReviewFacts, kind string) []ReviewEpisode {
	var out []ReviewEpisode
	for _, ep := range f.Episodes {
		if ep.Kind == kind {
			out = append(out, ep)
		}
	}
	return out
}

// The facts, from the log alone: each detector finds its episode, with its
// turns and calls.
func TestReviewFacts_SyntheticLog(t *testing.T) {
	parallel(t)
	f := reviewFacts(synthLog())
	if len(f.Turns) != 3 || f.Calls != 6+5+5+reviewIdleCalls || f.Failed != 7 {
		t.Fatalf("turns %d calls %d failed %d", len(f.Turns), f.Calls, f.Failed)
	}
	if t1 := f.Turns[0]; t1.Calls != 6 || t1.Failed != 3 || t1.Rounds != 1 || t1.Prompt != 4000 || t1.Generated != 200 || t1.Wall <= 0 {
		t.Errorf("turn 1 %+v", t1)
	}
	for kind, want := range map[string]string{
		epRunFail:   "bash go test failed 3 of 4 runs",
		epStreak:    "3 failed calls in a row (bash go test); resolved by #4 bash go test",
		epUndone:    "#6 reverted #5 on parser.go",
		epRepeat:    "read lexer.go failed 3 times the same way",
		epLoopCut:   "dun refused #10 read lexer.go",
		epRedone:    "lexer_tab.go changed 5 times",
		epTimeout:   "the turn failed: context deadline exceeded",
		epRetry:     "repair empty-reply",
		epNoProgess: fmt.Sprintf("%d calls (#17-#%d) changed no file", reviewIdleCalls, 16+reviewIdleCalls),
	} {
		eps := episodesOf(f, kind)
		found := false
		for _, ep := range eps {
			if strings.Contains(ep.Text, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no episode saying %q in %+v", kind, want, eps)
		}
	}
	if eps := episodesOf(f, epUndone); len(eps) != 2 || !strings.Contains(eps[1].Text, "git checkout -- parser.go") {
		t.Errorf("undone: %+v", eps)
	}
	if eps := episodesOf(f, epLoopCut); len(eps) != 2 {
		t.Errorf("loop cuts (dun's refusal, agentkit's notice): %+v", eps)
	}
	if ep := episodesOf(f, epUndone)[0]; ep.From != 1 || ep.To != 1 || len(ep.Calls) != 2 {
		t.Errorf("revert's range %d-%d calls %v", ep.From, ep.To, ep.Calls)
	}
	md := f.Markdown()
	for _, want := range []string{"### Episodes", "**fail streak**, t1 #1-#4:", "| t2 | still broken |", "### Turns"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

// The excerpts keep the episodes' entries and every person's message, and
// stay inside their bound.
func TestReviewExcerpts_Bounded(t *testing.T) {
	parallel(t)
	entries := synthLog()
	f := reviewFacts(entries)
	all := strings.Join(reviewExcerpts(entries, f, 1<<20), "\n")
	for _, want := range []string{"t1 [user] make the parser accept tabs", "[#1 bash]", "[#1 result, failed]", "t2 [turn error] context deadline", "… "} {
		if !strings.Contains(all, want) {
			t.Errorf("excerpts lack %q:\n%s", want, all)
		}
	}
	small := reviewExcerpts(entries, f, 2000)
	n := 0
	for _, l := range small {
		n += len([]rune(l)) + 1
	}
	if n > 2400 || !strings.Contains(strings.Join(small, "\n"), "left out here") {
		t.Errorf("bounded excerpts: %d runes\n%s", n, strings.Join(small, "\n"))
	}
}

const reviewReply = `## Thrash and churn
- **t1-t2** (calls #1-#9): the agent ran the test before reading the lexer. Root cause: wrong assumption.

## What would prevent it
- [skill] read-before-retest: read the failing test's code before running it again. Addresses t1.
- [rule] "Run one test with -run, not the package."
- [harness] say when a file a read names does not exist.

## Keep
- the revert put the file back cleanly.`

// The review: the facts and excerpts in one side call (the model mocked),
// shown with where it was saved, saved beside the session; its [skill]
// item goes to skill extraction only when asked, and drafts there.
func TestReviewSession_SavesAndExtracts(t *testing.T) {
	sr := &scriptRunner{}
	for _, r := range []string{reviewReply, goodDraft} {
		sr.rounds = append(sr.rounds, func(_ context.Context, _ []llm.Message, out chan<- llm.StreamChunk) {
			out <- llm.StreamChunk{Content: r}
			out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{PromptTokens: 900, CompletionTokens: 150}}
		})
	}
	h, _ := harness(t, func(c *Config) { c.Client = sr })
	for _, e := range synthLog() {
		if err := h.store.Append(context.Background(), "dun", e); err != nil {
			t.Fatal(err)
		}
	}
	rv, err := h.ReviewSession(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if sr.calls() != 1 {
		t.Fatalf("%d model calls, want 1", sr.calls())
	}
	prompt := sr.sent[0][len(sr.sent[0])-1].Content
	for _, want := range []string{reviewInstruction, "# Facts", "fail streak", "# Excerpts", "make the parser accept tabs"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "/session-review") {
		t.Error("the person's command reached the review")
	}
	want := strings.TrimSuffix(h.cfg.SessionFile, ".jsonl") + ".review1.md"
	if rv.Path != want {
		t.Fatalf("saved to %q, want %q", rv.Path, want)
	}
	b, _ := os.ReadFile(rv.Path)
	for _, w := range []string{"# Session review: ", "## Thrash and churn", "## What would prevent it", "## Keep", "## Facts", "### Turns"} {
		if !strings.Contains(string(b), w) {
			t.Errorf("saved review lacks %q", w)
		}
	}
	if len(rv.Skills) != 1 || rv.Skills[0].Name != "read-before-retest" {
		t.Fatalf("skills %+v", rv.Skills)
	}
	msg := rv.Message()
	for _, w := range []string{"Saved to " + want, "1. read-before-retest", "/session-review extract"} {
		if !strings.Contains(msg, w) {
			t.Errorf("message lacks %q", w)
		}
	}
	if len(h.skillDrafts(false)) != 0 {
		t.Fatal("a review drafted a skill unasked")
	}
	if h.SideCalls()["review"] == nil {
		t.Error("the review side call is not counted")
	}
	if _, err := h.ReviewExtract(context.Background(), "2"); err == nil {
		t.Error("extract 2 of 1 skill: no error")
	}
	out, err := h.ReviewExtract(context.Background(), "1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "drafted bisect-failing-build") {
		t.Fatalf("extract: %q", out)
	}
	ask := sr.sent[1][len(sr.sent[1])-1].Content
	if !strings.Contains(ask, "a review of the session proposed a skill") || !strings.Contains(ask, "read-before-retest") {
		t.Errorf("extraction prompt:\n%s", ask)
	}
	drafts := h.skillDrafts(false)
	if len(drafts) != 1 || !strings.HasPrefix(drafts[0].Extracted, "review ") {
		t.Fatalf("drafts %+v", drafts)
	}
	if st := h.SkillStats(); st == nil || st.Fired != 1 || st.Drafted != 1 {
		t.Errorf("skill stats %+v", st)
	}
}

// Another session by id or prefix, beside this one; its recap archive
// adds what the recap took out.
func TestReviewLog_OtherSession(t *testing.T) {
	h, _ := harness(t)
	dir := filepath.Dir(h.cfg.SessionFile)
	entries := synthLog()
	write := func(p string, es []agent.Entry) {
		var b strings.Builder
		for _, e := range es {
			raw, _ := json.Marshal(e)
			b.Write(append(raw, '\n'))
		}
		if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "20261201-aaa.jsonl"), entries[10:])
	write(filepath.Join(dir, "20261201-aaa.recap1.jsonl"), entries[:12])
	write(filepath.Join(dir, "20261201-aab.jsonl"), entries[:1])
	got, file, name, err := h.reviewLog("20261201-aaa")
	if err != nil || name != "20261201-aaa" || !strings.HasSuffix(file, "20261201-aaa.jsonl") {
		t.Fatalf("%v %q %q", err, file, name)
	}
	if len(got) != len(entries)-1 { // the command entry is left out
		t.Errorf("%d entries, want %d: the archive's, each once", len(got), len(entries)-1)
	}
	if _, _, _, err := h.reviewLog("20261201-aa"); err == nil || !strings.Contains(err.Error(), "2 sessions") {
		t.Errorf("an ambiguous prefix: %v", err)
	}
	if _, _, name, err := h.reviewLog("20261201-aab"); err != nil || name != "20261201-aab" {
		t.Errorf("by id: %v %q", err, name)
	}
	if _, _, _, err := h.reviewLog("../x"); err == nil {
		t.Error("a path was taken as an id")
	}
}

func TestReviewSkills_Parse(t *testing.T) {
	parallel(t)
	got := reviewSkills(reviewReply + "\n## Extra\n- [skill] not-this: no")
	if len(got) != 1 || got[0].Name != "read-before-retest" || !strings.HasPrefix(got[0].Text, "read the failing test's code") {
		t.Errorf("%+v", got)
	}
	if reviewSkills("## Keep\n- [skill] x: y") != nil {
		t.Error("a skill outside What would prevent it")
	}
}
