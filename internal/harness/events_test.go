package harness

import (
	"strings"
	"sync"
	"testing"
)

// The tool_result event carries the plan notice added after the call (an
// invalid bash edit put back), as the model got it.
func Test_ToolResultHasPlanNotice(t *testing.T) {
	parallel(t)
	var mu sync.Mutex
	var ends []ToolEnd
	h, _ := harness(t, func(c *Config) {
		c.OnToolEnd = func(e ToolEnd) { mu.Lock(); ends = append(ends, e); mu.Unlock() }
	})
	rel := h.planPath()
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
