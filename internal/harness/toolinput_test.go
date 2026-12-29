package harness

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseExecArgs(t *testing.T) {
	parallel(t)
	ok := []struct {
		in, cmd string
		timeout int
		stdin   bool
	}{
		{`{"command":"ls"}`, "ls", -1, false},
		{`{"cmd":"ls","timeout":"90"}`, "ls", 90, false},
		{`{"script":"ls","timeout":12.0,"stdin":"true"}`, "ls", 12, true},
		{`{"command":"ls","timeout":null}`, "ls", -1, false},
	}
	for _, c := range ok {
		a, err := parseExecArgs(c.in)
		if err != nil || a.Command != c.cmd || a.Stdin != c.stdin || (c.timeout < 0) != (a.Timeout == nil) || (a.Timeout != nil && *a.Timeout != c.timeout) {
			t.Errorf("%s: %+v, %v", c.in, a, err)
		}
	}
	for _, in := range []string{`not json`, `[1]`, `{"command":5}`, `{"command":"x","timeout":"soon"}`, `{"command":"x","timeout":{}}`} {
		if _, err := parseExecArgs(in); err == nil || !strings.Contains(err.Error(), `"command": string`) {
			t.Errorf("%s: err %v, want one naming the shape", in, err)
		}
	}
}

func Test_BashDescriptionNoPolling(t *testing.T) {
	parallel(t)
	d := bashDef(nil, 0, false).Function.Description
	if !strings.Contains(d, "do not sleep, poll or re-run") {
		t.Errorf("description: %s", d)
	}
}

