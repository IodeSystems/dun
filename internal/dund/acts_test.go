package dund

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"

	"github.com/iodesystems/dun/internal/acttext"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/yourasks"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// dund's acts (acts.go; docs/notes/improve-process.md "What is trusted").

const actsReport = "### f1: the job runs twice\nevidence: crontab.txt\nfix: drop the second line\nmeasure: `true`\nlesson: dup-cron\n\n" +
	"### f2: no test\nevidence: no test file\nfix: add a test\nmeasure: `go test ./refund/`\n"

// actsSetup is a dund with alice's session in ws and its investigation,
// done with the two findings of actsReport.
func actsSetup(t *testing.T, dir string) (*Service, *session, proto.YourAsk) {
	svc, _, from, inv := actsSetupSp(t, dir)
	return svc, from, inv
}

func actsSetupSp(t *testing.T, dir string) (*Service, *fakeSpawner, *session, proto.YourAsk) {
	t.Helper()
	sp := &fakeSpawner{}
	svc, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	m := proto.YourQuote{ID: "m1", At: time.Now(), Text: "why did refunds double?"}
	inv := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why did refunds double?", Message: m}}})[0]
	rep := filepath.Join(ws, "report.md")
	if err := os.WriteFile(rep, []byte(actsReport), 0o644); err != nil {
		t.Fatal(err)
	}
	inv = yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "twice", Report: rep}}})[0]
	return svc, sp, from, inv
}

// askActs is from's approve ask of text, its subject inv with acts kind.
func askActs(t *testing.T, svc *Service, from *session, inv proto.YourAsk, kind, text string, arts []proto.Artifact) plansvc.Rec {
	t.Helper()
	sub := proto.AskSubject{Item: inv.ID, Folder: nameOr(inv.Folder, inv.Workspace), Acts: kind}
	a := proto.StepAsk{Step: "2", Kind: proto.AskApprove, Question: "start the fixes?", Use: "fixes", Subject: &sub}
	if arts != nil {
		a.Artifacts = arts
	} else {
		a.Doc, a.DocText, a.DocFormat = filepath.Join(from.workspace, "pick.md"), text, "markdown"
	}
	r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_ask", Ask: &a})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	rec, ok := svc.asks.Get(alice, r.ID)
	if !ok {
		t.Fatal("no ask kept")
	}
	return rec
}

// answerActs is the person's answer to rec from their client, as
// PlanAnswer sends it (the step's plan aside), naming the hash of the text
// shown.
func answerActs(svc *Service, rec plansvc.Rec, approve bool) error {
	return answerWith(svc, rec, approve, planHost{svc})
}

// answerWith is answerActs through writer w.
func answerWith(svc *Service, rec plansvc.Rec, approve bool, w plansvc.Writer) error {
	p := proto.PlanAnswer{ID: rec.ID, Approve: &approve}
	if rec.Doc != "" {
		p.DocHash = plansvc.DocHash(rec.DocText)
	}
	_, err := svc.asks.Answer(alice, rec, p, plansvc.AnswerTo{Writer: w, Person: true, Decided: svc.decidedFor(alice)})
	return err
}

// pickOf is inv's pick as the engine writes it, f2 unticked.
func pickOf(inv proto.YourAsk) string {
	sub := proto.AskSubject{Item: inv.ID, Folder: nameOr(inv.Folder, inv.Workspace), Acts: proto.ActsPick}
	text := acttext.PickText(inv, sub, map[string]string{"f1": "Read crontab.txt; keep the 02:00 line."})
	return strings.Replace(text, "- [x] f2:", "- [ ] f2:", 1)
}

// actOn is item id's act on line, as dund's record has it now.
func actOn(svc *Service, id, line string) (proto.Act, bool) {
	it, _ := svc.yours.Get(alice, id)
	for _, a := range it.Acts {
		if a.Line == line {
			return a, true
		}
	}
	return proto.Act{}, false
}

// waitAct waits for item id's act on line to leave pending and recorded.
func waitAct(t *testing.T, svc *Service, id, line string) proto.Act {
	t.Helper()
	var a proto.Act
	testwait.Until(t, "act "+line+" made", 0, func() bool {
		x, ok := actOn(svc, id, line)
		a = x
		return ok && x.State != proto.ActPending && x.State != proto.ActRecorded
	})
	return a
}

