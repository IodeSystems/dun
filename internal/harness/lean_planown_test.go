package harness

import (
	"os"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/leanplan"
)

// M2: dun's fields survive a model's rewrite that leaves them out, and a
// rewrite that changes them is refused.
func TestLean_DunFieldsKeptFromRewrite(t *testing.T) {
	h := guardPlan(t)
	path := h.leanPlanPath()
	note := leanplan.NotePrefix + "1 (child 1): its work differs from its contract:\n- the API takes a ctx"
	if err := h.leanPlanEdit(func(p *taskgraph.Graph) error {
		p.Get("2").Details = "the body\n\n" + note
		p.Get("2").Result = "/tmp/2.report.md"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cur, _ := os.ReadFile(path)
	if !strings.Contains(string(cur), "result: /tmp/2.report.md") || !strings.Contains(string(cur), "- the API takes a ctx") {
		t.Fatalf("not in the file:\n%s", cur)
	}
	// the model's rewrite drops the note and the result line, and adds to the body.
	text := strings.Replace(string(cur), "\n\n"+note, "", 1)
	text = strings.Replace(text, "result: /tmp/2.report.md\n", "", 1)
	text = strings.Replace(text, "the body", "the body, and more", 1)
	if text == string(cur) {
		t.Fatal("the test's edit did nothing")
	}
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": text}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("rewrite: %s", out)
	}
	n := h.leanPlanNow().Get("2")
	if !strings.Contains(n.Details, note) || !strings.Contains(n.Details, "the body, and more") || n.Result != "/tmp/2.report.md" {
		t.Errorf("step 2 after the rewrite: %q result %q", n.Details, n.Result)
	}
	// the file shows them again.
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "result: /tmp/2.report.md") || !strings.Contains(string(b), "- the API takes a ctx") {
		t.Errorf("the file lacks dun's fields:\n%s", b)
	}
	// a changed result, or a result on a step dun gave none, is refused.
	for name, edit := range map[string][2]string{
		"result":     {"result: /tmp/2.report.md", "result: /tmp/forged.md"},
		"new result": {"done when: ok\nagent: sub\n\n", "done when: ok\nresult: /tmp/x.md\nagent: sub\n\n"},
	} {
		if !strings.Contains(string(b), edit[0]) {
			t.Fatalf("%s: no %q in\n%s", name, edit[0], b)
		}
		out := fileCall(t, h, "write", map[string]any{"path": path, "content": strings.Replace(string(b), edit[0], edit[1], 1)})
		if !strings.Contains(out, "result line is dun's") {
			t.Errorf("%s: %s", name, out)
		}
	}
	// a done step's account: dropped is kept, changed is refused.
	if _, msg := ctlCall(t, h, h.lean.token, "plan.close", map[string]any{"id": "1", "account": "it passed"}); msg != "" {
		t.Fatal(msg)
	}
	b, _ = os.ReadFile(path)
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": strings.Replace(string(b), "account: it passed", "account: it did not", 1)}); !strings.Contains(out, "account of a done step") {
		t.Errorf("changed account: %s", out)
	}
	if out := fileCall(t, h, "write", map[string]any{"path": path, "content": strings.Replace(string(b), "account: it passed\n", "", 1)}); strings.HasPrefix(out, "ERROR") {
		t.Errorf("dropped account: %s", out)
	}
	if a := h.leanPlanNow().Get("1").Account; a != "it passed" {
		t.Errorf("account %q", a)
	}
}
