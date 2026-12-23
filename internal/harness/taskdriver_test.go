package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/workstyle"
)

// tdRunner calls exec in rounds 0..n-1, then replies.
func tdRunner(n int) *midRunner {
	return &midRunner{step: func(i int) (string, *llm.ToolCall) {
		if i < n {
			return "", midExec(i)
		}
		return "Done.", nil
	}}
}

const tdProbeWords = "hand the rest to a probe"

// task-driver: the person's turn past 2 calls gets the probe line once,
// on the round after the third call; the calls all run.
func TestTaskDriverProbeLine(t *testing.T) {
	r := tdRunner(4)
	h := startMidWith(t, r, func(c *Config) { c.Profile = workstyle.TaskDriver })
	askOK(t, h)
	if r.calls() != 5 {
		t.Fatalf("%d requests, want 5: every call runs", r.calls())
	}
	if r.count(2, tdProbeWords) != 0 {
		t.Error("the line came at 2 calls")
	}
	if r.count(3, tdProbeWords) != 1 || r.count(4, tdProbeWords) != 1 {
		t.Errorf("the line: %d in request 3, %d in request 4; want once, kept", r.count(3, tdProbeWords), r.count(4, tdProbeWords))
	}
}

// Vanilla gets no line, however many calls.
func TestTaskDriverVanillaNoLine(t *testing.T) {
	r := tdRunner(4)
	h := startMidWith(t, r, func(c *Config) { c.Profile = workstyle.Vanilla })
	askOK(t, h)
	for i := 0; i < r.calls(); i++ {
		if r.count(i, tdProbeWords) != 0 {
			t.Fatalf("vanilla got the probe line in request %d", i)
		}
	}
}

func TestSkipsQuestions(t *testing.T) {
	parallel(t)
	for _, s := range []string{"just do it", "Go.", "go ahead", "stop asking and fix it", "Just start!", "ok go", "don't ask, do"} {
		if !SkipsQuestions(s) {
			t.Errorf("%q skips the questions", s)
		}
	}
	for _, s := range []string{"go to the docs and read them", "what do you think?", "let's go over the plan", "start by asking me"} {
		if SkipsQuestions(s) {
			t.Errorf("%q does not skip the questions", s)
		}
	}
}

// The ask line: only in task-driver, only after a message that skipped
// the questions, once a message; a new message re-arms it.
func TestTaskDriverAskLine(t *testing.T) {
	testHome(t)
	h := &Harness{cfg: Config{Profile: workstyle.TaskDriver}}
	h.tdPerson("can you look at the failing test?")
	if h.tdAsk() != "" {
		t.Fatal("a line with no skip")
	}
	h.tdPerson("just do it")
	if h.tdAsk() != tdAskLine || h.tdAsk() != "" {
		t.Fatal("want the line once after a skip")
	}
	h.tdPerson("go")
	if h.tdAsk() != tdAskLine {
		t.Fatal("a new skip re-arms it")
	}
	v := &Harness{cfg: Config{Profile: workstyle.Vanilla}}
	v.tdPerson("just do it")
	if v.tdAsk() != "" {
		t.Fatal("vanilla got the line")
	}
	if got := askAnswerShown("yes\n" + tdAskLine); strings.Contains(got, "task-driver") {
		t.Errorf("the person's row shows the model's line: %q", got)
	}
}

// The track line's test: more than n steps, none tracked.
func TestUntrackedPast(t *testing.T) {
	parallel(t)
	g := &taskgraph.Graph{}
	for _, title := range []string{"a", "b", "c"} {
		if _, err := g.Add(taskgraph.Node{Title: title, DoneWhen: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if untrackedPast(g, 3) {
		t.Error("3 steps are not past 3")
	}
	if _, err := g.Add(taskgraph.Node{Title: "d", DoneWhen: "x"}); err != nil {
		t.Fatal(err)
	}
	if !untrackedPast(g, 3) {
		t.Error("4 untracked steps are past 3")
	}
	g.Nodes[0].Meta = map[string]string{"track": "the a part"}
	if untrackedPast(g, 3) {
		t.Error("a tracked step: nothing to offer")
	}
}

// The mode: task-driver's, research at first, switched and kept beside
// the session (a new harness on the file reads it), reported once per
// change; vanilla has none and refuses a switch.
func TestSessionMode(t *testing.T) {
	testHome(t)
	dir := t.TempDir()
	file := dir + "/s.jsonl"
	var said []string
	h := &Harness{cfg: Config{Profile: workstyle.TaskDriver, SessionFile: file, OnMode: func(m string) { said = append(said, m) }}}
	if h.Mode() != "research" {
		t.Fatalf("first mode %q", h.Mode())
	}
	if n, ch, err := h.SetMode("Execute"); err != nil || n != "execute" || !ch {
		t.Fatalf("SetMode: %q %v %v", n, ch, err)
	}
	if _, ch, _ := h.SetMode("execute"); ch {
		t.Error("the same mode is a change")
	}
	if strings.Join(said, ",") != "execute" {
		t.Errorf("reported %v", said)
	}
	if b, _ := os.ReadFile(modeFile(file)); string(b) != "execute" {
		t.Errorf("sidecar %q", b)
	}
	again := &Harness{cfg: Config{Profile: workstyle.TaskDriver, SessionFile: file}}
	if again.Mode() != "execute" {
		t.Errorf("resumed mode %q", again.Mode())
	}
	if _, _, err := h.SetMode("code"); err == nil {
		t.Error("an unknown mode switched")
	}
	v := &Harness{cfg: Config{Profile: workstyle.Vanilla}}
	if v.Mode() != "" {
		t.Errorf("vanilla mode %q", v.Mode())
	}
	if _, _, err := v.SetMode("research"); err == nil || !strings.Contains(err.Error(), "no modes") {
		t.Errorf("vanilla switch: %v", err)
	}
	if out, err := h.modeShow(); err != nil || !strings.Contains(out, "> execute") {
		t.Errorf("modeShow: %q %v", out, err)
	}
}
