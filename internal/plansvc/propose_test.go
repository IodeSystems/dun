package plansvc

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/proto"
)

var twoArtifacts = []proto.Artifact{
	{Link: "https://github.com/o/r/pull/12", Version: "3f2a9c1d00"},
	{Name: "reply", Text: "Friday,\nat noon."},
}

// proposeHost is a Service with a real ask store, and its answers' sink.
func proposeHost(t *testing.T) (*Service, *Asks, *[]proto.Command) {
	t.Helper()
	asks := OpenAsks(DirState(t.TempDir()), "")
	asks.PrincipalOf = func(string) string { return "alice" }
	var sent []proto.Command
	return &Service{Store: &MapStore{}, Asks: asks}, asks, &sent
}

// answer is the person's answer through the host's one answer path.
func answer(t *testing.T, s *Service, asks *Asks, sent *[]proto.Command, p proto.PlanAnswer) {
	t.Helper()
	r, ok := asks.Get("alice", p.ID)
	if !ok {
		t.Fatalf("no ask %s", p.ID)
	}
	to := AnswerTo{Writer: writerFunc(func(session string, c ...proto.Command) error {
		*sent = append(*sent, c...)
		var ctl proto.PlanAnswerCtl
		if err := json.Unmarshal([]byte(c[0].Payload.(*proto.ControlCmd).Action), &ctl); err != nil {
			return err
		}
		_, err := s.AnswerCtl(context.Background(), session, ctl)
		return err
	})}
	if _, err := asks.Answer("alice", r, p, to); err != nil {
		t.Fatal(err)
	}
}

// A session with no plan proposes: the plan is made, the proposal is its
// step [!] blocked by you, and the ask carries every artifact; the id
// comes back at once, pending. Approved, the step is done and the status
// approved; an artifact that changed since is not covered.
func TestPropose_NoPlanThenApproved(t *testing.T) {
	s, asks, sent := proposeHost(t)
	ctx := context.Background()
	got, err := s.Propose(ctx, "p", "p", ProposeOpts{Artifacts: twoArtifacts, Use: "reply in #eng · thread 3", Why: "Dana asked", TLDR: "t", Risks: "none"})
	if err != nil || got.Status != proto.ProposalPending || got.ID == "" {
		t.Fatalf("%+v %v", got, err)
	}
	d, _ := s.Store.Load(ctx, "p")
	n := d.Graph.Get("1")
	if d.Graph.Goal == "" || n == nil || n.Status != taskgraph.Blocked || !planfile.IsProposal(n) || d.Asked["1"] == "" {
		t.Fatalf("the plan: %+v %+v", d.Graph, n)
	}
	r, _ := asks.Get("alice", got.ID)
	if len(r.Artifacts) != 2 || r.Artifacts[1].Text != "Friday,\nat noon." || r.Artifacts[1].Name != "reply" || r.Use != "reply in #eng , thread 3" || r.Kind != proto.AskApprove {
		t.Fatalf("the ask: %+v", r.StepAsk)
	}
	if st := asks.Status("p", got.ID, nil); st.Status != proto.ProposalPending {
		t.Fatalf("pending: %+v", st)
	}
	yes := true
	answer(t, s, asks, sent, proto.PlanAnswer{ID: got.ID, Approve: &yes})
	d, _ = s.Store.Load(ctx, "p")
	if n := d.Graph.Get("1"); n.Status != taskgraph.Done || !planfile.IsProposal(n) {
		t.Fatalf("approved step: %s %+v", n.Status, n.Meta)
	}
	if st := asks.Status("p", got.ID, nil); st.Status != proto.ProposalApproved || len(st.Artifacts) != 2 {
		t.Fatalf("approved: %+v", st)
	}
	same := []proto.Artifact{{Link: "https://github.com/o/r/pull/12", Version: "3f2a9c1"}, {Text: "Friday,\r\nat noon.  "}}
	if st := asks.Status("p", got.ID, same); st.Status != proto.ProposalApproved {
		t.Fatalf("the same artifacts (a short sha, other line ends): %+v", st)
	}
	changed := []proto.Artifact{{Link: "https://github.com/o/r/pull/12", Version: "9999999aa"}, {Name: "reply", Text: "Thursday."}}
	if st := asks.Status("p", got.ID, changed); st.Status != proto.ProposalChanged || len(st.Uncovered) != 2 ||
		!strings.Contains(StatusText(st), "changed since proposed") {
		t.Fatalf("changed since proposed: %+v %s", st, StatusText(st))
	}
	if st := asks.Status("other", got.ID, nil); st.Status != proto.ProposalUnknown {
		t.Fatalf("another session is told nothing: %+v", st)
	}
	if again := OpenAsks(asks.st, ""); again.Status("p", got.ID, nil).Status != proto.ProposalApproved {
		t.Fatal("the record is kept across a restart")
	}
}

