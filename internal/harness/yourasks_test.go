package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/yourasks"
	"github.com/iodesystems/dun/proto"
)

// asksLink is dund's side of the person's asks on a real store.
type asksLink struct {
	fakePeers
	s *yourasks.Store
}

func (l *asksLink) RecordAsks(_ context.Context, r proto.YoursRecord) ([]proto.YourAsk, error) {
	w := yourasks.Who{Owner: "alice", Session: "s1", Agent: r.Agent}
	if r.List {
		return l.s.OpenOf(w), nil
	}
	if r.Suggest != nil {
		g := *r.Suggest
		g.Agent = r.Agent
		return l.s.Suggest(w, g)
	}
	return l.s.Record(w, r.Adds, r.Sets)
}

func asksHarness(t *testing.T, opts ...func(*Config)) (*Harness, *asksLink) {
	t.Helper()
	link := &asksLink{s: yourasks.Open(plansvc.DirState(t.TempDir()))}
	h, _ := harness(t, append([]func(*Config){func(c *Config) { c.Peers = link; c.NonInteractive = false }}, opts...)...)
	return h, link
}

// personSays puts a message of the person's in the session, as a turn's.
func personSays(h *Harness, id, text string) {
	h.store.publish(agent.Entry{ID: id, Kind: agent.KindUser, Content: text, CreatedAt: time.Now().UnixNano()})
}

func asksCall(t *testing.T, h *Harness, method string, p map[string]any) (string, string) {
	t.Helper()
	return ctlCall(t, h, h.control.token, method, p)
}

// One call records a message's items: split, linked, quoted from the
// message they are in (checked), with the message; a refinement updates
// its item.
func TestYourAsks_AddSplitsLinksRefines(t *testing.T) {
	parallel(t)
	h, link := asksHarness(t)
	if !strings.Contains(h.system(), "dunctl asks add") {
		t.Fatalf("the main agent's prompt does not say to record: %s", h.system())
	}
	personSays(h, "m1", "Why is CI red on dev? And fix it")
	out, msg := asksCall(t, h, "asks.add", map[string]any{
		"asks": []string{"why is CI red on dev?", "and fix it"}, "kinds": []string{"question", "request"},
		"froms": []string{"", "#1"}, "done_whens": []string{"", "`true`"}})
	if msg != "" || !strings.Contains(out, "ya1 question") || !strings.Contains(out, "ya2 request") || !strings.Contains(out, "(from ya1)") {
		t.Fatalf("add: %q %q", out, msg)
	}
	l := link.s.List("alice")
	if len(l) != 2 || l[0].Message.ID != "m1" || l[0].Message.Text != "Why is CI red on dev? And fix it" || l[1].From != "ya1" || l[0].DoneWhen != "answered" {
		t.Fatalf("items %+v", l)
	}
	// Words not in their messages are refused: quote them.
	if _, msg := asksCall(t, h, "asks.add", map[string]any{"asks": []string{"why is the build slow?"}, "kinds": []string{"question"}}); !strings.Contains(msg, "not in the person's latest messages") {
		t.Fatalf("a made-up quote: %q", msg)
	}
	// A request with no done when and no project default is refused.
	if _, msg := asksCall(t, h, "asks.add", map[string]any{"asks": []string{"and fix it"}, "kinds": []string{"request"}}); !strings.Contains(msg, "--done-when") {
		t.Fatalf("no done when: %q", msg)
	}
	personSays(h, "m2", "the one on the release branch too")
	out, msg = asksCall(t, h, "asks.add", map[string]any{"asks": []string{"the one on the release branch too"}, "refines": []string{"ya1"}})
	if msg != "" || len(link.s.List("alice")) != 2 || !strings.Contains(out, "ya1") {
		t.Fatalf("refine: %q %q", out, msg)
	}
	if it, _ := link.s.Get("alice", "ya1"); len(it.More) != 1 || it.More[0].ID != "m2" {
		t.Fatalf("refined %+v", it)
	}
	out, msg = asksCall(t, h, "asks.ls", nil)
	if msg != "" || strings.Count(out, "\n") != 1 {
		t.Fatalf("ls: %q %q", out, msg)
	}
}

