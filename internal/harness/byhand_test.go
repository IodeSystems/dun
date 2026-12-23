package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// A call by hand is the model's call's result, byte for byte; it leaves a
// notice waiting for the model in the queue, and no tool event shows it.
func TestCallByHand_SameResultNotTheModels(t *testing.T) {
	parallel(t)
	var events atomic.Int32
	h, ws := harness(t, func(c *Config) {
		c.OnToolStart = func(ToolStart) { events.Add(1) }
		c.OnToolEnd = func(ToolEnd) { events.Add(1) }
	})
	_ = os.WriteFile(filepath.Join(ws, "p.go"), []byte(outlineGoFile(5)), 0o644)

	var names []string
	for _, d := range h.HandTools() {
		names = append(names, d.Function.Name)
	}
	if strings.Join(names, " ") != "bash read write signal_state" {
		t.Fatalf("hand tools: %v", names)
	}

	args := map[string]any{"path": "p.go", "outline": true}
	b, _ := json.Marshal(args)
	got, failed, err := h.CallByHand(context.Background(), "read", b)
	if err != nil || failed {
		t.Fatalf("by hand: failed=%v err=%v", failed, err)
	}
	if events.Load() != 0 {
		t.Errorf("a call by hand emitted %d tool events", events.Load())
	}
	want := fileCall(t, h, "read", args)
	if got.Text != want {
		t.Errorf("by hand:\n%s\nthe model's:\n%s", got.Text, want)
	}
	if events.Load() == 0 {
		t.Error("the model's call emitted no tool events: the check above proves nothing")
	}

	h.Notify("job 3 finished")
	got, _, _ = h.CallByHand(context.Background(), "read", b)
	if strings.Contains(got.Text, "job 3 finished") {
		t.Errorf("a call by hand took the model's notice:\n%s", got.Text)
	}
	if out := fileCall(t, h, "read", args); !strings.Contains(out, "job 3 finished") {
		t.Errorf("the notice did not reach the model's next result:\n%s", out)
	}

	if _, failed, _ := h.CallByHand(context.Background(), "read", []byte(`{"path":"nope.go"}`)); !failed {
		t.Error("a read of a missing file is not marked failed")
	}
	if _, _, err := h.CallByHand(context.Background(), "file_read", b); err == nil {
		t.Error("dun's inner name file_read ran by hand")
	}
}