func Test_ToolAliases(t *testing.T) {
	parallel(t)
	var mu sync.Mutex
	starts := map[string]ToolStart{}
	h, ws := harness(t, func(c *Config) {
		c.OnToolStart = func(e ToolStart) { mu.Lock(); starts[e.CallID] = e; mu.Unlock() }
	})
	_ = os.WriteFile(filepath.Join(ws, "a.txt"), []byte("hello\n"), 0o644)
	if out := dispatchCall(t, h, "s1", "shell", map[string]any{"cmd": "echo viaalias"}); !strings.Contains(out, "viaalias") {
		t.Errorf("shell: %s", out)
	}
	if out := dispatchCall(t, h, "s2", "cat", map[string]any{"path": "a.txt"}); !strings.Contains(out, "hello") {
		t.Errorf("cat: %s", out)
	}
	if out := dispatchCall(t, h, "s3", "str_replace", map[string]any{"path": "a.txt", "old": "hello", "new": "bye"}); strings.HasPrefix(out, "ERROR") {
		t.Errorf("str_replace: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "a.txt")); string(b) != "bye\n" {
		t.Errorf("file: %q", b)
	}
	// Args that do not fit write: the existing error.
	if out := dispatchCall(t, h, "s4", "edit", map[string]any{"path": "a.txt", "old_str": "x"}); !strings.Contains(out, "no tool") {
		t.Errorf("edit misfit: %s", out)
	}
	mu.Lock()
	defer mu.Unlock()
	if s := starts["s1"]; s.Alias != "shell" {
		t.Errorf("alias not recorded: %+v", s)
	}
	if s := starts["s3"]; s.Alias != "str_replace" || s.Tool != "file_edit" {
		t.Errorf("write alias: %+v", s)
	}
	if clientToolName("shell", nil, "") != "exec" || clientToolName("cat", nil, "") != "file_read" {
		t.Error("clientToolName does not map aliases")
	}
}

func TestEditMissHint(t *testing.T) {
	parallel(t)
	body := "alpha\nbeta\n  gamma\nbeta\n"
	if got := editMissHint("f", "beta", body, 2); !strings.Contains(got, "lines 2, 4") {
		t.Errorf("multi: %s", got)
	}
	got := editMissHint("f", "gamma\ndelta", body, 0)
	if !strings.Contains(got, "3\t  gamma") || !strings.Contains(got, "1 of 2") {
		t.Errorf("near: %s", got)
	}
	if got := editMissHint("f", "zzz", body, 0); !strings.Contains(got, "does not appear") {
		t.Errorf("none: %s", got)
	}
}

// TestPlanEdit_ToleratesWhitespaceDifferences is the spec's proof: a
// plan-file edit whose old-string differs from the file only by internal
// line whitespace applies at the whitespace-matching location; different
// words are rejected with the miss hint; two matching locations are
// rejected.
func TestPlanEdit_ToleratesWhitespaceDifferences(t *testing.T) {
	parallel(t)
	const path = "plan.md"

	// A file line indented with a tab matches an old-string indented with a
	// space: the splice lands at the tab-indented line's location.
	cur := "step 1 [x]\n\tindented line\nstep 2 [ ]\n"
	got, err := replaceOnceWS(cur, " indented line", "    replaced line", path)
	if err != nil {
		t.Fatalf("tab vs space: %v", err)
	}
	if want := "step 1 [x]\n    replaced line\nstep 2 [ ]\n"; got != want {
		t.Errorf("tab vs space: %q", got)
	}

	// Runs of internal spaces in the file match the old-string's single
	// spaces (and vice versa).
	cur = "a  b  c\nother\n"
	got, err = replaceOnceWS(cur, "a b c", "x", path)
	if err != nil {
		t.Fatalf("internal spaces: %v", err)
	}
	if want := "x\nother\n"; got != want {
		t.Errorf("internal spaces: %q", got)
	}
	cur = "a b c\nother\n"
	got, err = replaceOnceWS(cur, "a  b  c", "x", path)
	if err != nil {
		t.Fatalf("internal spaces reversed: %v", err)
	}
	if want := "x\nother\n"; got != want {
		t.Errorf("internal spaces reversed: %q", got)
	}

	// Trailing whitespace in the file is tolerated by an old-string without it.
	cur = "anchor   \nnext\n"
	got, err = replaceOnceWS(cur, "anchor\nnext", "anchor2\nnext", path)
	if err != nil {
		t.Fatalf("trailing spaces: %v", err)
	}
	if want := "anchor2\nnext\n"; got != want {
		t.Errorf("trailing spaces: %q", got)
	}

	// Different words: no match, and the error carries the miss hint.
	if _, err = replaceOnceWS(cur, "totally different words\n", "x", path); err == nil {
		t.Fatal("different words: wanted an error")
	} else if !strings.Contains(err.Error(), "plan.md") {
		t.Errorf("different words: hint names the path: %v", err)
	}

	// Two matching locations: ambiguous, rejected.
	cur = "twice here\ntwice here\n"
	if _, err = replaceOnceWS(cur, "twice here", "once", path); err == nil {
		t.Fatal("ambiguous: wanted an error")
	} else if !strings.Contains(err.Error(), "2 times") {
		t.Errorf("ambiguous: hint names the count: %v", err)
	}
}

// In the chat with the person (i_1mamp6xxjcpt8bdsy8h63n, sim S19: a
// deploy run with timeout 300 kept the chat silent 2.5 minutes), a
// model-set timeout is capped at execGraceChat, and bash says to run long
// work as a job. A step's child, whose spawner waits on its report, and a
// --non-interactive run, where no one waits on the turn, keep execGraceMax.
func Test_BashInTheChatCapsTheForegroundWait(t *testing.T) {
	parallel(t)
	bash := func(h *Harness) string {
		h.rebuild()
		for _, d := range h.Session.Tools {
			if d.Function.Name == toolBash {
				return d.Function.Description
			}
		}
		t.Fatal("no bash")
		return ""
	}
	h, _ := harness(t, func(c *Config) { c.NonInteractive = false })
	if g := h.execGraceMax(); g != execGraceChat || g > time.Minute {
		t.Fatalf("the chat's cap: %s", g)
	}
	if d := bash(h); !strings.Contains(d, "at most 60)") || !strings.Contains(d, "run long work (a deploy, a full test run) as a job from the start (timeout 0)") {
		t.Fatalf("the chat's bash: %s", d)
	}
	kid, _ := harness(t, func(c *Config) {
		c.NonInteractive, c.StepOf, c.NoPlanAdvance = false, "20261228-100000#1", true
		c.SessionFile = filepath.Join(t.TempDir(), "kid.jsonl")
	})
	if g := kid.execGraceMax(); g != execGraceMax {
		t.Fatalf("a step's child's cap: %s", g)
	}
	if d := bash(kid); strings.Contains(d, "The person waits on your turn") || !strings.Contains(d, "at most 300)") {
		t.Fatalf("a step's child's bash: %s", d)
	}
	alone, _ := harness(t, func(c *Config) { c.SessionFile = filepath.Join(t.TempDir(), "alone.jsonl") })
	if g := alone.execGraceMax(); g != execGraceMax {
		t.Fatalf("a --non-interactive run's cap: %s", g)
	}
}
