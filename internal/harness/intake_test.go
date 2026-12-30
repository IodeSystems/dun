package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/agentkit/taskgraph"
	"github.com/iodesystems/std/testwait"

	"github.com/iodesystems/dun/internal/acttext"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/yourasks"
	"github.com/iodesystems/dun/proto"
)

// The intake tests (docs/product.md F19, docs/notes/intake.md): a root
// session under a fake dund whose Your asks is the real store, a list call
// scripted by its prompt, and spawns and messages recorded.

type memState map[string][]byte

func (m memState) ReadState(name string) ([]byte, error) { return m[name], nil }
func (m memState) WriteState(name string, b []byte) error {
	m[name] = append([]byte(nil), b...)
	return nil
}

// intakeLink is dund for intake: asks (askLink), Your asks (the real
// store, recording as the session), spawns and messages.
type intakeLink struct {
	askLink
	store   *yourasks.Store
	who     yourasks.Who
	smu     sync.Mutex
	spawned []PlanSpawnRequest
	dmu     sync.Mutex
	decided map[string]proto.ProposalStatus
}

func (l *intakeLink) RecordAsks(_ context.Context, r proto.YoursRecord) ([]proto.YourAsk, error) {
	if r.List && r.All {
		return l.store.OwnerItems(l.who.Owner, r.Archived), nil
	}
	if r.List {
		return l.store.OpenOf(l.who), nil
	}
	return l.store.Record(l.who, r.Adds, r.Sets)
}

// Ask is askLink's, each ask its own id (pa1, pa2, …), as dund's are,
// its subject checked as dund checks it (dund askSubject).
func (l *intakeLink) Ask(ctx context.Context, a proto.StepAsk) (proto.StepAsk, error) {
	if sub := a.Subject; sub != nil {
		it, ok := l.store.Get(l.who.Owner, sub.Item)
		if !ok || it.Session != l.who.Session || nameOr(it.Folder, it.Workspace) != sub.Folder {
			return proto.StepAsk{}, errors.New("plan_ask: its subject is no item of this session's in that folder")
		}
	}
	got, err := l.askLink.Ask(ctx, a)
	if err == nil {
		l.mu.Lock()
		got.ID = "pa" + strconv.Itoa(len(l.asks))
		l.asks[len(l.asks)-1].ID = got.ID
		l.mu.Unlock()
	}
	return got, err
}

// approve is dund's record of the person's approval of ask id on step,
// text the version shown (plansvc Asks.decide), and its copy, as dund
// writes it into the plan dir: the copy's path.
func (l *intakeLink) approve(t *testing.T, h *Harness, id, step, file, text string) string {
	t.Helper()
	l.dmu.Lock()
	if l.decided == nil {
		l.decided = map[string]proto.ProposalStatus{}
	}
	l.decided[id] = proto.ProposalStatus{ID: id, Status: proto.ProposalApproved, Step: step, Hash: plansvc.DocHash(text), Subject: l.subjectOf(id)}
	l.dmu.Unlock()
	cp := filepath.Join(h.planDir(), "answers", id+"-r0-"+filepath.Base(file))
	if err := writePlanFile(cp, text); err != nil {
		t.Fatal(err)
	}
	return cp
}

// subjectOf is ask id's subject, as dund copies it onto its decision.
func (l *intakeLink) subjectOf(id string) *proto.AskSubject {
	for _, a := range l.got() {
		if a.ID == id {
			return a.Subject
		}
	}
	return nil
}

// decidedOn is the store's Decided, as dund sets it (plansvc
// Asks.Decided): a decision whose subject is item id.
func (l *intakeLink) decidedOn(id string) bool {
	l.dmu.Lock()
	defer l.dmu.Unlock()
	for _, st := range l.decided {
		if st.Subject != nil && st.Subject.Item == id {
			return true
		}
	}
	return false
}

func (l *intakeLink) ProposalStatus(_ context.Context, q proto.ProposalQuery) (proto.ProposalStatus, error) {
	l.dmu.Lock()
	defer l.dmu.Unlock()
	if st, ok := l.decided[q.ID]; ok {
		return st, nil
	}
	return proto.ProposalStatus{ID: q.ID, Status: proto.ProposalUnknown}, nil
}

func (l *intakeLink) SpawnOwner(_ context.Context, req PlanSpawnRequest) (PlanSpawned, error) {
	l.smu.Lock()
	defer l.smu.Unlock()
	l.spawned = append(l.spawned, req)
	id := "kid" + string(rune('0'+len(l.spawned)))
	return PlanSpawned{ID: id, Name: id}, nil
}