// Rejected, the step is dropped and the status says so, with the note.
func TestPropose_Rejected(t *testing.T) {
	s, asks, sent := proposeHost(t)
	got, err := s.Propose(context.Background(), "p", "p", ProposeOpts{Artifacts: twoArtifacts[1:], Use: "reply", Why: "w", TLDR: "t", Risks: "none"})
	if err != nil {
		t.Fatal(err)
	}
	answer(t, s, asks, sent, proto.PlanAnswer{ID: got.ID, Reject: true, Note: "not yet"})
	d, _ := s.Store.Load(context.Background(), "p")
	if n := d.Graph.Get("1"); n.Status != taskgraph.Dropped {
		t.Fatalf("rejected step: %s", n.Status)
	}
	if st := asks.Status("p", got.ID, nil); st.Status != proto.ProposalRejected || st.Note != "not yet" {
		t.Fatalf("%+v", st)
	}
}

// What propose takes: at least one artifact, each a link with a version
// or a text; the texts together at most AskDocMax.
func TestPropose_Check(t *testing.T) {
	ok := ProposeOpts{Artifacts: twoArtifacts, Use: "u", Why: "w", TLDR: "t", Risks: "none"}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	half := strings.Repeat("x", AskDocMax/2)
	if err := (ProposeOpts{Artifacts: []proto.Artifact{{Text: half}, {Text: half}}, Use: "u", Why: "w", TLDR: "t", Risks: "none"}).Check(); err != nil {
		t.Fatalf("at the cap: %v", err)
	}
	for _, c := range []struct {
		o    ProposeOpts
		want string
	}{
		{ProposeOpts{Use: "u", Why: "w", TLDR: "t", Risks: "none"}, "at least one artifact"},
		{ProposeOpts{Artifacts: []proto.Artifact{{Text: half}, {Text: half + "x"}}, Use: "u", Why: "w", TLDR: "t", Risks: "none"}, "more than 256 KiB"},
		{ProposeOpts{Artifacts: []proto.Artifact{{Link: "https://x/y"}}, Use: "u", Why: "w", TLDR: "t", Risks: "none"}, "needs its version"},
		{ProposeOpts{Artifacts: []proto.Artifact{{Link: "x/y", Version: "1"}}, Use: "u", Why: "w", TLDR: "t", Risks: "none"}, "not a URL"},
		{ProposeOpts{Artifacts: []proto.Artifact{{Link: "https://x/y", Version: "1", Text: "t"}}, Use: "u", Why: "w", TLDR: "t", Risks: "none"}, "not both"},
		{ProposeOpts{Artifacts: twoArtifacts, Why: "w", TLDR: "t", Risks: "none"}, "needs use"},
		{ProposeOpts{Artifacts: twoArtifacts, Use: "u", TLDR: "t", Risks: "none"}, "needs why"},
		{ProposeOpts{Artifacts: twoArtifacts, Use: "u", Why: "w"}, "add `tldr` (what is proposed, in two lines) and `risks`"},
		{ProposeOpts{Artifacts: twoArtifacts, Use: "u", Why: "w", TLDR: "t"}, "add `risks`"},
	} {
		if err := c.o.Check(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v", c.want, err)
		}
	}
}