// The person's approval of a pick: dund records f1's act and its fix ask
// (from the investigation, fixing f1, its done when the fix and measure
// approved, the person's), then spawns its child under the item's session
// with the brief approved and the act's key on its record. f2, unticked,
// has no act.
func TestActs_APickApprovedStartsItsFixes(t *testing.T) {
	svc, sp, from, inv := actsSetupSp(t, t.TempDir())
	t.Cleanup(svc.Close)
	rec := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
	if err := answerActs(svc, rec, true); err != nil {
		t.Fatal(err)
	}
	a := waitAct(t, svc, inv.ID, "f1")
	if a.State != proto.ActStarted || a.Child == "" || a.Kind != proto.ActFix || a.Approval != rec.ID {
		t.Fatalf("f1's act: %+v", a)
	}
	if _, ok := actOn(svc, inv.ID, "f2"); ok {
		t.Error("f2, unticked, has an act")
	}
	fix, _ := svc.yours.Get(alice, a.Ask)
	if fix.From != inv.ID || fix.Fixes != "f1" || fix.DoneWhen != "drop the second line; `true` passes" || fix.DoneWhenBy != proto.YoursByYou ||
		fix.State != proto.YoursWorking || len(fix.Agents) != 1 || fix.Agents[0] != a.Child || fix.Session != from.id {
		t.Errorf("the fix ask: %+v", fix)
	}
	kid := svc.byID(a.Child)
	if kid == nil {
		t.Fatal("no child")
	}
	kid.actMu.Lock()
	c, by := kid.child, kid.spawnedBy
	kid.actMu.Unlock()
	if c == nil || c.Act != a.Key() || by != from.id {
		t.Errorf("the child's record: %+v by %s", c, by)
	}
	if first := waitRecord(t, sp, "user "+a.Child+": "); !strings.Contains(first, "keep the 02:00 line") || !strings.Contains(first, "dunctl asks set "+a.Ask) {
		t.Errorf("the child's first message: %s", first)
	}
	// A second approval asking f1 again: refused, its fix is the first.
	rec2 := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
	if err := answerActs(svc, rec2, true); err != nil {
		t.Fatal(err)
	}
	it, _ := svc.yours.Get(alice, inv.ID)
	if n := len(it.Acts); n != 2 || it.Acts[1].State != proto.ActRefused || !strings.Contains(it.Acts[1].Why, "its fix is ask:"+a.Ask+" already") {
		t.Errorf("f1 asked twice: %+v", it.Acts)
	}
}

// A spawn that waits does not hold the person's answer: the answer
// returns with the act recorded, and the act starts when the spawn goes.
func TestActs_ASlowSpawnDoesNotDelayTheAnswer(t *testing.T) {
	gate := make(chan struct{})
	actSpawning = func() { <-gate }
	t.Cleanup(func() { actSpawning = nil })
	svc, from, inv := actsSetup(t, t.TempDir())
	t.Cleanup(svc.Close)
	t.Cleanup(func() {
		select {
		case <-gate:
		default:
			close(gate)
		}
	})
	rec := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
	if err := answerActs(svc, rec, true); err != nil { // returns while the spawn waits on gate
		t.Fatal(err)
	}
	if a, ok := actOn(svc, inv.ID, "f1"); !ok || (a.State != proto.ActPending && a.State != proto.ActRecorded) || a.Ask == "" {
		t.Fatalf("at the answer's reply: %+v", a)
	}
	close(gate)
	if a := waitAct(t, svc, inv.ID, "f1"); a.State != proto.ActStarted {
		t.Fatalf("after the spawn: %+v", a)
	}
}

// A text dund cannot parse: the decision stands, every act is refused with
// the parser's reason, the item shows it, and nothing spawns.
func TestActs_AParseFailureRefusesEveryAct(t *testing.T) {
	svc, from, inv := actsSetup(t, t.TempDir())
	t.Cleanup(svc.Close)
	sub := proto.AskSubject{Item: inv.ID, Folder: inv.Folder}
	text := "# Pick fixes\n\n" + acttext.SubjectLines(sub) + "\nf1, please.\n"
	rec := askActs(t, svc, from, inv, proto.ActsPick, text, nil)
	if err := answerActs(svc, rec, true); err != nil {
		t.Fatal(err)
	}
	if !svc.asks.Approved(rec.ID) {
		t.Error("the decision was not kept")
	}
	it, _ := svc.yours.Get(alice, inv.ID)
	if len(it.Acts) != 1 || it.Acts[0].State != proto.ActRefused || !strings.Contains(it.Acts[0].Why, "no finding line") ||
		!strings.HasPrefix(it.Refused, "nothing started: the text approved has no finding line") {
		t.Fatalf("refused: %+v %q", it.Acts, it.Refused)
	}
	if n := len(svc.all()); n != 1 {
		t.Errorf("%d sessions: one spawned", n)
	}
}

