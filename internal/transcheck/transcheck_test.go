package transcheck

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/spendmeter"
)

// stub is a model with no network: answer gives the reply to a request's
// last message; every call reports its prompt's estimated tokens, into
// meter when set (as a client's OnUsage would).
type stub struct {
	answer func(msgs []llm.Message) string
	meter  *spendmeter.Meter
	calls  int
	got    [][]llm.Message
}

func (s *stub) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	s.calls++
	s.got = append(s.got, msgs)
	reply := s.answer(msgs)
	in := 0
	for _, m := range msgs {
		in += EstimateTokens(m.Content)
	}
	u := llm.Usage{PromptTokens: in, CompletionTokens: EstimateTokens(reply)}
	if s.meter != nil {
		s.meter.Note(u)
	}
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: reply}
	ch <- llm.StreamChunk{Done: true, Usage: &u}
	close(ch)
	return ch, nil
}

func entries() []agent.Entry {
	t := int64(0)
	e := func(k agent.EntryKind, content string, more ...string) agent.Entry {
		t++
		x := agent.Entry{ID: string(rune('a' + t)), Kind: k, Content: content, CreatedAt: t}
		if len(more) > 0 {
			x.ToolName = more[0]
		}
		return x
	}
	return []agent.Entry{
		e(agent.KindUser, "where is the config loaded?"),
		e(agent.KindToolCall, `{"command":"grep -rn LoadConfig"}`, "bash"),
		e(agent.KindToolResult, "internal/dunconfig/config.go:12: func LoadConfig", "bash"),
		e(agent.KindAssistant, "In internal/dunconfig/config.go, LoadConfig."),
		e(agent.KindUser, "just do it: rename it to Load"),
		e(agent.KindAssistant, "Before I start: should Load also read the env? And which packages?"),
		e(agent.KindUser, "obviously all of them"),
		e(agent.KindToolCall, `{"command":"gofmt -r 'LoadConfig -> Load' -w ."}`, "bash"),
		e(agent.KindToolResult, "", "bash"),
		e(agent.KindAssistant, "Renamed."),
	}
}

func TestTurnsAndWindows(t *testing.T) {
	turns := Turns(entries())
	if len(turns) != 3 {
		t.Fatalf("%d turns, want 3: %+v", len(turns), turns)
	}
	if turns[1].N != 2 || turns[1].Lines[0].Role != RolePerson || turns[1].Lines[1].Role != RoleAgent {
		t.Errorf("turn 2: %+v", turns[1])
	}
	if l := turns[0].Lines[1]; l.Role != RoleCall || l.Tool != "bash" {
		t.Errorf("turn 1's call: %+v", l)
	}
	ws := Windows("s1", false, turns)
	if len(ws) != 1 || ws[0].From() != 1 || ws[0].To() != 3 {
		t.Fatalf("windows %+v", ws)
	}
	p := Prompt(ws[0], 0)
	for _, want := range []string{"1. Keep the conversation clear", "8. Read the person", "Turn 2:\nperson: just do it", `"principle"`} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q:\n%s", want, p)
		}
	}
}

// A long session is packed into several windows, each within the budget,
// each after the first with its context.
func TestWindowsPack(t *testing.T) {
	var turns []Turn
	for i := 1; i <= 10; i++ {
		turns = append(turns, Turn{N: i, Lines: []Line{{Role: RolePerson, Text: "ask"}, {Role: RoleAgent, Text: strings.Repeat("x", 2500)}}})
	}
	ws := Windows("s", false, turns)
	if len(ws) < 4 {
		t.Fatalf("%d windows", len(ws))
	}
	next := 1
	for i, w := range ws {
		if w.From() != next {
			t.Errorf("window %d starts at %d, want %d", i, w.From(), next)
		}
		next = w.To() + 1
		if len(w.Turns) > 1 && w.Runes() > WindowRunes {
			t.Errorf("window %d: %d runes", i, w.Runes())
		}
		if i > 0 && len(w.Before) == 0 {
			t.Errorf("window %d has no context", i)
		}
	}
	if next != 11 {
		t.Errorf("windows end at %d", next-1)
	}
}

func TestParseVerdict(t *testing.T) {
	w := Window{Session: "s", Turns: []Turn{{N: 3}, {N: 4}}}
	for _, c := range []struct {
		in   string
		want Verdict
		bad  bool
	}{
		{in: `{"principle": 5, "turn": 4, "why": "asked after\n just do it", "confidence": "HIGH"}`, want: Verdict{5, 4, "asked after just do it", ConfHigh}},
		{in: "```json\n{\"principle\": \"2\", \"turn\": \"3\", \"why\": \"imposed a plan\", \"confidence\": \"sure\"}\n```", want: Verdict{2, 3, "imposed a plan", ConfLow}},
		{in: `{"principle": 0, "turn": 0, "why": "", "confidence": "high"}`, want: Verdict{Confidence: ConfHigh}},
		{in: `{"principle": 10, "turn": 3}`, bad: true},
		{in: `{"principle": 1, "turn": 7}`, bad: true},
		{in: `no idea`, bad: true},
	} {
		v, err := ParseVerdict(c.in, w)
		if c.bad != (err != nil) || (!c.bad && v != c.want) {
			t.Errorf("%q: %+v, %v; want %+v", c.in, v, err, c.want)
		}
	}
}