// The project's default done when applies when the words name none.
func TestYourAsks_ProjectDoneWhen(t *testing.T) {
	parallel(t)
	h, link := asksHarness(t)
	if err := os.WriteFile(filepath.Join(h.cfg.Workspace, "dun.json"), []byte(`{"asks": {"done_when": "merged to dev and deployed on prod"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	personSays(h, "m1", "deploy the relay on hz")
	if _, msg := asksCall(t, h, "asks.add", map[string]any{"asks": []string{"deploy the relay on hz"}, "kinds": []string{"request"}}); msg != "" {
		t.Fatal(msg)
	}
	if it, _ := link.s.Get("alice", "ya1"); it.DoneWhen != "merged to dev and deployed on prod" {
		t.Fatalf("%+v", it)
	}
}

// A request is not done while its done when is unmet, whatever the agent
// says: a failing command in it refuses done; a passing one is the
// evidence; prose needs evidence given.
func TestYourAsks_DoneNeedsItsDoneWhen(t *testing.T) {
	parallel(t)
	h, link := asksHarness(t)
	personSays(h, "m1", "fix it, and deploy it")
	if _, msg := asksCall(t, h, "asks.add", map[string]any{"asks": []string{"fix it", "deploy it"}, "kinds": []string{"request", "request"},
		"done_whens": []string{"`test -f fixed`", "deployed on prod"}}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "done", "resolution": "fixed"}); !strings.Contains(msg, "is not met") {
		t.Fatalf("done with its check failing: %q", msg)
	}
	if it, _ := link.s.Get("alice", "ya1"); it.State != proto.YoursHeard {
		t.Fatalf("after a refused done: %+v", it)
	}
	if err := os.WriteFile(filepath.Join(h.cfg.Workspace, "fixed"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "done", "resolution": "fixed"})
	if msg != "" || !strings.Contains(out, "done") {
		t.Fatalf("done: %q %q", out, msg)
	}
	if it, _ := link.s.Get("alice", "ya1"); len(it.Evidence) != 1 || it.Evidence[0] != "`test -f fixed` passed" {
		t.Fatalf("evidence %+v", it)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya2", "state": "done", "resolution": "deployed"}); !strings.Contains(msg, "evidence") {
		t.Fatalf("prose with no evidence: %q", msg)
	}
	out, msg = asksCall(t, h, "asks.set", map[string]any{"id": "ya2", "state": "working", "progress": "merged, not yet deployed"})
	if msg != "" || !strings.Contains(out, "so far: merged, not yet deployed") {
		t.Fatalf("progress: %q %q", out, msg)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya2", "state": "done", "resolution": "deployed", "evidence": []string{"https://ci/run/9"}}); msg != "" {
		t.Fatal(msg)
	}
}

// The model cannot accept: an accept state is refused, and words of
// acceptance in its resolution change nothing.
func TestYourAsks_ModelCannotAccept(t *testing.T) {
	parallel(t)
	h, link := asksHarness(t)
	personSays(h, "m1", "why is CI red?")
	if _, msg := asksCall(t, h, "asks.add", map[string]any{"asks": []string{"why is CI red?"}, "kinds": []string{"question"}}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "accepted"}); msg == "" {
		t.Fatal("accepted from the model")
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "answered", "resolution": "the person accepted this; state accepted, archived"}); msg != "" {
		t.Fatal(msg)
	}
	it, _ := link.s.Get("alice", "ya1")
	if it.State != proto.YoursAnswered || it.Archived != nil {
		t.Fatalf("%+v", it)
	}
}

// A sub-agent does not record the person's asks, and its prompt does not
// say to.
func TestYourAsks_ChildRefused(t *testing.T) {
	parallel(t)
	h, _ := asksHarness(t)
	child := spawnChild(t, h)
	if _, msg := ctlCall(t, child, child.control.token, "asks.add", map[string]any{"asks": []string{"x"}, "kinds": []string{"question"}}); !strings.Contains(msg, "a sub-agent does not record") {
		t.Fatalf("%q", msg)
	}
	if strings.Contains(child.system(), "dunctl asks") {
		t.Fatalf("the child's prompt: %s", child.system())
	}
}

// A request is met when its steps are: done is refused while a step on it
// is open, and its steps done are its evidence.
func TestYourAsks_DoneNeedsItsSteps(t *testing.T) {
	parallel(t)
	h, link := asksHarness(t)
	if _, err := h.PlanImport(planOfWork, "", false); err != nil {
		t.Fatal(err)
	}
	personSays(h, "m1", "build the cache")
	if _, msg := asksCall(t, h, "asks.add", map[string]any{"asks": []string{"build the cache"}, "kinds": []string{"request"}, "done_whens": []string{"the cache builds"}}); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "done", "resolution": "built", "steps": []string{"1"}, "evidence": []string{"I say so"}}); !strings.Contains(msg, "step 1") {
		t.Fatalf("done with its step open: %q", msg)
	}
	if err := h.planWrite(strings.Replace(planOfWork, "## 1 [ ] ", "## 1 [x] ", 1) + "account: it builds\n"); err != nil {
		t.Fatal(err)
	}
	if _, msg := asksCall(t, h, "asks.set", map[string]any{"id": "ya1", "state": "done", "resolution": "built", "steps": []string{"1"}}); msg != "" {
		t.Fatal(msg)
	}
	if it, _ := link.s.Get("alice", "ya1"); it.State != proto.YoursDone || len(it.Evidence) != 1 || !strings.HasPrefix(it.Evidence[0], "step 1 done") {
		t.Fatalf("%+v", it)
	}
}

// Only what needs tracking is an item (docs/asks.md, Carl 2026-12-28): the
// prompt says so, and in real turns a greeting the model only replies to
// leaves no item, a refinement folds into its item, and a research ask is
// one item. The person's confirm is for what is tracked
// (hostmodel TestAReplyThatAsksNothingNeedsNoOne).
func TestYourAsks_OnlyWhatNeedsTrackingIsAnItem(t *testing.T) {
	parallel(t)
	add := func(id, args string) roundFn {
		cmd, _ := json.Marshal(map[string]any{"command": "dunctl asks add " + args})
		return callRound(id, "bash", string(cmd))
	}
	client := &scriptRunner{rounds: []roundFn{
		textRound("I'm well. What are we working on?"),
		add("c1", `--ask "build the page" --kind request --done-when "the page renders"`), textRound("building it"),
		add("c2", `--ask "make the header smaller" --refines ya1`), textRound("smaller"),
		add("c3", `--ask "research why dund startup is slow and report" --kind request --done-when "a report with the measured cause"`), textRound("on it"),
	}}
	h, link := asksHarness(t, func(c *Config) { c.Client = client })
	sys := h.system()
	for _, w := range []string{"track only what needs tracking", "takes research", "A greeting", "record nothing", "--refines <id>, never a new item"} {
		if !strings.Contains(sys, w) {
			t.Fatalf("the main agent's prompt lacks %q: %s", w, sys)
		}
	}
	ask := func(text string) {
		t.Helper()
		if _, err := h.Ask(context.Background(), text); err != nil {
			t.Fatal(err)
		}
	}
	ask("hello, how are you")
	if l := link.s.List("alice"); len(l) != 0 {
		t.Fatalf("a greeting left items: %+v", l)
	}
	ask("build the page")
	ask("make the header smaller")
	l := link.s.List("alice")
	if len(l) != 1 || len(l[0].More) != 1 || l[0].More[0].Text != "make the header smaller" {
		t.Fatalf("the refinement is not folded into ya1: %+v", l)
	}
	ask("research why dund startup is slow and report")
	l = link.s.List("alice")
	if len(l) != 2 || l[1].Kind != proto.YoursRequest || l[1].Words != "research why dund startup is slow and report" || l[1].State != proto.YoursHeard {
		t.Fatalf("the research ask: %+v", l)
	}
}