// A restart: an act still recorded whose child has its key is that
// child's (started, no second child); one with no child is started now;
// one whose spawner is gone from the registry cannot be checked (unknown).
func TestActs_ReplayFindsTheChildOrStartsTheAct(t *testing.T) {
	dir := t.TempDir()
	svc, from, inv := actsSetup(t, dir)
	rec := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
	if err := answerActs(svc, rec, true); err != nil {
		t.Fatal(err)
	}
	a := waitAct(t, svc, inv.ID, "f1")
	recorded := func(svc *Service) {
		t.Helper()
		if err := svc.yours.Acts(alice, func(tx *yourasks.Tx) error {
			x := yourasks.Act(tx.Find(inv.ID), a.Approval, a.Line)
			x.State, x.Child = proto.ActRecorded, ""
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Its child was spawned and its state not kept.
	recorded(svc)
	svc.Close()
	svc, err := New(dir, &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	if b := waitAct(t, svc, inv.ID, "f1"); b.State != proto.ActStarted || b.Child != a.Child {
		t.Fatalf("with its child: %+v (was %s)", b, a.Child)
	}
	if n := len(svc.all()); n != 2 {
		t.Errorf("%d sessions: a second child", n)
	}
	// Its child is not in the registry: started now.
	recorded(svc)
	svc.mu.Lock()
	delete(svc.sessions, a.Child)
	svc.mu.Unlock()
	if err := svc.saveRegistry(); err != nil {
		t.Fatal(err)
	}
	svc.Close()
	if svc, err = New(dir, &fakeSpawner{}); err != nil {
		t.Fatal(err)
	}
	b := waitAct(t, svc, inv.ID, "f1")
	if b.State != proto.ActStarted || b.Child == "" || b.Child == a.Child {
		t.Fatalf("with no child: %+v", b)
	}
	// Its spawner is gone from the registry too: unknown.
	recorded(svc)
	svc.mu.Lock()
	delete(svc.sessions, b.Child)
	delete(svc.sessions, from.id)
	svc.mu.Unlock()
	if err := svc.saveRegistry(); err != nil {
		t.Fatal(err)
	}
	svc.Close()
	if svc, err = New(dir, &fakeSpawner{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	if c := waitAct(t, svc, inv.ID, "f1"); c.State != proto.ActUnknown || !strings.Contains(c.Why, "cannot be checked") {
		t.Fatalf("no spawner: %+v", c)
	}
}

// A lesson's approval: dund records the rule's act and its fix ask, its
// done when the line in the file, and the lesson started on the item;
// rejected, the lesson is rejected and nothing starts.
func TestActs_ALessonApprovedStartsItsRuleFix(t *testing.T) {
	svc, from, inv := actsSetup(t, t.TempDir())
	t.Cleanup(svc.Close)
	f := inv.Findings[0]
	f.Seen = &proto.FindingSeen{Item: "ask:ya0", Finding: "f3", Claim: "it ran twice", Fix: "one line"}
	sub := proto.AskSubject{Item: inv.ID, Folder: inv.Folder}
	text := acttext.LessonText(inv, sub, "AGENTS.md", f)
	rec := askActs(t, svc, from, inv, proto.ActsLesson, "", []proto.Artifact{{Name: acttext.LessonArtifact("dup-cron"), Text: text}})
	if err := answerActs(svc, rec, true); err != nil {
		t.Fatal(err)
	}
	a := waitAct(t, svc, inv.ID, "dup-cron")
	if a.State != proto.ActStarted || a.Kind != proto.ActRule {
		t.Fatalf("the rule's act: %+v", a)
	}
	fix, _ := svc.yours.Get(alice, a.Ask)
	if !strings.HasPrefix(fix.DoneWhen, "`grep -qxF '- dup-cron: drop the second line.") || fix.DoneWhenBy != proto.YoursByYou {
		t.Errorf("the rule's fix: %+v", fix)
	}
	it, _ := svc.yours.Get(alice, inv.ID)
	if len(it.Lessons) != 1 || it.Lessons[0].State != proto.LessonStarted || it.Lessons[0].Item != "ask:"+a.Ask {
		t.Errorf("the lesson: %+v", it.Lessons)
	}
	// Rejected: the lesson's outcome, no act.
	rec2 := askActs(t, svc, from, inv, proto.ActsLesson, "", []proto.Artifact{{Name: acttext.LessonArtifact("dup-cron"), Text: text}})
	if err := answerActs(svc, rec2, false); err != nil {
		t.Fatal(err)
	}
	it, _ = svc.yours.Get(alice, inv.ID)
	if len(it.Acts) != 1 || it.Lessons[0].State != proto.LessonRejected {
		t.Errorf("rejected: %+v %+v", it.Acts, it.Lessons)
	}
}

// An ask's kind of acts is checked at the ask, against its item's kind.
func TestActs_TheKindIsTheItems(t *testing.T) {
	svc, from, inv := actsSetup(t, t.TempDir())
	t.Cleanup(svc.Close)
	for kind, want := range map[string]string{proto.ActsIntake: "are a meeting's", "spawn": "acts \"spawn\""} {
		sub := proto.AskSubject{Item: inv.ID, Folder: inv.Folder, Acts: kind}
		a := proto.StepAsk{Step: "2", Kind: proto.AskApprove, Question: "ok?", Doc: filepath.Join(from.workspace, "l.md"), DocText: "x", Subject: &sub}
		if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_ask", Ask: &a}); !strings.Contains(r.Error, want) {
			t.Errorf("acts %s: %+v", kind, r)
		}
	}
}

// The person's approval of an intake list: a new and an investigate line
// are asks from the meeting with a child each, given the brief approved; an
// extend line is the target ask's refinement, told to its session; a line
// dund cannot start is refused with why. The meeting's items are them.
func TestActs_AnIntakeListStartsItsLines(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws, other := t.TempDir(), t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	a2, _ := svc.Create(alice, other, nil, "")
	from, _ := svc.Get(alice, a1)
	there, _ := svc.Get(alice, a2)
	m := proto.YourQuote{ID: "m1", At: time.Now(), Text: "intake sync\nship the refund fix; find out why the cache misses"}
	target := yoursOn(t, svc, there, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: "ship the refund fix", Message: m, DoneWhen: "merged"}}})[0]
	mt := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursMeeting, Words: "sync", Message: m}}})[0]
	sub := proto.AskSubject{Item: mt.ID, Folder: ws, Acts: proto.ActsIntake}
	open := []proto.YourAsk{target}
	lines := acttext.Resolve([]acttext.Line{
		{Kind: proto.ActNew, Target: other, Title: "a refund test", DoneWhen: "go test ./refund/ passes", Brief: "Use the fixture in testdata."},
		{Kind: proto.ActInvestigate, Target: other, Title: "why the cache misses"},
		{Kind: proto.ActExtend, Target: "ask:" + target.ID, Title: "ship it today", DoneWhen: "deployed"},
		{Kind: "frob", Target: other, Title: "x", DoneWhen: "y"},
	}, open, a1)
	text := acttext.IntakeText(sub, "sync", lines, "the notes", a1)
	rec := askActs(t, svc, from, mt, proto.ActsIntake, text, nil)
	if err := answerActs(svc, rec, true); err != nil {
		t.Fatal(err)
	}
	n := waitAct(t, svc, mt.ID, "1")
	inv := waitAct(t, svc, mt.ID, "2")
	ext := waitAct(t, svc, mt.ID, "3")
	bad := waitAct(t, svc, mt.ID, "4")
	if n.State != proto.ActStarted || n.Kind != proto.ActNew || n.Folder != other || inv.State != proto.ActStarted || inv.Kind != proto.ActInvestigate {
		t.Fatalf("the new and investigate lines: %+v %+v", n, inv)
	}
	if first := waitRecord(t, sp, "user "+n.Child+": "); !strings.Contains(first, "Use the fixture in testdata.") {
		t.Errorf("the new line's child: %s", first)
	}
	if got, _ := svc.yours.Get(alice, inv.Ask); got.Kind != proto.YoursInvestigation || got.From != mt.ID || got.DoneWhen != proto.ReportDoneWhen {
		t.Errorf("the investigation: %+v", got)
	}
	if ext.State != proto.ActSent || ext.To != a2 || ext.Ask != target.ID {
		t.Errorf("the extend line: %+v", ext)
	}
	if got, _ := svc.yours.Get(alice, target.ID); len(got.More) != 1 {
		t.Errorf("the target's refinement: %+v", got.More)
	}
	if told := waitRecord(t, sp, "waking notice "+a2+": "); !strings.Contains(told, "ship it today") {
		t.Errorf("told: %s", told)
	}
	if bad.State != proto.ActRefused || !strings.Contains(bad.Why, "the kind") {
		t.Errorf("the bad line: %+v", bad)
	}
	if got, _ := svc.yours.Get(alice, mt.ID); len(got.Items) != 3 || got.State != proto.YoursWorking {
		t.Errorf("the meeting: %+v", got)
	}
}

