package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// subjectLink is dund's subject map as a spawner sees it: one open child
// per key, Find answers with it or none, a spawn with an open key finds
// it; EndSubject closes it. Sends are proposeLink's fakePeers'.
type subjLink struct {
	*proposeLink
	mu     sync.Mutex
	spawns []PlanSpawnRequest
	open   map[string]string // key -> child id
	ends   []string          // key|text
	edits  []string          // kind|params
}

func (l *subjLink) SpawnOwner(_ context.Context, req PlanSpawnRequest) (PlanSpawned, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if id := l.open[req.Subject]; id != "" {
		return PlanSpawned{ID: id, Name: "chat:" + id, Found: true}, nil
	}
	if req.Find {
		return PlanSpawned{}, nil
	}
	l.spawns = append(l.spawns, req)
	id := fmt.Sprintf("kid%d", len(l.spawns))
	if l.open == nil {
		l.open = map[string]string{}
	}
	l.open[req.Subject] = id
	return PlanSpawned{ID: id, Name: "chat:" + id}, nil
}

func (l *subjLink) ReportOwner(context.Context, string) (string, error) { return "you", nil }

func (l *subjLink) EndSubject(_ context.Context, key, text string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.open, key)
	l.ends = append(l.ends, key+"|"+text)
	return nil
}

func (l *subjLink) EditSubject(_ context.Context, kind string, params json.RawMessage) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.edits = append(l.edits, kind+"|"+string(params))
	return "edited", nil
}

func (l *subjLink) got() ([]PlanSpawnRequest, []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]PlanSpawnRequest(nil), l.spawns...), append([]string(nil), l.ends...)
}

func subjHarness(t *testing.T, opts ...func(*Config)) (*Harness, string, *subjLink) {
	t.Helper()
	pl := &proposeLink{}
	ph, _ := proposeHarness(t) // its ask store
	pl.asks = ph.cfg.Peers.(*proposeLink).asks
	link := &subjLink{proposeLink: pl}
	h, ws := harness(t, append([]func(*Config){func(c *Config) { c.Peers = link; c.NoPlanAdvance = true; c.Outbox = true }}, opts...)...)
	return h, ws, link
}

