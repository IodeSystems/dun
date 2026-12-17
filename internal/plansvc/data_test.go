package plansvc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

// The store is dun's (agentkit ships none): a failed save undoes the change
// and the tool says so.
func TestMem_FailedSaveUndoes(t *testing.T) {
	fail := false
	st := &Mem{Save: func(taskgraph.Graph) error {
		if fail {
			return errors.New("disk full")
		}
		return nil
	}}
	handle := taskgraph.New(st, "").Dispatch
	handle(context.Background(), "plan_add", `{"title":"a","done_when":"x"}`)
	fail = true
	if out := handle(context.Background(), "plan_add", `{"title":"b","done_when":"x"}`); !strings.Contains(out, "disk full") {
		t.Errorf("save failure: %s", out)
	}
	if g, _ := st.View(context.Background()); len(g.Nodes) != 1 {
		t.Errorf("nodes after a failed save: %d", len(g.Nodes))
	}
	if st.Rev() != 1 {
		t.Errorf("rev: %d", st.Rev())
	}
}