// After the person's pick, the model's own `asks add` with a fix and the
// done when "`true`", on the engine's pipe, is refused: no ask is made, and
// nothing shows as started but dund's act.
func TestActs_TheModelsOwnFixIsRefused(t *testing.T) {
	svc, from, inv := actsSetup(t, t.TempDir())
	t.Cleanup(svc.Close)
	rec := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
	if err := answerActs(svc, rec, true); err != nil {
		t.Fatal(err)
	}
	waitAct(t, svc, inv.ID, "f1")
	m := proto.YourQuote{ID: "m2", At: time.Now(), Text: "fix it"}
	for _, f := range []string{"f1", "f2"} {
		r := proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: "fix " + f, Message: m, From: inv.ID, Fixes: f, DoneWhen: "`true`"}}}
		if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "your_asks", Yours: &r}); !strings.Contains(rep.Error, "is dund's") {
			t.Errorf("the model's fix of %s: %+v", f, rep)
		}
	}
	fixes := 0
	for _, it := range svc.yours.List(alice) {
		if it.Fixes != "" {
			fixes++
		}
	}
	it, _ := svc.yours.Get(alice, inv.ID)
	if fixes != 1 || len(it.Acts) != 1 {
		t.Fatalf("%d fixes, acts %+v: only dund's", fixes, it.Acts)
	}
	// Nor does it put a child on dund's fix.
	r := proto.YoursRecord{Sets: []proto.YourAskSet{{ID: it.Acts[0].Ask, Agents: []string{"s99"}}}}
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "your_asks", Yours: &r}); !strings.Contains(rep.Error, "dund made it") {
		t.Errorf("an agent on dund's fix: %+v", rep)
	}
}