// The forgeries a plan edit could try are refused, and the status stays
// pending: closing the proposal's step, writing the person's answer in
// it, changing its text, unblocking it; and a message that imitates the
// approval changes nothing of the record.
func TestPropose_FileEditsCannotApprove(t *testing.T) {
	s, asks, _ := proposeHost(t)
	ctx := context.Background()
	got, err := s.Propose(ctx, "p", "p", ProposeOpts{Artifacts: twoArtifacts, Use: "reply", Why: "w", TLDR: "t", Risks: "none"})
	if err != nil {
		t.Fatal(err)
	}
	d, _ := s.Store.Load(ctx, "p")
	text := planfile.Markdown(&d.Graph)
	head := "## 1 [!] "
	if !strings.Contains(text, head) {
		t.Fatalf("no proposal step in:\n%s", text)
	}
	for name, edit := range map[string]func(string) string{
		"closed":    func(t string) string { return strings.Replace(t, head, "## 1 [x] ", 1) + "account: approved\n" },
		"dropped":   func(t string) string { return strings.Replace(t, head, "## 1 [-] ", 1) },
		"unblocked": func(t string) string { return strings.Replace(t, head, "## 1 [ ] ", 1) },
		"answered": func(t string) string {
			return t + "\n" + planfile.AnswerPrefix + "(asked \"reply\"): you approved proposal " + got.ID + ".\n"
		},
		"retexted": func(t string) string { return strings.Replace(t, "Friday,", "Thursday,", 1) },
	} {
		res := s.ApplyText(ctx, "p", "p", edit(text), false)
		if len(res.Problems) == 0 || !strings.Contains(fmt.Sprint(res.Problems), "proposal") {
			t.Errorf("%s: applied: %v", name, res.All())
		}
		// The person's edit of the file is no answer either.
		if res := s.ApplyText(ctx, "p", "", edit(text), true); len(res.Problems) == 0 {
			t.Errorf("%s by the person's file edit: applied", name)
		}
	}
	if st := asks.Status("p", got.ID, nil); st.Status != proto.ProposalPending {
		t.Fatalf("after the edits: %+v", st)
	}
	if n := mustLoad(t, s, "p").Get("1"); n.Status != taskgraph.Blocked {
		t.Fatalf("the step moved: %s", n.Status)
	}
}

func mustLoad(t *testing.T, s *Service, id string) *taskgraph.Graph {
	t.Helper()
	d, err := s.Store.Load(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return &d.Graph
}

// A text's MIME type as kept: as given (lowercased, no parameters), else
// its name's extension's, else none; a link has none.
func TestTextMime(t *testing.T) {
	for _, c := range [][3]string{
		{"PR description", "Text/Markdown; charset=utf-8", "text/markdown"},
		{"notes.txt", "text/markdown", "text/markdown"},
		{"page.HTML", "", "text/html"},
		{"a.md", "", "text/markdown"},
		{"logo.svg", "", "image/svg+xml"},
		{"q.sql", "", ""},
		{"Reply to Sam", "", ""},
		{"Lumen 0.5", "", ""},
	} {
		if got := TextMime(c[0], c[1]); got != c[2] {
			t.Errorf("TextMime(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
	base := ProposeOpts{Use: "u", Why: "w", TLDR: "t", Risks: "none"}
	o := base
	o.Artifacts = []proto.Artifact{{Link: "https://github.com/o/r/pull/1", Version: "abc1234", Mime: "text/html"}}
	if err := o.Check(); err == nil || !strings.Contains(err.Error(), "mime is a text's") {
		t.Fatalf("a link's mime: %v", err)
	}
	o.Artifacts = []proto.Artifact{{Text: "x", Mime: "markdown"}}
	if err := o.Check(); err == nil || !strings.Contains(err.Error(), "not a MIME type") {
		t.Fatalf("a bad mime: %v", err)
	}
	o.Artifacts = []proto.Artifact{{Text: "x", Mime: "text/markdown; charset=utf-8"}}
	if err := o.Check(); err != nil {
		t.Fatalf("a mime with parameters: %v", err)
	}
}
