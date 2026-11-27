package harness

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The tool_result event carries the plan notice added after the call (an
// invalid bash edit put back), as the model got it.
func TestLean_ToolResultHasPlanNotice(t *testing.T) {
	var mu sync.Mutex
	var ends []ToolEnd
	h, ws := leanHarness(t, func(c *Config) {
		c.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends = append(ends, e); mu.Unlock() }
	})
	rel, _ := filepath.Rel(ws, h.leanPlanPath())
	out := fileCall(t, h, "bash", map[string]any{"command": "printf '\\n## 1 [?] bad\\n' >> " + rel})
	if !strings.Contains(out, "so it was put back") {
		t.Fatalf("no notice: %s", out)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 1 || !strings.Contains(ends[0].Result, "so it was put back") {
		t.Errorf("tool_result: %+v", ends)
	}
}