// An ask that makes acts is the person's only (plansvc.MakesActs): asked
// by a spawned owner, it waits on the person, never the spawner (askHop);
// the spawner's dunctl answer --approve, a message naming it, the asking
// session's own answer and its chat's reading of the person's words are
// each refused, and nothing is recorded or started. The hook refuses a
// decision not the person's own, the second check.
func TestActs_OnlyThePersonsClientAnswers(t *testing.T) {
	svc, _, coord, _, owner := ownerOf(t)
	n0 := len(svc.all())
	m := proto.YourQuote{ID: "m1", At: time.Now(), Text: "why?"}
	inv := yoursOn(t, svc, owner, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why did refunds double?", Message: m}}})[0]
	rep := filepath.Join(owner.workspace, "report.md")
	if err := os.WriteFile(rep, []byte(actsReport), 0o644); err != nil {
		t.Fatal(err)
	}
	inv = yoursOn(t, svc, owner, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "twice", Report: rep}}})[0]
	sub := proto.AskSubject{Item: inv.ID, Folder: nameOr(inv.Folder, inv.Workspace), Acts: proto.ActsPick}
	a := proto.StepAsk{Step: "1", Kind: proto.AskApprove, Question: "start the fixes?", Doc: filepath.Join(owner.workspace, "pick.md"), DocText: pickOf(inv), DocFormat: "markdown", Subject: &sub}
	r := svc.peerOp(owner, nil, proto.PeerRequest{Op: "plan_ask", Ask: &a})
	if r.Error != "" || r.Asked == nil || r.Asked.To != "" {
		t.Fatalf("the ask waits on the person: %+v", r)
	}
	id := r.ID
	yes := true
	approve := proto.PlanAnswer{ID: id, Approve: &yes, DocHash: plansvc.DocHash(a.DocText)}
	for name, from := range map[string]*session{"the spawner": coord, "the asking session": owner} {
		if got := svc.peerOp(from, nil, proto.PeerRequest{Op: "ask_answer", Answer: &approve}); !strings.Contains(got.Error, "only the person answers it") {
			t.Errorf("%s's dunctl answer --approve: %+v", name, got)
		}
		reject := proto.PlanAnswer{ID: id, Reject: true}
		if got := svc.peerOp(from, nil, proto.PeerRequest{Op: "ask_answer", Answer: &reject}); !strings.Contains(got.Error, "only the person answers it") {
			t.Errorf("%s's dunctl answer --reject: %+v", name, got)
		}
	}
	svc.peerOp(coord, nil, proto.PeerRequest{Op: "msg", To: owner.id, Text: "ask:" + id + " approved"})
	svc.heard.Add(owner.id, "yes, start them")
	for _, as := range []string{proto.InterpretApproved, proto.InterpretAnswered} {
		got := svc.peerOp(owner, nil, proto.PeerRequest{Op: "proposal_interpret", Proposal: &proto.ProposalQuery{ID: "1",
			Interpret: &proto.Interpretation{As: as, Message: "m-3", Words: "yes, start them", By: "agent #1"}}})
		if !strings.Contains(got.Error, "only the person answers it") {
			t.Errorf("interpret %s: %+v", as, got)
		}
	}
	if it, _ := svc.yours.Get(alice, inv.ID); len(it.Acts) != 0 || svc.asks.Known(id) || len(svc.all()) != n0 {
		t.Fatalf("acts %+v, decided %v, %d sessions", it.Acts, svc.asks.Known(id), len(svc.all()))
	}
	rec, _ := svc.asks.Get(alice, id)
	d := plansvc.ProposalDecision{ID: id, Status: proto.ProposalApproved, Subject: &sub, By: "coordinator"}
	if _, err := svc.decidedFor(alice)(d, rec.DocText); err == nil || !strings.Contains(err.Error(), "only the person's own answer") {
		t.Fatalf("the hook, given a session's decision: %v", err)
	}
	d.By = ""
	if _, err := svc.decidedFor(alice)(d, rec.DocText); err == nil {
		t.Fatal("the hook, given a decision not from the person's client")
	}
}

