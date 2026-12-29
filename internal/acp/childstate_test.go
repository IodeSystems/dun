package acp

import (
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A doing step a child owns says a child works it; a spawned child's
// (owner "child <session id>") names its session in _meta (dun.session),
// so the desk opens that session; an older engine's in-process child
// ("child N", "agent:N") is named by number in the text, with no meta.
// Others have no dun meta.
func TestPlanEntries_ChildOwner(t *testing.T) {
	p := &proto.Plan{Rows: []proto.PlanNode{
		{ID: "1", Title: "build", Status: "doing", Owner: "child 20261229-110000"},
		{ID: "2", Title: "test", Status: "doing", Owner: "child 3"},
		{ID: "3", Title: "docs", Status: "doing", Owner: "agent:4"},
		{ID: "4", Title: "mine", Status: "doing", Owner: "parent"},
		{ID: "5", Title: "todo", Status: "todo"},
	}}
	got := planEntries(p)
	wantText := []string{"build (a child session works it)", "test (child 3)", "docs (child 4)", "mine", "todo"}
	wantMeta := []string{`{"session":"20261229-110000"}`, "", "", "", ""}
	for i := range wantText {
		if got[i].Content != wantText[i] {
			t.Errorf("entry %d: %q, want %q", i, got[i].Content, wantText[i])
		}
		if g := string(got[i].Meta["dun"]); g != wantMeta[i] {
			t.Errorf("entry %d: dun meta %s, want %s", i, g, wantMeta[i])
		}
	}
}
