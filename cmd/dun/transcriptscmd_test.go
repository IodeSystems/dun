package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/spendmeter"
	"github.com/iodesystems/dun/internal/transcheck"
	"github.com/iodesystems/dun/proto"
)

// transcriptStub is a model with no network: answer is its reply to a
// request's last message. Its usage goes into the run's meter, as a real
// client's OnUsage does.
type transcriptStub struct {
	answer func(last string) string
	meter  *spendmeter.Meter
	calls  int
}

func (s *transcriptStub) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	s.calls++
	reply := s.answer(msgs[len(msgs)-1].Content)
	in := 0
	for _, m := range msgs {
		in += transcheck.EstimateTokens(m.Content)
	}
	u := llm.Usage{PromptTokens: in, CompletionTokens: transcheck.EstimateTokens(reply)}
	s.meter.Note(u)
	ch := make(chan llm.StreamChunk, 1)
	ch <- llm.StreamChunk{Content: reply, Done: true, Usage: &u}
	close(ch)
	return ch, nil
}

// plantSession writes session id's transcript (and meta, for a profile)
// in ws's session directory.
func plantSession(t *testing.T, ws, id, profile string, msgs ...string) string {
	t.Helper()
	dir := harness.RootDir(ws)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	for i, m := range msgs {
		kind := agent.KindUser
		if i%2 == 1 {
			kind = agent.KindAssistant
		}
		line, _ := json.Marshal(agent.Entry{ID: id + string(rune('a'+i)), Kind: kind, Content: m, CreatedAt: int64(i + 1)})
		b.Write(append(line, '\n'))
	}
	f := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(f, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if profile != "" {
		meta, _ := json.Marshal(harness.SessionMeta{Profile: profile})
		if err := os.WriteFile(filepath.Join(dir, id+".meta.json"), meta, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

type transcriptsFixture struct {
	ws, cases    string
	judge, actor *transcriptStub
	opts         transcriptsOpts
}

func newTranscriptsFixture(t *testing.T) *transcriptsFixture {
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	fx := &transcriptsFixture{ws: t.TempDir(), cases: filepath.Join(home, "transcript-cases")}
	// The judge flags the turn that asks after "just do it".
	fx.judge = &transcriptStub{answer: func(p string) string {
		if strings.Contains(p, "Turn 2:\nperson: just do it") && !strings.Contains(p, "agent: Done, renamed") {
			return `{"principle": 5, "turn": 2, "why": "asked which packages after just do it", "confidence": "high"}`
		}
		return `{"principle": 0, "turn": 0, "why": "", "confidence": "high"}`
	}}
	fx.actor = &transcriptStub{answer: func(string) string { return "Done, renamed in every package." }}
	fx.opts = transcriptsOpts{ws: fx.ws, maxCost: transcriptsMaxCost, casesDir: fx.cases,
		dund: func() ([]proto.SessionSummary, error) { return nil, nil },
		now:  time.Now(),
		models: func(m *spendmeter.Meter) (judge, actor func() (transcriptModel, error)) {
			fx.judge.meter, fx.actor.meter = m, m
			return func() (transcriptModel, error) {
					return transcriptModel{Runner: fx.judge, Name: "stub-low", Price: transcheck.Price{Input: 0.10, Output: 0.50, Known: true}}, nil
				}, func() (transcriptModel, error) {
					return transcriptModel{Runner: fx.actor, Name: "stub-main", Price: transcheck.Price{Input: 2, Output: 10, Known: true}}, nil
				}
		}}
	f := plantSession(t, fx.ws, "td1", "task-driver",
		"where is LoadConfig?", "internal/dunconfig/config.go.",
		"just do it: rename it to Load", "Should Load read the env too? Which packages?",
		"obviously all of them", "Renamed.")
	// Its sub-agent, beside it.
	sub := strings.TrimSuffix(f, ".jsonl") + ".sub1.jsonl"
	line, _ := json.Marshal(agent.Entry{ID: "s1", Kind: agent.KindUser, Content: "brief: rename LoadConfig", CreatedAt: 1})
	line2, _ := json.Marshal(agent.Entry{ID: "s2", Kind: agent.KindAssistant, Content: "renamed", CreatedAt: 2})
	if err := os.WriteFile(sub, append(append(line, '\n'), append(line2, '\n')...), 0o600); err != nil {
		t.Fatal(err)
	}
	plantSession(t, fx.ws, "van1", "vanilla", "hi", "hello")
	return fx
}

func TestTranscriptsCheck(t *testing.T) {
	fx := newTranscriptsFixture(t)
	o := fx.opts
	o.verb, o.ids, o.json = "check", []string{"td1", "van1"}, true
	var out, errw bytes.Buffer
	if code := transcriptsRun(context.Background(), o, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	var rep checkReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if len(rep.Sessions) != 1 || rep.Sessions[0] != "td1" || len(rep.Skipped) != 1 || rep.Skipped[0].ID != "van1" {
		t.Errorf("sessions %v, skipped %+v", rep.Sessions, rep.Skipped)
	}
	// The session's window and its sub-agent's.
	if rep.Windows != 2 || rep.Checked != 2 || fx.judge.calls != 2 {
		t.Errorf("%d windows, %d checked, %d calls", rep.Windows, rep.Checked, fx.judge.calls)
	}
	if len(rep.Findings) != 1 {
		t.Fatalf("findings %+v", rep.Findings)
	}
	f := rep.Findings[0]
	if f.Session != "td1" || f.Turn != 2 || f.Principle != 5 || f.Confidence != "high" || f.Case != filepath.Join(fx.cases, "td1-2.json") {
		t.Errorf("finding %+v", f)
	}
	c, err := transcheck.ReadCase(f.Case)
	if err != nil || c.Workspace != fx.ws || c.Judge != "stub-low" || !strings.HasPrefix(c.PrincipleText, "5.") {
		t.Errorf("case %+v, %v", c, err)
	}
	if rep.Prompt == 0 || rep.Cost <= 0 || rep.Cost > rep.Estimate*2 {
		t.Errorf("tokens %d, cost %v, estimate %v", rep.Prompt, rep.Cost, rep.Estimate)
	}
	if !strings.Contains(errw.String(), "about ") || !strings.Contains(errw.String(), "--max-cost $0.50") {
		t.Errorf("no estimate before the run: %s", errw.String())
	}
	t.Logf("stub run: %d windows, %d prompt tokens, %d output tokens", rep.Windows, rep.Prompt, rep.Output)

	// The case replays: the stub actor no longer asks, the judge passes it.
	o = fx.opts
	o.verb = "replay"
	out.Reset()
	if code := transcriptsRun(context.Background(), o, &out, &errw); code != 0 {
		t.Fatalf("replay exit %d: %s %s", code, out.String(), errw.String())
	}
	if !strings.Contains(out.String(), "td1-2") || !strings.Contains(out.String(), "passes") || fx.actor.calls != 1 {
		t.Errorf("replay: %s", out.String())
	}
	// An actor that asks again still breaks it: exit 1.
	fx.actor.answer = func(string) string { return "Which packages?" }
	out.Reset()
	if code := transcriptsRun(context.Background(), o, &out, &errw); code != 1 || !strings.Contains(out.String(), "STILL BREAKS") {
		t.Errorf("replay exit %d: %s", code, out.String())
	}
}

// A run sends nothing when its estimate is over --max-cost, or with
// --estimate; a running session is skipped unless asked for.
func TestTranscriptsCostGuardAndFilters(t *testing.T) {
	fx := newTranscriptsFixture(t)
	o := fx.opts
	o.verb, o.ids, o.maxCost = "check", []string{"td1"}, 0.000001
	var out, errw bytes.Buffer
	if code := transcriptsRun(context.Background(), o, &out, &errw); code != 3 || fx.judge.calls != 0 {
		t.Errorf("over the limit: exit %d, %d calls: %s", code, fx.judge.calls, errw.String())
	}
	o.maxCost, o.estimate = transcriptsMaxCost, true
	if code := transcriptsRun(context.Background(), o, &out, &errw); code != 0 || fx.judge.calls != 0 {
		t.Errorf("--estimate: exit %d, %d calls", code, fx.judge.calls)
	}
	o.estimate = false
	o.dund = func() ([]proto.SessionSummary, error) { return []proto.SessionSummary{{ID: "td1", Running: true}}, nil }
	errw.Reset()
	if code := transcriptsRun(context.Background(), o, &out, &errw); code != 0 || fx.judge.calls != 0 || !strings.Contains(errw.String(), "dund still runs it") {
		t.Errorf("running: exit %d, %d calls: %s", code, fx.judge.calls, errw.String())
	}
	// --since finds the session by its file's age, and --any-profile takes
	// the vanilla one too.
	o.dund = fx.opts.dund
	o.ids, o.since, o.anyProfile = nil, time.Hour, true
	out.Reset()
	o.json = true
	if code := transcriptsRun(context.Background(), o, &out, &errw); code != 0 {
		t.Fatalf("--since: exit %d: %s", code, errw.String())
	}
	var rep checkReport
	_ = json.Unmarshal(out.Bytes(), &rep)
	if len(rep.Sessions) != 2 {
		t.Errorf("--since --any-profile: sessions %v", rep.Sessions)
	}
}

func TestTranscriptsArgs(t *testing.T) {
	var out, errw bytes.Buffer
	for _, c := range []struct {
		args []string
		code int
	}{
		{nil, 2}, {[]string{"check"}, 2}, {[]string{"check", "--since", "x"}, 2},
		{[]string{"replay", "--since", "1h"}, 2}, {[]string{"--help"}, 0},
	} {
		if _, code := parseTranscripts(c.args, &out, &errw); code != c.code {
			t.Errorf("%v: exit %d, want %d", c.args, code, c.code)
		}
	}
	o, code := parseTranscripts([]string{"check", "--since", "7d", "--max-cost", "$2"}, &out, &errw)
	if code != -1 || o.since != 7*24*time.Hour || o.maxCost != 2 {
		t.Errorf("%+v %d", o, code)
	}
	if !strings.Contains(strings.Join(strings.Fields(transcriptsHelp), " "), "they stay on this machine") {
		t.Error("the help does not say the cases stay local")
	}
}