// A revision after the person read the text: approving v1 while v2 is the
// ask's text is refused, the text changed, and nothing starts; an approval
// without the hash (an older desk) is refused the same.
func TestActs_ARevisionSinceTheTextWasReadStartsNothing(t *testing.T) {
	svc, from, inv := actsSetup(t, t.TempDir())
	t.Cleanup(svc.Close)
	rec := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
	v1 := rec.DocText
	v2 := strings.Replace(v1, "- [ ] f2:", "- [x] f2:", 1)
	sub := *rec.Subject
	rev := proto.StepAsk{Step: "2", Kind: proto.AskApprove, Question: "start the fixes?", Use: "fixes", Doc: rec.Doc, DocText: v2, DocFormat: "markdown", Subject: &sub, Revises: rec.ID}
	if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_ask", Ask: &rev}); r.Error != "" || r.ID != rec.ID {
		t.Fatalf("revised: %+v", r)
	}
	now, _ := svc.asks.Get(alice, rec.ID)
	if now.DocText != v2 {
		t.Fatalf("the ask's text: %q", now.DocText)
	}
	yes := true
	for name, h := range map[string]string{"v1's hash": plansvc.DocHash(v1), "no hash": ""} {
		_, err := svc.asks.Answer(alice, now, proto.PlanAnswer{ID: rec.ID, Approve: &yes, DocHash: h}, plansvc.AnswerTo{Writer: planHost{svc}, Person: true, Decided: svc.decidedFor(alice)})
		if !errors.Is(err, plansvc.ErrTextChanged) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if it, _ := svc.yours.Get(alice, inv.ID); len(it.Acts) != 0 || svc.asks.Known(rec.ID) || len(svc.all()) != 1 {
		t.Fatalf("acts %+v, decided %v, %d sessions", it.Acts, svc.asks.Known(rec.ID), len(svc.all()))
	}
}

