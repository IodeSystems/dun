package acpgw

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/std/testwait"
)

// The routing table (docs/sessions.md "Who is told"), on the gateway: a
// change of a step by someone else reaches the session agent that works
// it (woken for an open step, at its next prompt for a done one), its own
// edit does not, and a close of a step another plan needs reaches that
// plan's session through XNeeds.
func TestNotices_SessionAgent(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	id := "fake:" + sid
	ctx := context.Background()
	svc := s.tasks.service(id)
	if _, err := svc.Import(ctx, id, "", "# Plan: notes\n\n## 1 [ ] Name it\ndone when: `true`\n\n## 2 [ ] Ship it\ndone when: `true`\n", false); err != nil {
		t.Fatal(err)
	}
	// By the person, an open step: woken with the diff.
	if err := svc.Plan(id, plansvc.Person).Edit(ctx, func(g *taskgraph.Graph) error { g.Get("1").Details = "use the brand's words"; return nil }); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the person's change", 0, func() bool {
		return logHas(s, sid, `[dun] `+id+` step 1: changed by you\n(- before, + now)`) && logHas(s, sid, `+ use the brand's words`)
	})
	// Its own edit (the file, saved by the agent): not told.
	path := s.tasks.ensureFile(id)
	b, _ := os.ReadFile(path)
	text := strings.Replace(string(b), "## 1 [ ] Name it\n", "## 1 [x] Name it\naccount: named\n", 1)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the close", 0, func() bool {
		d, _ := s.tasks.store.Load(ctx, id)
		n := d.Graph.Get("1")
		return n != nil && n.Status == taskgraph.Done
	})
	if logHas(s, sid, "step 1: closed by") {
		t.Fatal("the agent was told its own close")
	}
	// By the person, a done step: no turn; it rides the next prompt.
	if err := svc.Plan(id, plansvc.Person).Edit(ctx, func(g *taskgraph.Graph) error { g.Get("1").Title = "Name it well"; return nil }); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "kept", 0, func() bool { return s.tasks.notices.Has(id) })
	if s.tasks.notices.Wakes(id) {
		t.Fatal("an edit of a done step needs no action")
	}
	if logHas(s, sid, "Name it well") {
		t.Fatal("an edit of a done step started a turn")
	}
	pid := d.request("session/prompt", prompt(sid, "hello"))
	d.until("the answer", isResponse(pid))
	if !logHas(s, sid, `[dun] `+id+` step 1: changed by you`) || !logHas(s, sid, "+ ## 1 [x] Name it well") {
		t.Fatal("the edit of a done step did not ride the next prompt")
	}
}

// Upward: a close by a session's own agent (its file) of a step another
// plan needs reaches that plan through XNeeds — the control that records
// it, and one notice that wakes its session.
func TestNotices_CloseReachesDependents(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sa := d.newSessionIn(t.TempDir())
	sb := d.newSessionIn(t.TempDir())
	a, b := "fake:"+sa, "fake:"+sb
	ctx := context.Background()
	if _, err := s.tasks.service(a).Import(ctx, a, "", "# Plan: lexer\n\n## 1 [ ] Lex\ndone when: `true`\n", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.tasks.service(b).Import(ctx, b, "", "# Plan: parser\n\n## 1 [ ] Parse\nneeds: "+a+"#1\ndone when: `true`\n", false); err != nil {
		t.Fatal(err)
	}
	path := s.tasks.ensureFile(a)
	raw, _ := os.ReadFile(path)
	text := strings.Replace(string(raw), "## 1 [ ] Lex\n", "## 1 [x] Lex\naccount: the lexer passes\n", 1)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the dependent told", 0, func() bool {
		return logHas(s, sb, `[dun] `+b+` step 1: need met by`) && logHas(s, sb, "the lexer passes")
	})
	testwait.Until(t, "recorded on its step", 0, func() bool {
		d, _ := s.tasks.store.Load(ctx, b)
		n := d.Graph.Get("1")
		return n != nil && len(planfile.XUnmet(n)) == 0
	})
}

// noticeBound is how long a notice test waits for a notice to arrive.
// testwait.Limit (20s) is the tree's default, and these two waits are the
// ones on the delegated-contract path: the notice rides an async
// delivery path, and a box running the whole suite at once can outrun
// 20s before it lands, which reads a passing change as red. The bound is
// only how long the notice may take: a notice the path really drops
// still fails the wait, and the assertion after it still asserts.
const noticeBound = 3 * time.Minute

// Down: a change of a delegated step's contract reaches its task's owner
// as a diff on its task step.
func TestNotices_DelegatedContract(t *testing.T) {
	t.Parallel()
	s, hs := tasksServer(t, 3)
	d := dial(t, hs)
	d.init()
	sid := d.newSessionIn(t.TempDir())
	caller := "fake:" + sid
	ctx := context.Background()
	if _, err := s.tasks.service(caller).Import(ctx, caller, "", "# Plan: site\n\n## 1 [ ] Hero image\ndone when: `true`\n", false); err != nil {
		t.Fatal(err)
	}
	tid, _, err := s.tasks.delegateSpawn(ctx, caller, plansvc.DelegateOpts{Title: "Hero image", DoneWhen: "`true`"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.tasks.service(caller).Plan(caller, "").Edit(ctx, func(g *taskgraph.Graph) error {
		planfile.SetMeta(g.Get("1"), planfile.MetaDelegate, tid)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the owner's session", noticeBound, func() bool { o := s.tasks.owner(tid); return o != nil && o.SID != "" })
	if err := s.tasks.service(caller).Plan(caller, plansvc.Person).Edit(ctx, func(g *taskgraph.Graph) error {
		g.Get("1").DoneWhen = "`test -s hero.png`"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	osid := s.tasks.owner(tid).SID
	testwait.Until(t, "the task's owner told", noticeBound, func() bool {
		return logHas(s, osid, `step 1: contract changed by you`) && logHas(s, osid, "test -s hero.png")
	})
	// A host's note on the step is not its contract.
	if notices := plansvc.Route(&taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "1", Title: "x", Meta: map[string]string{planfile.MetaDelegate: tid}}}},
		&taskgraph.Graph{Nodes: []*taskgraph.Node{{ID: "1", Title: "x", Details: planfile.NotePrefix + "2: done", Meta: map[string]string{planfile.MetaDelegate: tid}}}},
		plansvc.RouteOpts{By: "you", Self: caller}); len(notices) != 1 || notices[0].To != plansvc.ToSession {
		t.Fatalf("a note: %+v", notices)
	}
}
