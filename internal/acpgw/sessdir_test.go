package acpgw

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/testwait"
)

// An edit's permission under the session's own directory is allowed by
// the gateway with no question to the desks; one outside it, or under
// another session's directory, goes to the desks.
func TestSelfAllowed_OwnSessionDirOnly(t *testing.T) {
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	own := plansvc.SessionDir(s.SessionRoot, "fake", sid)
	testwait.Until(t, "the session's directory", 5*time.Second, func() bool {
		s.tasks.ensureFile("fake:" + sid)
		_, err := os.Stat(own)
		return err == nil
	})
	pid := d.request("session/prompt", prompt(sid, "askedit "+filepath.Join(own, plansvc.PlanName)))
	c, seen := d.until("the answer", isMethod("session/update"))
	if chunkText(c) != "agent_message_chunk:answer:allow" {
		t.Fatalf("own dir: %s", c.Params)
	}
	for _, m := range seen {
		if m.Method == methodPermission {
			t.Fatal("the desk was asked about the session's own plan file")
		}
	}
	d.until("the turn's end", isResponse(pid))

	other := plansvc.SessionDir(s.SessionRoot, "fake", "someone-else")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	d.request("session/prompt", prompt(sid, "askedit "+filepath.Join(other, plansvc.PlanName)))
	q, _ := d.until("the question", isMethod(methodPermission))
	d.respond(q.ID, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": "no"}})
	if c, _ := d.until("the answer", isMethod("session/update")); chunkText(c) != "agent_message_chunk:answer:no" {
		t.Fatalf("another's dir: %s", c.Params)
	}
	// A symlink out of its own directory is not its own.
	link := filepath.Join(own, "out")
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	if plansvc.InSessionDir(own, filepath.Join(link, plansvc.PlanName)) {
		t.Fatal("a symlink out counted as its own")
	}
}