// An artifact chat is the one spawn request: its subject the file's
// absolute path, its brief binding it to the file and carrying the
// message. A second chat with the file is the first, told the message.
func TestSubject_ArtifactChatSpawnsBySubject(t *testing.T) {
	parallel(t)
	h, ws, link := subjHarness(t)
	if err := os.WriteFile(filepath.Join(ws, "doc.md"), []byte("# Doc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	chat, err := h.StartArtifactChat("doc.md", "what is it?")
	if err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(ws, "doc.md")
	spawns, _ := link.got()
	if len(spawns) != 1 || spawns[0].Subject != proto.ArtifactSubject+abs || !strings.HasPrefix(spawns[0].Brief, ArtifactBriefPrefix+abs) ||
		!strings.HasSuffix(spawns[0].Brief, "what is it?") || spawns[0].Say != "" {
		t.Fatalf("spawns: %+v", spawns)
	}
	if chat.Session != "kid1" || chat.Parent != h.SessionID() || chat.Found {
		t.Fatalf("chat: %+v", chat)
	}
	again, err := h.StartArtifactChat("doc.md", "and now?")
	if err != nil || again.Session != "kid1" || !again.Found {
		t.Fatalf("again: %+v %v", again, err)
	}
	if spawns, _ := link.got(); len(spawns) != 1 {
		t.Fatalf("a second spawn: %+v", spawns)
	}
}

// A discussion is a spawned session: the item's brief, the step its
// subject, the person's say its first message (Said), the workspace's
// rules on. A lookup finds it, starts none. The person's answer ends it
// with the end message; its report comes from dund, not from here.
func TestSubject_DiscussionSpawnsAndEnds(t *testing.T) {
	parallel(t)
	h, _, link := subjHarness(t)
	p := proposeOne(t, h, "mark PR 12 ready for review")
	if r, err := h.Discuss("1", p.ID, false, ""); err != nil || r.Session != "" {
		t.Fatalf("a lookup with none: %+v %v", r, err)
	}
	r, err := h.Discuss("1", p.ID, true, "why now?")
	if err != nil || r.Session != "kid1" || !r.Started || !r.Said {
		t.Fatalf("discuss: %+v %v", r, err)
	}
	spawns, _ := link.got()
	if len(spawns) != 1 || spawns[0].Subject != "1" || spawns[0].Say != "why now?" || spawns[0].Rules != "workspace" ||
		!strings.Contains(spawns[0].Brief, "mark PR 12 ready for review") {
		t.Fatalf("spawn: %+v", spawns)
	}
	if look, _ := h.Discuss("1", "", false, ""); look.Session != "kid1" || look.Started {
		t.Fatalf("the reopen's lookup: %+v", look)
	}
	if _, err := h.PlanAnswered(proto.PlanAnswerCtl{Step: "1", Line: "approved by the person", Closes: "done"}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "its end", 0, func() bool { _, ends := link.got(); return len(ends) == 1 })
	if _, ends := link.got(); !strings.HasPrefix(ends[0], "1|[dun] The person ") {
		t.Fatalf("end: %q", ends)
	}
}

// A discussion's revise goes to its spawner by dund (subject_edit): the
// discussion's own engine has no step of its spawner's plan.
func TestSubject_DiscussionReviseGoesToItsSpawner(t *testing.T) {
	parallel(t)
	h, _, link := subjHarness(t, func(c *Config) { c.Subject = "s0#1" })
	if k := h.discussKey(); k != "1" {
		t.Fatalf("key %q", k)
	}
	out, msg := ctlCall(t, h, h.control.token, "revise", map[string]any{"id": "1", "use": "the new text", "why": "asked"})
	if msg != "" || !strings.Contains(out, "edited") {
		t.Fatalf("revise: %q %q", out, msg)
	}
	link.mu.Lock()
	defer link.mu.Unlock()
	if len(link.edits) != 1 || !strings.HasPrefix(link.edits[0], "revise|") || !strings.Contains(link.edits[0], "the new text") {
		t.Fatalf("edits: %q", link.edits)
	}
}

// A closed ask has its own discussion (docs/asks.md "Closed asks"):
// Discuss on an answered proposal spawns one child keyed closed:<step>,
// briefed with the answer and what happened after; a second Discuss finds
// it. It changes nothing: a revise is refused, naming dunctl msg to its
// parent, and nothing goes to the spawner's step.
func TestSubject_ClosedAskDiscussion(t *testing.T) {
	parallel(t)
	h, _, link := subjHarness(t)
	p := proposeOne(t, h, "push the branch to update PR 7")
	if _, err := h.PlanAnswered(proto.PlanAnswerCtl{Step: "1", Line: "you approved proposal " + p.ID + " (push the branch to update PR 7)", Closes: "done"}); err != nil {
		t.Fatal(err)
	}
	if r, err := h.Discuss("1", p.ID, false, ""); err != nil || r.Session != "" {
		t.Fatalf("a lookup with none: %+v %v", r, err)
	}
	r, err := h.Discuss("1", p.ID, true, "the push failed, what now?")
	if err != nil || r.Session == "" || !r.Started {
		t.Fatalf("discuss: %+v %v", r, err)
	}
	spawns, _ := link.got()
	b := spawns[len(spawns)-1].Brief
	if s := spawns[len(spawns)-1]; s.Subject != "closed:1" || s.Say != "the push failed, what now?" {
		t.Fatalf("spawn: %+v", s)
	}
	for _, w := range []string{"Discuss one closed item", "(id " + p.ID + ")", "What happened after: the step is done", "you approved proposal " + p.ID,
		"dunctl msg " + sessionAddress(h.SessionID()) + ` "step 1: <what, and why>"`, "start with the answer they gave and what happened after"} {
		if !strings.Contains(b, w) {
			t.Fatalf("no %q in the brief:\n%s", w, b)
		}
	}
	again, err := h.Discuss("1", p.ID, true, "")
	if err != nil || again.Session != r.Session || again.Started {
		t.Fatalf("a second Discuss finds the first: %+v %v", again, err)
	}
	if n, _ := link.got(); len(n) != len(spawns) {
		t.Fatalf("a second spawn: %+v", n)
	}

	kid, _, kl := subjHarness(t, func(c *Config) { c.Subject = "s0#closed:1" })
	_, msg := ctlCall(t, kid, kid.control.token, "revise", map[string]any{"id": "1", "use": "push with --force", "why": "asked"})
	if !strings.Contains(msg, `dunctl msg s0 "step 1: <what, and why>"`) {
		t.Fatalf("a closed discussion's revise: %q", msg)
	}
	kl.mu.Lock()
	defer kl.mu.Unlock()
	if len(kl.edits) != 0 {
		t.Fatalf("a closed discussion changed its parent's step: %q", kl.edits)
	}
}