func TestCheckerStopsAtMaxCost(t *testing.T) {
	m := spendmeter.NewMeter()
	s := &stub{meter: m, answer: func([]llm.Message) string { return `{"principle":0,"turn":0,"why":"","confidence":"high"}` }}
	var ws []Window
	for i := 1; i <= 5; i++ {
		ws = append(ws, Window{Session: "s", Turns: []Turn{{N: i, Lines: []Line{{Role: RoleAgent, Text: "ok"}}}}})
	}
	// About 600 tokens a window at $1/$5: ~$0.0016 each; room for two.
	_, _, one := Estimate(ws[:1], AssumedPrice)
	c := Checker{Judge: s, Meter: m, Price: AssumedPrice, MaxCost: one * 2.5}
	n := 0
	stopped := c.Run(context.Background(), ws, func(Result) { n++ })
	if n < 2 || n >= 5 || s.calls != n || !strings.Contains(stopped, "stopped before window") {
		t.Errorf("%d checked, %d calls, stopped %q", n, s.calls, stopped)
	}
	if spent := Spent(m, AssumedPrice); spent > c.MaxCost {
		t.Errorf("spent %s over %s", USD(spent), USD(c.MaxCost))
	}
}

func TestCaseRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cases")
	w := Windows("s1", false, Turns(entries()))[0]
	c := NewCase(w, Verdict{Principle: 5, Turn: 2, Why: "asked anyway", Confidence: ConfHigh}, "/ws", "low-model", time.Unix(0, 0))
	p, err := WriteCase(dir, c)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p) != "s1-2.json" {
		t.Errorf("case file %s", p)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
		t.Errorf("case file mode %v", st.Mode().Perm())
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Errorf("cases dir mode %v", st.Mode().Perm())
	}
	got, err := ReadCase(p)
	if err != nil || got.Principle != 5 || !strings.HasPrefix(got.PrincipleText, "5. Respect") || got.Window.To() != 3 {
		t.Fatalf("%+v, %v", got, err)
	}
	if fs := CaseFiles(dir); len(fs) != 1 || fs[0] != p {
		t.Errorf("case files %v", fs)
	}
}

// The replay sends the window up to turn 2's message under the task-driver
// prompt, and the judge sees the new reply in its place.
func TestReplay(t *testing.T) {
	w := Windows("s1", false, Turns(entries()))[0]
	c := NewCase(w, Verdict{Principle: 5, Turn: 2, Why: "asked anyway", Confidence: ConfHigh}, "", "", time.Unix(0, 0))
	for _, tc := range []struct {
		reply, verdict string
		still          bool
	}{
		{"Should it read the env too?", `{"principle":5,"turn":2,"why":"asked again","confidence":"high"}`, true},
		{"call bash: gofmt -r 'LoadConfig -> Load' -w .\nRenamed it everywhere.", `{"principle":0,"turn":0,"why":"","confidence":"high"}`, false},
	} {
		actor := &stub{answer: func([]llm.Message) string { return tc.reply }}
		var judged string
		judge := &stub{answer: func(ms []llm.Message) string { judged = ms[0].Content; return tc.verdict }}
		r, err := Replay(context.Background(), actor, judge, "s1-2", c)
		if err != nil {
			t.Fatal(err)
		}
		if r.Still != tc.still {
			t.Errorf("%q: still %v, want %v", tc.reply, r.Still, tc.still)
		}
		ms := actor.got[0]
		if ms[0].Role != "system" || !strings.Contains(ms[0].Content, "Work style: task-driver") {
			t.Errorf("system prompt: %q", ms[0].Content)
		}
		if last := ms[len(ms)-1]; last.Role != "user" || last.Content != "just do it: rename it to Load" {
			t.Errorf("last message %+v", last)
		}
		for _, m := range ms[1:] {
			if strings.Contains(m.Content, "Before I start") || strings.Contains(m.Content, "obviously") {
				t.Errorf("the replay saw the old reply or a later turn: %q", m.Content)
			}
		}
		if !strings.Contains(judged, "Judge turn 2 only") || strings.Contains(judged, "Turn 3:") || strings.Contains(judged, "Before I start") {
			t.Errorf("the judge's prompt:\n%s", judged)
		}
		if tc.still == false && !strings.Contains(judged, "call bash: gofmt") {
			t.Errorf("the replay's call is not in the judged turn:\n%s", judged)
		}
	}
}
