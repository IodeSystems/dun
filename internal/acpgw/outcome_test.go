package acpgw

import (
	"context"
	"encoding/json"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// A session started for a subproject carries its subproject's state in
// the host's model (docs/notes/stream-children.md, phase e): active until
// an outcome is told, then what dun_project_status said, done when it is
// done. It is read from projects.json at each read, so a gateway
// restarted on the same home reads the same; a session started for no
// subproject carries none.
func TestASubprojectSessionCarriesItsOutcome(t *testing.T) {
	s, hs, home := projectsServer(t)
	work := filepath.Join(home, "work")
	mkdirs(t, work)
	projectCall(t, hs, "POST", "/projects/mark", map[string]string{"path": work})
	d := dial(t, hs)
	d.init()
	starter := d.newSessionIn(work)
	ctx := context.Background()
	out, _ := s.projectTool(ctx, mcpBinding{agent: "fake", sid: starter}, "dun_subproject", json.RawMessage(`{"prompt":"echo from the ask","slug":"stream"}`))
	m := regexp.MustCompile(`id ([^)]+)\)`).FindStringSubmatch(toolTextOf(out))
	if m == nil {
		t.Fatalf("dun_subproject: %s", toolTextOf(out))
	}
	child := "fake:" + m[1]
	outcome := func(id string) string {
		t.Helper()
		r := modelRow(s, id)
		if r == nil {
			t.Fatalf("no row %s", id)
		}
		return r.Outcome
	}
	if got := outcome(child); got != proto.OutcomeActive {
		t.Fatalf("before any outcome: %q", got)
	}
	if got := outcome("fake:" + starter); got != "" {
		t.Fatalf("the starter, started for none: %q", got)
	}
	path := filepath.Join(work, "stream")
	for _, c := range []struct{ status, reason, want string }{
		{"blocked", "which page?", proto.OutcomeBlocked},
		{"open", "the tests next", proto.OutcomeOpen},
		{"done", "", proto.OutcomeDone},
	} {
		if _, err := s.projects.report(path, c.status, c.reason, "the stream"); err != nil {
			t.Fatal(err)
		}
		if got := outcome(child); got != c.want {
			t.Errorf("after %s: %q", c.status, got)
		}
	}
	// A restart: a new hub on the same home reads the same entries.
	if got := newProjectHub(s.projects.home).outcomes()[child]; got != proto.OutcomeDone {
		t.Errorf("after a restart: %q", got)
	}
}
