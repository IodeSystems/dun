package plansvc_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/structdoc"
)

var _ structdoc.Validator = (*plansvc.DocValidator)(nil)

func TestSidecarOf(t *testing.T) {
	if got := plansvc.SidecarOf("/h/s1.plan/plan.md"); got != "/h/s1.plan.json" {
		t.Errorf("got %q", got)
	}
	if got := plansvc.SidecarOf("/w/plan.md"); got != "" {
		t.Errorf("not a session's plan: %q", got)
	}
	dir := t.TempDir()
	if err := plansvc.WriteStorePointer(dir, "/h/s2.plan.json"); err != nil {
		t.Fatal(err)
	}
	if got := plansvc.SidecarOf(filepath.Join(dir, "plan.md")); got != "/h/s2.plan.json" {
		t.Errorf("a session directory's: %q", got)
	}
}

// The plan file, edited through the structure server's Docs with the real
// validator: a move the verbs would refuse, and a broken step, are refused
// with the file unchanged; a good edit lands.
func TestDocValidator_PlanFile(t *testing.T) {
	home := t.TempDir()
	g := &taskgraph.Graph{Goal: "g"}
	for _, s := range []struct{ title, need string }{{"one", ""}, {"two", "1"}} {
		var needs []string
		if s.need != "" {
			needs = []string{s.need}
		}
		if _, err := planfile.Add(g, s.title, "low", needs, "it works", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	planPath := filepath.Join(home, "s1.plan", "plan.md")
	if err := os.MkdirAll(filepath.Dir(planPath), 0o755); err != nil {
		t.Fatal(err)
	}
	text := planfile.Markdown(g)
	if err := os.WriteFile(planPath, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := plansvc.WriteFile(plansvc.SidecarOf(planPath), plansvc.Data{Graph: *g}); err != nil {
		t.Fatal(err)
	}

	docs, err := structdoc.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, err := docs.Allow("$DUN_PLAN", planPath)
	if err != nil {
		t.Fatal(err)
	}
	docs.Register(func(p string) bool { return p == real }, &plansvc.DocValidator{Sidecar: plansvc.SidecarOf(planPath)})

	for _, tc := range []struct{ old, new, want string }{
		{"## 2 [ ] two", "## 2 [>] two", "step 2 cannot start: needs 1 (todo)"},
		{"## 2 [ ] two", "## 2 [x] two", "step 2 is done and needs an account"},
	} {
		_, err := docs.Edit(structdoc.EditArgs{Address: "$DUN_PLAN", Edit: structdoc.Edit{OldText: tc.old, NewText: tc.new}})
		if err == nil || !strings.Contains(err.Error(), "refused by $DUN_PLAN's validator") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.new, err, tc.want)
		}
		if b, _ := os.ReadFile(planPath); string(b) != text {
			t.Errorf("%s: the plan changed:\n%s", tc.new, b)
		}
	}
	if _, err := docs.Edit(structdoc.EditArgs{Address: "$DUN_PLAN", Edit: structdoc.Edit{OldText: "## 1 [ ] one", NewText: "## 1 [>] one"}}); err != nil {
		t.Fatalf("starting step 1: %v", err)
	}
	if b, _ := os.ReadFile(planPath); !strings.Contains(string(b), "## 1 [>] one") {
		t.Errorf("the plan:\n%s", b)
	}
}

// With no store, the old text's plan stands for it.
func TestDocValidator_NoSidecar(t *testing.T) {
	g := &taskgraph.Graph{Goal: "g"}
	for _, title := range []string{"one", "two"} {
		var needs []string
		if title == "two" {
			needs = []string{"1"}
		}
		if _, err := planfile.Add(g, title, "low", needs, "it works", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	old := planfile.Markdown(g)
	v := &plansvc.DocValidator{}
	if probs := v.Validate("plan.md", []byte(old), []byte(strings.Replace(old, "## 2 [ ] two", "## 2 [>] two", 1))); len(probs) == 0 {
		t.Error("started a step whose need is open")
	}
	if probs := v.Validate("plan.md", []byte(old), []byte(strings.Replace(old, "## 1 [ ] one", "## 1 [>] one", 1))); len(probs) != 0 {
		t.Errorf("a good start: %v", probs)
	}
}

// The root rule on an edit: the plan's root step closes on the person's
// approval of an account alone (RootRule), a deeper step's does not, and
// with no Guard set nothing is refused.
func TestDocValidator_Guard(t *testing.T) {
	g := &taskgraph.Graph{Goal: "g"}
	if _, err := planfile.Add(g, "one", "low", nil, "it works", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := planfile.Add(g, "two", "low", nil, "it works", "", ""); err != nil {
		t.Fatal(err)
	}
	old := planfile.Markdown(g)
	closeRoot := strings.Replace(old, "## 1 [ ] one", "## 1 [x] one\naccount: it is done", 1)
	closeTwo := strings.Replace(old, "## 2 [ ] two", "## 2 [x] two\naccount: it is done", 1)
	for _, tc := range []struct {
		name, next string
		guard      bool
		want       string
	}{
		{"root closes", closeRoot, true, "stays open"},
		{"root closes, no guard", closeRoot, false, ""},
		{"a deeper step closes", closeTwo, true, ""},
	} {
		v := &plansvc.DocValidator{Guard: plansvc.Guard(func(string) string { return "1" })}
		if !tc.guard {
			v.Guard = nil
		}
		probs := v.Validate("plan.md", []byte(old), []byte(tc.next))
		got := ""
		if len(probs) > 0 {
			got = probs[0].Msg
		}
		if (got != "") != (tc.want != "") {
			t.Errorf("%s: %v, want %q", tc.name, probs, tc.want)
			continue
		}
		if tc.want != "" && !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q, want it to say %q", tc.name, got, tc.want)
		}
	}
}

// The structure server's refusal is the watcher's: dun's own fields (a
// done step's account, an answer only the person writes) and the ask
// fields, the rules that were the engine's file guard.
func TestDocValidator_SameRatchet(t *testing.T) {
	g := &taskgraph.Graph{Goal: "g"}
	if _, err := planfile.Add(g, "one", "low", nil, "it works", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := planfile.Add(g, "two", "low", nil, "it works", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := planfile.SetStatus(g, "1", taskgraph.Done, "it passed"); err != nil {
		t.Fatal(err)
	}
	old := planfile.Markdown(g)
	v := &plansvc.DocValidator{}
	for name, tc := range map[string][2]string{
		"account":   {"account: it passed", "account: it did not"},
		"answer":    {"## 2 [ ] two\n", "## 2 [ ] two\nAnswer from you (step 2): yes\n"},
		"bare ask":  {"## 2 [ ] two\n", "## 2 [!] two\nreason: which?\nblocked by: you\n"},
		"recommend": {"## 2 [ ] two\n", "## 2 [!] two\nreason: which?\nblocked by: you\nask: which?\nrecommend: a\n"},
	} {
		if !strings.Contains(old, tc[0]) {
			t.Fatalf("%s: no %q in\n%s", name, tc[0], old)
		}
		next := strings.Replace(old, tc[0], tc[1], 1)
		vp := v.Validate("plan.md", []byte(old), []byte(next))
		cp := plansvc.CheckEdit([]byte(old), []byte(next))
		if len(vp) == 0 || len(vp) != len(cp) || vp[0].Msg != cp[0].Msg {
			t.Errorf("%s: validator %v, CheckEdit %v", name, vp, cp)
		}
	}
}