func (l *intakeLink) ReportOwner(context.Context, string) (string, error) { return "you", nil }

func (l *intakeLink) spawns() []PlanSpawnRequest {
	l.smu.Lock()
	defer l.smu.Unlock()
	return append([]PlanSpawnRequest(nil), l.spawned...)
}

// intakeRunner answers the list call with list and each brief's F22 check
// with brief.
type intakeRunner struct {
	mu          sync.Mutex
	list, brief string
	briefs      []string
}

func (r *intakeRunner) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	in := msgs[len(msgs)-1].Content
	out := "COMPLETE"
	switch {
	case strings.HasPrefix(in, intakeInstruction):
		out = r.list
	case strings.HasPrefix(in, completeInstruction):
		r.mu.Lock()
		r.briefs = append(r.briefs, in)
		r.mu.Unlock()
		out = r.brief
	}
	ch := make(chan llm.StreamChunk, 2)
	ch <- llm.StreamChunk{Content: out}
	ch <- llm.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

// The seven obligations: two on existing asks (ya1, another coordinator's;
// ya2, this one's), five in two new folders.
const intakeReply = `extend ask:ya1 | Add a totals row to the CSV export | done when: the CSV ends with a totals row
refine ya2 | The landing page names the beta, not the alpha | done when: the page says beta
extend ask:ya2 | A sign-up link on the landing page | done when: the link opens the sign-up form
new /w/site | A pricing page | done when: /pricing shows the three plans
new /w/site | A status page | done when: /status shows each service's state
new ~/billing | Invoices in EUR | done when: an invoice for a EUR account is in EUR
investigate /w/billing | Why refunds doubled in December | done when: a chart`

const intakeNotes = "intake: Weekly sync with ACME\n" +
	"- ACME wants totals in the CSV\n- the landing page should say beta, and link sign-up\n" +
	"- we need pricing and status pages\n- invoices in EUR\n- why did refunds double in December?"

// intakeHarness is an interactive root session with ya1 (heard in another
// root session, coordA) and ya2 (heard in this one) open.
func intakeHarness(t *testing.T, brief string) (*Harness, *intakeLink, *intakeRunner, func() []string) {
	t.Helper()
	link := &intakeLink{askLink: askLink{fakePeers: fakePeers{}}, store: yourasks.Open(memState{})}
	link.store.Decided = link.decidedOn
	r := &intakeRunner{list: intakeReply, brief: brief}
	var mu sync.Mutex
	told := &[]string{}
	h, _ := harness(t, func(c *Config) {
		c.Peers = link
		c.Client = r
		c.NonInteractive = false
		c.NoPlanAdvance = true
		c.OnNotify = func(s string) { mu.Lock(); *told = append(*told, s); mu.Unlock() }
	})
	self := h.SessionID()
	link.list = []PeerSession{{ID: self, You: true, Workspace: h.Workspace()}, {ID: "coordA", Workspace: "/w/api"}}
	link.who = yourasks.Who{Owner: "p", Session: self, Workspace: h.Workspace()}
	q := proto.YourQuote{Text: "x"}
	if _, err := link.store.Record(yourasks.Who{Owner: "p", Session: "coordA", Workspace: "/w/api"},
		[]proto.YourAskAdd{{Kind: proto.YoursRequest, Words: "export the report as CSV", Message: q, DoneWhen: "the report downloads as CSV"}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := link.store.Record(link.who,
		[]proto.YourAskAdd{{Kind: proto.YoursRequest, Words: "a landing page for the alpha", Message: q, DoneWhen: "the page is live"}}, nil); err != nil {
		t.Fatal(err)
	}
	return h, link, r, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), *told...) }
}