// An answer whose control did not go takes its acts back with its
// decision, in the same step: no act, no ask made. Approved again, the
// acts are its own text's; rejected instead, none.
func TestActs_AFailedSendTakesTheActsBack(t *testing.T) {
	gone := goneWriter{}
	asks := func(svc *Service, inv proto.YourAsk) int {
		n := 0
		for _, it := range svc.yours.List(alice) {
			if it.From == inv.ID {
				n++
			}
		}
		return n
	}
	for _, again := range []string{"approved", "rejected"} {
		t.Run(again, func(t *testing.T) {
			svc, from, inv := actsSetup(t, t.TempDir())
			t.Cleanup(svc.Close)
			rec := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
			if err := answerWith(svc, rec, true, gone); err == nil {
				t.Fatal("answered through a gone engine")
			}
			if it, _ := svc.yours.Get(alice, inv.ID); len(it.Acts) != 0 || asks(svc, inv) != 0 || svc.asks.Known(rec.ID) {
				t.Fatalf("kept after the send failed: acts %+v, %d asks", it.Acts, asks(svc, inv))
			}
			if err := answerActs(svc, rec, again == "approved"); err != nil {
				t.Fatal(err)
			}
			if again == "rejected" {
				if it, _ := svc.yours.Get(alice, inv.ID); len(it.Acts) != 0 || asks(svc, inv) != 0 || len(svc.all()) != 1 {
					t.Fatalf("rejected: acts %+v, %d asks", it.Acts, asks(svc, inv))
				}
				return
			}
			a := waitAct(t, svc, inv.ID, "f1")
			if it, _ := svc.yours.Get(alice, inv.ID); a.State != proto.ActStarted || len(it.Acts) != 1 || asks(svc, inv) != 1 {
				t.Fatalf("approved again: %+v, %d asks", it.Acts, asks(svc, inv))
			}
		})
	}
}

// A pick that lists a finding twice is refused whole, named.
func TestActs_AFindingListedTwiceIsRefused(t *testing.T) {
	svc, from, inv := actsSetup(t, t.TempDir())
	t.Cleanup(svc.Close)
	text := pickOf(inv)
	line := text[strings.Index(text, "- [x] f1:"):]
	line = line[:strings.Index(line, "\n")+1]
	text = strings.Replace(text, line, line+"\n"+line, 1)
	rec := askActs(t, svc, from, inv, proto.ActsPick, text, nil)
	if err := answerActs(svc, rec, true); err != nil {
		t.Fatal(err)
	}
	it, _ := svc.yours.Get(alice, inv.ID)
	if len(it.Acts) != 1 || it.Acts[0].State != proto.ActRefused || it.Acts[0].Why != "f1 is listed twice" || !strings.Contains(it.Refused, "f1 is listed twice") {
		t.Fatalf("acts %+v, refused %q", it.Acts, it.Refused)
	}
}

// An act still recorded whose decision is gone (pruned after 30 days) is
// refused when dund looks at it, the item saying why.
func TestActs_AnExpiredApprovalIsRefused(t *testing.T) {
	svc, from, inv := actsSetup(t, t.TempDir())
	t.Cleanup(svc.Close)
	rec := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
	d := plansvc.ProposalDecision{ID: rec.ID, Status: proto.ProposalApproved, Subject: rec.Subject, Person: true} // never kept: as pruned
	if _, err := svc.decidedFor(alice)(d, rec.DocText); err != nil {
		t.Fatal(err)
	}
	svc.armActs(alice, inv.ID, rec.ID) // its control went (acts.Start, here on this goroutine)
	svc.startActs(alice, inv.ID)
	a, _ := actOn(svc, inv.ID, "f1")
	if a.State != proto.ActRefused || a.Why != "the approval expired before it started" || len(svc.all()) != 1 {
		t.Fatalf("f1: %+v, %d sessions", a, len(svc.all()))
	}
}

