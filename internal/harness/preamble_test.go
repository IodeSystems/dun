package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/planfile"
)

// A hand-written preamble (text between "# Plan:" and the first step) is
// kept: dunctl plan's next write of the file writes it back.
func Test_PlanPreamble(t *testing.T) {
	h, _ := harness(t)
	rel := h.planPath()
	text := planfile.Header + "# Plan: fix it\n\nContext: the cache races.\n\n## 1 [ ] repro\ndone when: the race shows\n"
	if out := fileCall(t, h, "write", map[string]any{"path": rel, "content": text}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("write with a preamble: %s", out)
	}
	if out, msg := ctlCall(t, h, h.control.token, "plan.add", map[string]any{"title": "fix", "done_when": "go test -race passes"}); msg != "" {
		t.Fatalf("add: %q %q", out, msg)
	}
	b, _ := os.ReadFile(h.planPath())
	if !strings.Contains(string(b), "# Plan: fix it\n\nContext: the cache races.\n\n## 1 ") || !strings.Contains(string(b), "## 2 [ ] fix") {
		t.Errorf("preamble not written back:\n%s", b)
	}
}