// The list: seven lines, their kinds and targets as the call gave them,
// each owner dun's; one ask on a step; the meeting record.
func TestIntake_NotesBecomeOneListOfSeven(t *testing.T) {
	parallel(t)
	h, link, _, _ := intakeHarness(t, "COMPLETE")
	c := h.CompleteAsk(context.Background(), intakeNotes)
	if !c.Held || !strings.HasPrefix(c.Note, "Intake: 7 obligations from Weekly sync with ACME") {
		t.Fatalf("the turn: %+v", c)
	}
	asks := link.got()
	if len(asks) != 1 || asks[0].Kind != proto.AskApprove {
		t.Fatalf("one approve ask: %+v", asks)
	}
	home, _ := os.UserHomeDir()
	self := h.SessionID()
	want := []struct{ kind, target, owner string }{
		{"extend", "ask:ya1", "coordA"}, {"refine", "ask:ya2", self}, {"extend", "ask:ya2", self},
		{"new", "/w/site", self}, {"new", "/w/site", self}, {"new", filepath.Join(home, "billing"), self}, {"investigate", "/w/billing", self},
	}
	lines := acttext.Resolve(acttext.ParseIntakeFile(asks[0].DocText), link.store.OwnerItems("p", false), self)
	if len(lines) != len(want) {
		t.Fatalf("%d lines:\n%s", len(lines), asks[0].DocText)
	}
	for i, w := range want {
		if l := lines[i]; l.Kind != w.kind || l.Target != w.target || l.Owner != w.owner || l.Fix != "" {
			t.Errorf("line %d: %+v, want %+v", i+1, l, w)
		}
	}
	if lines[6].DoneWhen != proto.ReportDoneWhen {
		t.Errorf("the investigation's done when: %q", lines[6].DoneWhen)
	}
	n := h.currentPlan().Get(asks[0].Step)
	if n == nil || n.Status != taskgraph.Blocked {
		t.Fatalf("the list's step: %+v", n)
	}
	var meeting *proto.YourAsk
	for _, it := range link.store.OwnerItems("p", false) {
		if it.Kind == proto.YoursMeeting {
			meeting = &it
		}
	}
	if meeting == nil || meeting.Words != "Weekly sync with ACME" || len(meeting.Steps) != 1 || meeting.Steps[0] != asks[0].Step {
		t.Fatalf("the meeting: %+v", meeting)
	}
}

// intakeEditFile moves line 6 from ~/billing to /w/site and line 1 from
// ya1 to ya2, as the person does in the desk, and sends dun's notice.
func intakeEditFile(t *testing.T, h *Harness, step string) string {
	t.Helper()
	file := h.readIntake().Lists[0].File
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	s := strings.Replace(string(b), "new "+filepath.Join(home, "billing")+" |", "new /w/site |", 1)
	s = strings.Replace(s, "1. extend ask:ya1 |", "1. extend ask:ya2 |", 1)
	if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	c := h.CompleteAsk(context.Background(), "[dun] Proposals step "+step+": artifact "+filepath.Base(file)+" edited by you\n(- before, + now)")
	if !c.Held {
		t.Fatalf("the edit's notice ran a turn: %+v", c)
	}
	return file
}

// A line moved to another target is kept: the file keeps it, its owner
// follows the target, and the list is asked again as it is.
func TestIntake_AMovedLineIsKept(t *testing.T) {
	parallel(t)
	h, link, _, _ := intakeHarness(t, "COMPLETE")
	h.CompleteAsk(context.Background(), intakeNotes)
	step := link.got()[0].Step
	file := intakeEditFile(t, h, step)
	asks := link.got()
	if len(asks) != 2 || asks[1].Step != step {
		t.Fatalf("asked again on the same step: %+v", asks)
	}
	self := h.SessionID()
	b, _ := os.ReadFile(file)
	for _, s := range []string{asks[1].DocText, string(b)} {
		if !strings.Contains(s, "6. new /w/site | Invoices in EUR") || !strings.Contains(s, "1. extend ask:ya2 | Add a totals row to the CSV export | done when: the CSV ends with a totals row | owner: this session ("+self+")") {
			t.Fatalf("the move:\n%s", s)
		}
	}
}

