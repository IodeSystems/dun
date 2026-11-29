package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/leanplan"
)

// The plan check warns (never refuses) at plan add, a plan file write and
// an import, once per unchanged step.
func TestLean_PlanCheckWarns(t *testing.T) {
	h, _ := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	tok := h.lean.token
	out, msg := ctlCall(t, h, tok, "plan.add", map[string]any{"title": "a", "done_when": "go test ./parser passes"})
	if msg != "" || !strings.Contains(out, "Plan check") || !strings.Contains(out, "write `go test ./parser` in backticks") {
		t.Errorf("add: %q %q", out, msg)
	}
	// a backticked command is quiet
	if out, _ := ctlCall(t, h, tok, "plan.add", map[string]any{"title": "b", "done_when": "`go test ./x` passes"}); strings.Contains(out, "Plan check") {
		t.Errorf("good check warned: %q", out)
	}
	// the same unchanged step is not warned about again; a changed one is
	path := h.leanPlanPath()
	b, _ := os.ReadFile(path)
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": string(b)}); strings.Contains(out, "Plan check") {
		t.Errorf("repeat warned: %s", out)
	}
	text := strings.Replace(string(b), "go test ./parser passes", "it works", 1)
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": text}); !strings.Contains(out, "vague") {
		t.Errorf("write: %s", out)
	}
}

func TestLean_PlanCheckImport(t *testing.T) {
	h, _ := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	out, err := h.LeanPlanImport("# Plan: g\n\n## 1 [ ] a\ndone when: `test -f out.txt`\n", "", false)
	if err != nil || !strings.Contains(out, "tests only that something exists") {
		t.Errorf("%q %v", out, err)
	}
}

func TestLean_PlanAddFilesRisks(t *testing.T) {
	h, _ := leanHarness(t, func(c *Config) { c.NoPlanAdvance = true })
	if _, msg := ctlCall(t, h, h.lean.token, "plan.add", map[string]any{"title": "a", "done_when": "`go test`", "files": []string{"a.go", " pkg/"}, "risks": "slow  build"}); msg != "" {
		t.Fatal(msg)
	}
	n := h.leanPlanNow().Get("1")
	if f := leanplan.Files(n); len(f) != 2 || f[1] != "pkg/" || leanplan.Risks(n) != "slow build" {
		t.Errorf("%v %q", f, leanplan.Risks(n))
	}
	if b, _ := os.ReadFile(h.leanPlanPath()); !strings.Contains(string(b), "files: a.go, pkg/") || !strings.Contains(string(b), "risks: slow build") {
		t.Errorf("file:\n%s", b)
	}
}