// A startActs between the decision and its control (another approval's
// Start on the item, a replay) spawns nothing: the act is pending until
// the control went. Not sent: Undo takes it back, nothing spawned. Sent:
// it starts.
func TestActs_AStartBeforeTheControlSpawnsNothing(t *testing.T) {
	for _, sent := range []bool{false, true} {
		t.Run(map[bool]string{false: "not sent", true: "sent"}[sent], func(t *testing.T) {
			svc, from, inv := actsSetup(t, t.TempDir())
			t.Cleanup(svc.Close)
			rec := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
			var seen proto.Act
			w := windowWriter{sent: sent, host: planHost{svc}, in: func() {
				seen, _ = actOn(svc, inv.ID, "f1")
				svc.startActs(alice, inv.ID) // in the window: Approved already, the control not yet gone
				svc.replayActs()
			}}
			err := answerWith(svc, rec, true, w)
			if seen.State != proto.ActPending {
				t.Fatalf("in the window: %+v", seen)
			}
			if n := len(svc.all()); n != 1 {
				t.Fatalf("%d sessions: spawned before the control went", n)
			}
			if !sent {
				if err == nil {
					t.Fatal("answered through a gone engine")
				}
				if it, _ := svc.yours.Get(alice, inv.ID); len(it.Acts) != 0 {
					t.Fatalf("kept after the send failed: %+v", it.Acts)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if a := waitAct(t, svc, inv.ID, "f1"); a.State != proto.ActStarted {
				t.Fatalf("after the control went: %+v", a)
			}
		})
	}
}

// A restart with an approval's acts still pending (dund stopped between
// the decision and Start; its state as on disk then): its step still
// blocked, the control did not go, so the acts and their asks go, the
// decision is taken back, the item says so once, and the ask is open
// again: approving it again starts the act. Its step closed, the engine
// took the control: the act starts.
func TestActs_APendingApprovalAtStartIsReopenedOrStarted(t *testing.T) {
	for _, taken := range []bool{false, true} {
		t.Run(map[bool]string{false: "step blocked", true: "step closed"}[taken], func(t *testing.T) {
			svc, from, inv := actsSetup(t, t.TempDir())
			t.Cleanup(svc.Close)
			st := taskgraph.Blocked
			if taken {
				st = taskgraph.Done
			}
			writeSidecar(t, from.workspace, from.id, &taskgraph.Graph{Goal: "fix refunds", Nodes: []*taskgraph.Node{{ID: "2", Title: "Pick fixes", Status: st, DoneWhen: "true"}}})
			rec := askActs(t, svc, from, inv, proto.ActsPick, pickOf(inv), nil)
			stopped := t.TempDir()
			w := windowWriter{sent: true, host: planHost{svc}, in: func() {
				if err := os.CopyFS(stopped, os.DirFS(svc.dir)); err != nil { // dund's state as a stop here leaves it
					t.Error(err)
				}
			}}
			if err := answerWith(svc, rec, true, w); err != nil {
				t.Fatal(err)
			}
			waitAct(t, svc, inv.ID, "f1")
			svc.Close()
			svc2, err := New(stopped, &fakeSpawner{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(svc2.Close)
			if taken {
				if a := waitAct(t, svc2, inv.ID, "f1"); a.State != proto.ActStarted {
					t.Fatalf("its control taken: %+v", a)
				}
				return
			}
			it, _ := svc2.yours.Get(alice, inv.ID) // settled before New returns
			why := "dund stopped before your answer to ask:" + rec.ID + " went: nothing started; it waits on you again"
			if len(it.Acts) != 1 || it.Acts[0].State != proto.ActRefused || it.Acts[0].Why != why || it.Refused != "nothing started: "+why {
				t.Fatalf("the item: acts %+v, refused %q", it.Acts, it.Refused)
			}
			for _, x := range svc2.yours.List(alice) {
				if x.From == inv.ID {
					t.Fatalf("a pending act's ask kept: %+v", x)
				}
			}
			if svc2.asks.Known(rec.ID) {
				t.Fatal("the decision kept")
			}
			open, ok := svc2.asks.Get(alice, rec.ID)
			if !ok || open.Answer != nil || open.Status != "" {
				t.Fatalf("the ask not open again: %+v %v", open, ok)
			}
			if err := answerActs(svc2, open, true); err != nil {
				t.Fatal(err)
			}
			if a := waitAct(t, svc2, inv.ID, "f1"); a.State != proto.ActStarted {
				t.Fatalf("approved again: %+v", a)
			}
			if it, _ := svc2.yours.Get(alice, inv.ID); it.Refused != "" || len(it.Acts) != 1 {
				t.Fatalf("after: acts %+v, refused %q", it.Acts, it.Refused)
			}
		})
	}
}

// windowWriter runs in inside the answer's window (the decision and its
// acts kept, the control not yet sent), then sends (planHost's engine) or
// fails.
type windowWriter struct {
	sent bool
	in   func()
	host plansvc.Writer
}

func (w windowWriter) WriteCommands(session string, cs ...proto.Command) error {
	w.in()
	if !w.sent {
		return errors.New("the engine is gone")
	}
	return w.host.WriteCommands(session, cs...)
}

// goneWriter is an engine the answer's control does not reach.
type goneWriter struct{}

func (goneWriter) WriteCommands(string, ...proto.Command) error {
	return errors.New("the engine is gone")
}