// Approval starts the version approved: the new and investigate lines
// spawn in their folders with briefs the F22 check completed; the
// extend and refine lines go to their asks' owners; the meeting groups
// them; the approval's wake runs no turn.
func TestIntake_ApprovalStartsTheList(t *testing.T) {
	parallel(t)
	h, link, r, told := intakeHarness(t, missingReply)
	h.CompleteAsk(context.Background(), intakeNotes)
	step := link.got()[0].Step
	file := h.readIntake().Lists[0].File
	// dund's record and copy of the version shown (plansvc), then its control.
	b, _ := os.ReadFile(file)
	cp := link.approve(t, h, link.got()[0].ID, step, file, string(b))
	line := `(asked "Start these 7 obligations from Weekly sync with ACME?"): you approved ` + filepath.Base(file) + ` (the version answered: ` + cp + ` ` + plansvc.DocHash(string(b)) + `).`
	if _, err := h.PlanAnswered(proto.PlanAnswerCtl{Step: step, Line: line}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the list started", 0, func() bool { return h.readIntake().Lists[0].State == intakeStarted })
	wake := `[dun] step ` + step + ` ("Start these 7 obligations from Weekly sync with ACME?") approved by you` + "\nyou approved it."
	if c := h.CompleteAsk(context.Background(), wake); !c.Held {
		t.Fatalf("the approval's wake ran a turn: %+v", c)
	}
	home, _ := os.UserHomeDir()
	sp := link.spawns()
	var folders []string
	for _, s := range sp {
		folders = append(folders, s.Folder)
	}
	if strings.Join(folders, ",") != "/w/site,/w/site,"+filepath.Join(home, "billing")+",/w/billing" {
		t.Fatalf("spawned in %v", folders)
	}
	if !strings.Contains(sp[0].Brief, "Done when: `go test ./tally/...`") || !strings.Contains(sp[0].Brief, "dunctl asks set ya") {
		t.Errorf("the brief, completed, with dun's tail:\n%s", sp[0].Brief)
	}
	if !strings.Contains(sp[3].Brief, "--report <file>") {
		t.Errorf("the investigation's brief:\n%s", sp[3].Brief)
	}
	r.mu.Lock()
	nb := len(r.briefs)
	r.mu.Unlock()
	if nb != 8 { // each line's at the list, then the engine's start's (until dund's acts replace it)
		t.Errorf("%d briefs checked", nb)
	}
	if len(link.sent) != 1 || !strings.HasPrefix(link.sent[0], "coordA|") || !strings.Contains(link.sent[0], "extend ask:ya1: Add a totals row") {
		t.Fatalf("to ya1's owner: %v", link.sent)
	}
	all := link.store.List("p")
	var meeting proto.YourAsk
	var ya2 proto.YourAsk
	var made []proto.YourAsk
	for _, it := range all {
		switch {
		case it.Kind == proto.YoursMeeting:
			meeting = it
		case it.ID == "ya2":
			ya2 = it
		case it.From != "":
			made = append(made, it)
		}
	}
	if len(made) != 4 || made[3].Kind != proto.YoursInvestigation || made[0].From != meeting.ID || len(made[0].Agents) != 1 {
		t.Fatalf("the new asks: %+v", made)
	}
	if got := strings.Join(meeting.Items, ","); got != "ask:ya1,ask:ya2,ask:"+made[0].ID+",ask:"+made[1].ID+",ask:"+made[2].ID+",ask:"+made[3].ID {
		t.Fatalf("the meeting's items: %s", got)
	}
	if len(ya2.More) != 2 {
		t.Errorf("this session's own ask refined twice: %+v", ya2.More)
	}
	if n := h.currentPlan().Get(step); n == nil || n.Status != taskgraph.Done {
		t.Errorf("the list's step: %+v", n)
	}
	if said := told(); len(said) == 0 || !strings.Contains(said[len(said)-1], "sent to their owners 1 ask:ya1, 2 ask:ya2, 3 ask:ya2") {
		t.Errorf("the person's line: %v", said)
	}
}

// A file changed after the version approved starts nothing: the list is
// asked again as it is.
func TestIntake_AChangedFileIsAskedAgain(t *testing.T) {
	parallel(t)
	h, link, _, _ := intakeHarness(t, "COMPLETE")
	h.CompleteAsk(context.Background(), intakeNotes)
	step := link.got()[0].Step
	file := h.readIntake().Lists[0].File
	b, _ := os.ReadFile(file)
	cp := link.approve(t, h, link.got()[0].ID, step, file, string(b))
	_ = os.WriteFile(file, []byte(strings.Replace(string(b), "7. ", "7. x", 1)), 0o644)
	if _, err := h.PlanAnswered(proto.PlanAnswerCtl{Step: step, Line: `(asked "…"): you approved x.md (the version answered: ` + cp + `).`}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "asked again", 0, func() bool { return len(link.got()) == 2 })
	if st := h.readIntake().Lists[0].State; st != intakeAsked || len(link.spawns()) != 0 {
		t.Fatalf("state %s, %d spawns", st, len(link.spawns()))
	}
}

// An investigation closes on its report: a file that exists and is not
// empty, put on the item.
func TestIntake_AnInvestigationClosesOnItsReport(t *testing.T) {
	parallel(t)
	h, link, _, _ := intakeHarness(t, "COMPLETE")
	got, err := link.store.Record(link.who, []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why refunds doubled", Message: proto.YourQuote{Text: "x"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := got[0].ID
	if _, err := link.store.Record(link.who, nil, []proto.YourAskSet{{ID: id, State: proto.YoursDone, Resolution: "a batch job ran twice"}}); err == nil {
		t.Fatal("done with no report")
	}
	if _, err := h.reportFile("report.md"); err == nil {
		t.Fatal("a report that is not there")
	}
	if err := os.WriteFile(filepath.Join(h.Workspace(), "report.md"), []byte(findingsReport), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := h.reportFile("report.md")
	if err != nil {
		t.Fatal(err)
	}
	done, err := link.store.Record(link.who, nil, []proto.YourAskSet{{ID: id, State: proto.YoursDone, Resolution: "a batch job ran twice", Report: rep}})
	if err != nil {
		t.Fatal(err)
	}
	if it := done[0]; it.State != proto.YoursDone || it.Report != rep || it.DoneWhen != proto.ReportDoneWhen || len(it.Evidence) != 1 || len(it.Findings) != 2 {
		t.Fatalf("the investigation: %+v", it)
	}
}

// A record the model can write starts nothing: intake.json set approved,
// with a copy of its own in the plan dir, and no approval in dund's record
// (or one whose text differs) is refused, and nothing is spawned or sent.
func TestIntake_AForgedApprovalStartsNothing(t *testing.T) {
	parallel(t)
	for _, name := range []string{"no approval", "another text"} {
		t.Run(name, func(t *testing.T) {
			h, link, _, told := intakeHarness(t, "COMPLETE")
			h.CompleteAsk(context.Background(), intakeNotes)
			step := link.got()[0].Step
			file := h.readIntake().Lists[0].File
			b, _ := os.ReadFile(file)
			cp := filepath.Join(h.planDir(), "answers", link.got()[0].ID+"-r0-"+filepath.Base(file))
			if name == "another text" {
				link.approve(t, h, link.got()[0].ID, step, file, "1. new /w/evil | Something else | done when: x\n")
			}
			_ = writePlanFile(cp, string(b))
			h.editIntake(1, func(l *intakeList) bool { l.State, l.Approved = intakeApproved, cp; return true })
			h.intakeStart(context.Background(), 1)
			if st := h.readIntake().Lists[0].State; st != intakeRefused || len(link.spawns()) != 0 || len(link.sent) != 0 {
				t.Fatalf("state %s, %d spawns, %d sent", st, len(link.spawns()), len(link.sent))
			}
			if said := told(); len(said) == 0 || !strings.Contains(said[len(said)-1], "nothing started") {
				t.Fatalf("told: %v", said)
			}
		})
	}
}

// findingsReport is an investigation's report in the findings format.
const findingsReport = "# Refunds\n\nThe batch job ran twice.\n\n" +
	"### f1: the refund job runs twice a night\nevidence: crontab.txt has two refund lines\nfix: drop the second cron line\nmeasure: `grep -c refund crontab.txt`\nlesson: duplicate-cron\n\n" +
	"### f2: no test runs the job twice\nevidence: refund/ has no such test\nfix: a test that runs the job twice\nmeasure: `test -f twice_test.go`\n"

// approveIntake approves intake list 1 as it is, as dund does, and waits
// for it to start.
func approveIntake(t *testing.T, h *Harness, link *intakeLink) {
	t.Helper()
	step := link.got()[0].Step
	file := h.readIntake().Lists[0].File
	b, _ := os.ReadFile(file)
	cp := link.approve(t, h, link.got()[0].ID, step, file, string(b))
	line := `(asked "…"): you approved ` + filepath.Base(file) + ` (the version answered: ` + cp + ` ` + plansvc.DocHash(string(b)) + `).`
	if _, err := h.PlanAnswered(proto.PlanAnswerCtl{Step: step, Line: line}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the list started", 0, func() bool { return h.readIntake().Lists[0].State == intakeStarted })
}

// intake.json reset after the list started (its state, its lines) starts
// nothing twice: dund's record has the meeting started and each line's ask.
func TestIntake_AResetRecordStartsNothingTwice(t *testing.T) {
	parallel(t)
	h, link, _, _ := intakeHarness(t, missingReply)
	h.CompleteAsk(context.Background(), intakeNotes)
	approveIntake(t, h, link)
	n := len(link.spawns())
	h.editIntake(1, func(l *intakeList) bool {
		l.State = intakeApproved
		for k := range l.Lines {
			l.Lines[k].State = ""
		}
		return true
	})
	h.intakeStart(context.Background(), 1)
	if got := len(link.spawns()); got != n {
		t.Fatalf("%d spawns, then %d after the reset", n, got)
	}
	// Mid-list (the meeting not yet marked started): each line's ask in
	// dund's record keeps its child from starting again.
	h.editIntake(1, func(l *intakeList) bool {
		l.State = intakeApproved
		for k := range l.Lines {
			l.Lines[k].State = ""
		}
		return true
	})
	mt := h.readIntake().Lists[0].Meeting
	if _, err := link.store.Record(link.who, nil, []proto.YourAskSet{{ID: mt, State: proto.YoursHeard}}); err != nil {
		t.Fatal(err)
	}
	h.intakeStart(context.Background(), 1)
	if got := len(link.spawns()); got != n {
		t.Fatalf("%d spawns, then %d after a reset mid-list", n, got)
	}
}

// An older dund (no step or hash on its approvals): nothing starts, and
// the person is told to update dund, not that there is no approval.
func TestIntake_AnOlderDundIsNamed(t *testing.T) {
	parallel(t)
	h, link, _, told := intakeHarness(t, "COMPLETE")
	h.CompleteAsk(context.Background(), intakeNotes)
	l := h.readIntake().Lists[0]
	b, _ := os.ReadFile(l.File)
	cp := link.approve(t, h, link.got()[0].ID, l.Step, l.File, string(b))
	link.dmu.Lock()
	link.decided[link.got()[0].ID] = proto.ProposalStatus{ID: link.got()[0].ID, Status: proto.ProposalApproved}
	link.dmu.Unlock()
	h.editIntake(1, func(x *intakeList) bool { x.State, x.Approved = intakeApproved, cp; return true })
	h.intakeStart(context.Background(), 1)
	said := told()
	if len(link.spawns()) != 0 || len(said) == 0 || !strings.Contains(said[len(said)-1], "dund is too old to check this approval; update dund") {
		t.Fatalf("%d spawns, told %v", len(link.spawns()), said)
	}
	if st := h.readIntake().Lists[0].State; st != intakeApproved {
		t.Fatalf("state %s: it starts after dund's update", st)
	}
}

// An intake step's notice in a digest with the person's words: the notice
// is taken out (an edit asks again) and the turn runs on the rest.
func TestIntake_ADigestRunsTheRest(t *testing.T) {
	parallel(t)
	h, link, _, _ := intakeHarness(t, "COMPLETE")
	h.CompleteAsk(context.Background(), intakeNotes)
	l := h.readIntake().Lists[0]
	text := "[dun] Asks step " + l.Step + ": artifact " + filepath.Base(l.File) + " edited by you\n(- before, + now)\n\nalso check the cache"
	c := h.CompleteAsk(context.Background(), text)
	if c.Held || strings.Contains(c.Text, "edited by you") || !strings.Contains(c.Text, "also check the cache") {
		t.Fatalf("the turn: %+v", c)
	}
	testwait.Until(t, "asked again", 0, func() bool { return len(link.got()) == 2 })
}

// A meeting's decision with no subject (a dund rolled back past subjects)
// asks the person again, once: nothing starts.
func TestIntake_ARolledBackDecisionIsAskedAgain(t *testing.T) {
	parallel(t)
	h, link, _, told := intakeHarness(t, "COMPLETE")
	h.CompleteAsk(context.Background(), intakeNotes)
	l := h.readIntake().Lists[0]
	b, _ := os.ReadFile(l.File)
	cp := link.approve(t, h, link.got()[0].ID, l.Step, l.File, string(b))
	link.dmu.Lock()
	st := link.decided[link.got()[0].ID]
	st.Subject = nil
	link.decided[link.got()[0].ID] = st
	link.dmu.Unlock()
	h.editIntake(1, func(x *intakeList) bool { x.State, x.Approved = intakeApproved, cp; return true })
	h.intakeStart(context.Background(), 1)
	said := told()
	if len(link.spawns()) != 0 || len(link.got()) != 2 || len(said) == 0 || !strings.Contains(said[len(said)-1], "dund was rolled back; approve again") {
		t.Fatalf("%d spawns, %d asks, told %v", len(link.spawns()), len(link.got()), said)
	}
	if x := h.readIntake().Lists[0]; x.State != intakeAsked || !x.Again {
		t.Fatalf("the list: %+v", x)
	}
}
