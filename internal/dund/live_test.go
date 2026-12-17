package dund

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
	"github.com/iodesystems/dun/proto"
)

func hasReceived(sp *fakeSpawner, prefix, text string) bool {
	for _, r := range sp.received() {
		if strings.HasPrefix(r, prefix) && strings.Contains(r, text) {
			return true
		}
	}
	return false
}

// dund's sessions' watches and artifacts: the plan from the session's
// sidecar and its notes, the commands in its workspace, the files in its
// session directory. A watch's change wakes the session with on change (a
// service notice); an inline command's edit goes to the engine as the
// control plan-field; a raw edit is told; another principal's session is
// no one's to see.
func TestLive_DundHost(t *testing.T) {
	t.Setenv(plansvc.EnvSessionRoot, t.TempDir()) // the session directories, this test's
	svc, sp, from := planSvc(t)
	ws := from.workspace
	if err := os.WriteFile(filepath.Join(ws, "state.txt"), []byte("red\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	text := "# Plan: ship\n\n## 1 [ ] wait for green\nwatch: cat state.txt · every: 1h\non change: close it when green\nartifact: notes.md\ndone when: `true`\n"
	g, _, probs := planfile.ParsePreamble(text)
	if len(probs) > 0 {
		t.Fatal(planfile.Problems(probs))
	}
	writeSidecar(t, ws, from.id, g)
	f := harness.SessionFile(ws, from.id)
	if err := os.MkdirAll(strings.TrimSuffix(f, ".jsonl")+".plan", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(strings.TrimSuffix(f, ".jsonl")+".plan", "preamble.md"), []byte("artifact: status.txt · render: cat state.txt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := plansvc.DunSessionDir("", from.id)
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
	op := func(q proto.PlanLive) proto.PlanLived {
		t.Helper()
		q.Session = from.id
		r, err := svc.PlanLive(alice, q)
		if err != nil {
			t.Fatalf("%s: %v", q.Op, err)
		}
		return r
	}
	var list struct{ Items []plansvc.LiveItem }
	if err := json.Unmarshal(op(proto.PlanLive{Op: proto.LiveList}).JSON, &list); err != nil || len(list.Items) != 4 {
		t.Fatalf("items %+v %v", list.Items, err)
	}
	if !testwait.Within(5*time.Second, func() bool { return read("status.txt") == "red\n" }) {
		r := op(proto.PlanLive{Op: proto.LiveRuns, Key: "status.txt"})
		t.Fatalf("status.txt not rendered: %q; runs %s; items %+v", read("status.txt"), r.JSON, list.Items)
	}
	testwait.Until(t, "plan.mmd", 5*time.Second, func() bool { return strings.Contains(read("plan.mmd"), "wait for green") })
	testwait.Until(t, "the watch's baseline", 5*time.Second, func() bool {
		var it plansvc.LiveItem
		_ = json.Unmarshal(op(proto.PlanLive{Op: proto.LiveItem, Key: "step-1"}).JSON, &it)
		return it.Checked != "" && !it.Running
	})
	if err := os.WriteFile(filepath.Join(ws, "state.txt"), []byte("green\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	op(proto.PlanLive{Op: proto.LivePoke, Key: "step-1"})
	testwait.Until(t, "the session woken", 10*time.Second, func() bool {
		return hasReceived(sp, "waking notice "+from.id, "watch changed") && hasReceived(sp, "waking notice "+from.id, "close it when green")
	})
	op(proto.PlanLive{Op: proto.LiveEditScript, Key: "step-1", Text: "cat state.txt | wc -c"})
	testwait.Until(t, "the control to the engine", 5*time.Second, func() bool {
		return hasReceived(sp, "control "+from.id+": plan-field", `"value":"cat state.txt | wc -c"`)
	})
	op(proto.PlanLive{Op: proto.LiveRaw, Key: "notes.md", Text: "mine\n"})
	if read("notes.md") != "mine\n" {
		t.Fatalf("notes.md: %q", read("notes.md"))
	}
	testwait.Until(t, "the raw edit told", 5*time.Second, func() bool { return hasReceived(sp, "", "artifact notes.md edited by you") })
	if r := op(proto.PlanLive{Op: proto.LiveFile, Key: "plan.mmd"}); !strings.HasPrefix(string(r.Data), "flowchart TD") {
		t.Fatalf("plan.mmd: %q", r.Data)
	}
	if _, err := svc.PlanLive(bob, proto.PlanLive{Op: proto.LiveList, Session: from.id}); err == nil {
		t.Fatal("another principal's session")
	}
}
