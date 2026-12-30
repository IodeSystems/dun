package dund

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

func yoursOn(t *testing.T, svc *Service, from *session, r proto.YoursRecord) []proto.YourAsk {
	t.Helper()
	rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "your_asks", Yours: &r})
	if rep.Error != "" {
		t.Fatalf("your_asks: %s", rep.Error)
	}
	return rep.Yours
}

// The engine records the person's asks with dund; a client lists them and
// the person accepts, drops and reopens them; the record survives a
// restart and a forgotten session; an item on a step blocked on the person
// says it waits on them.
func TestYourAsks_RecordListPersonRestart(t *testing.T) {
	sp := &fakeSpawner{}
	dir := t.TempDir()
	svc, err := New(dir, sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	m := proto.YourQuote{ID: "m1", At: time.Now(), Text: "why is CI red on dev? and fix it"}
	got := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{
		{Kind: "question", Words: "why is CI red on dev?", Message: m},
		{Kind: "request", Words: "and fix it", Message: m, From: "#1", DoneWhen: "merged to dev"},
	}})
	if len(got) != 2 || got[0].Session != a1 || got[0].Owner != alice || got[1].From != got[0].ID {
		t.Fatalf("recorded %+v", got)
	}
	q, r := got[0], got[1]
	// The request's step waits on the person: its item says so.
	writePlan(t, ws, a1, "blocked")
	askOn(t, svc, from, answerAsk)
	yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: r.ID, State: "working", Steps: []string{"1"}}}})
	l, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursList})
	if err != nil || len(l.Items) != 2 || l.Items[1].Waiting != "step 1 asks: Which?" {
		t.Fatalf("list %+v %v", l, err)
	}
	if b, _ := svc.YourAsks("bob", proto.YourAsks{Op: proto.YoursList}); len(b.Items) != 0 {
		t.Fatalf("bob sees %+v", b)
	}
	// The engine has no way to the person's operations.
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "your_asks", Yours: &proto.YoursRecord{Sets: []proto.YourAskSet{{ID: q.ID, State: "accepted"}}}}); rep.Error == "" {
		t.Fatal("the engine accepted")
	}
	yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: q.ID, State: "answered", Resolution: "the config watcher restarted the engine"}}})

	// A client inside a session cannot do the person's operations.
	proc := t.TempDir()
	for pid, f := range map[string][2]string{
		"100": {"PATH=/bin\x00DUN_SESSION_TOKEN=tok\x00", "100 (bash) S 1 0"},
		"300": {"PATH=/bin\x00", "300 (dun) S 1 0"},
	} {
		_ = os.MkdirAll(filepath.Join(proc, pid), 0o755)
		_ = os.WriteFile(filepath.Join(proc, pid, "environ"), []byte(f[0]), 0o600)
		_ = os.WriteFile(filepath.Join(proc, pid, "stat"), []byte(f[1]), 0o600)
	}
	old := procRoot
	procRoot = proc
	t.Cleanup(func() { procRoot = old })
	if _, err := svc.YourAsksFrom(alice, 100, proto.YourAsks{Op: proto.YoursAccept, Item: q.ID}); !errors.Is(err, errYoursInSession) {
		t.Fatalf("accepted from inside a session: %v", err)
	}
	if l, _ := svc.YourAsksFrom(alice, 100, proto.YourAsks{Op: proto.YoursList}); len(l.Items) != 2 {
		t.Fatal("a session's client cannot list")
	}
	acc, err := svc.YourAsksFrom(alice, 300, proto.YourAsks{Op: proto.YoursAccept, Item: q.ID})
	if err != nil || acc.Items[0].State != proto.YoursAccepted || acc.Items[0].Archived == nil {
		t.Fatalf("accept %+v %v", acc, err)
	}

	// Reopen tells the session, and wakes it.
	if _, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursReopen, Item: q.ID}); err != nil {
		t.Fatal(err)
	}
	n := waitRecord(t, sp, "waking notice "+a1+": ")
	if !strings.Contains(n, q.ID) || !strings.Contains(n, "reopened by you") || !strings.Contains(n, "dunctl asks set") {
		t.Fatalf("notice %q", n)
	}

	// A restart keeps them; forgetting the session leaves them open.
	svc.Close()
	svc2, err := New(dir, &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc2.Close)
	if err := svc2.Forget(alice, a1); err != nil {
		t.Fatal(err)
	}
	l2, _ := svc2.YourAsks(alice, proto.YourAsks{Op: proto.YoursList})
	if len(l2.Items) != 2 || l2.Items[0].Archived != nil || l2.Items[1].State != proto.YoursWorking || l2.Items[0].State != proto.YoursHeard {
		t.Fatalf("after a restart and a forget: %+v", l2.Items)
	}
}

// A plan owner a session spawned works its spawner's items: its chain
// names the spawner.
func TestYourAsks_OwnerChain(t *testing.T) {
	svc, err := New(t.TempDir(), &fakeSpawner{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	a2, _ := svc.Create(alice, ws, nil, "")
	main, _ := svc.Get(alice, a1)
	owner, _ := svc.Get(alice, a2)
	owner.actMu.Lock()
	owner.spawnedBy = a1
	owner.actMu.Unlock()
	if w := svc.yoursWho(owner, ""); len(w.Chain) != 1 || w.Chain[0] != a1 {
		t.Fatalf("chain %+v", w)
	}
	it := yoursOn(t, svc, main, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: "request", Words: "deploy it", Message: proto.YourQuote{Text: "deploy it"}, DoneWhen: "deployed"}}})[0]
	got := yoursOn(t, svc, owner, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: it.ID, State: "done", Resolution: "deployed", Evidence: []string{"health check 200"}}}})
	if got[0].State != proto.YoursDone {
		t.Fatalf("%+v", got)
	}
	if o := yoursOn(t, svc, owner, proto.YoursRecord{List: true}); len(o) != 1 {
		t.Fatalf("the owner's open items: %+v", o)
	}
}

// noticesOf are the notices sp's engine of id got that name item.
func noticesOf(sp *fakeSpawner, id, item string) []string {
	var out []string
	for _, r := range sp.received() {
		if (strings.HasPrefix(r, "notice "+id+": ") || strings.HasPrefix(r, "waking notice "+id+": ")) && strings.Contains(r, item+" ") {
			out = append(out, r)
		}
	}
	return out
}

// Carl 2026-12-19: "Owner convo gets notified of the correction or
// confirmation (if any)". The person's correction (a discussion's
// suggestion applied, a re-word) is told to the session the ask was heard
// in once, waking it, with what changed and their own words; their
// confirmation (accept) once, quietly, and its discussion is ended; a
// suggestion set aside, nothing. A session that is gone is recorded on
// the item and the act stands.
func TestYourAsks_ToldOnConfirmAndCorrection(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	m := proto.YourQuote{ID: "m1", At: time.Now(), Text: "why is CI red on dev? and is the rc red too?"}
	got := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{
		{Kind: "question", Words: "why is CI red on dev?", Message: m},
		{Kind: "question", Words: "is the rc red too?", Message: m},
	}})
	q, rc := got[0].ID, got[1].ID
	yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: q, State: "answered", Resolution: "a second engine restart"}, {ID: rc, State: "answered", Resolution: "no"}}})

	// The discussion suggests; nothing of it is the item's yet, and the
	// session hears nothing of a suggestion.
	sg := yoursOn(t, svc, from, proto.YoursRecord{Agent: "2", Suggest: &proto.YourAskSuggestion{ID: q, Resolution: "the config watcher fired twice", Why: "they said it was the watcher"}})
	if len(sg) != 1 || sg[0].Suggestion == nil || sg[0].Resolution != "a second engine restart" || sg[0].Suggestion.Agent != "2" {
		t.Fatalf("suggested %+v", sg)
	}
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "your_asks", Yours: &proto.YoursRecord{Suggest: &proto.YourAskSuggestion{ID: q, Resolution: "a second engine restart"}}}); rep.Error == "" {
		t.Fatal("a suggestion that changes nothing was kept")
	}
	// Set aside: nothing told.
	if _, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursDismiss, Item: q}); err != nil {
		t.Fatal(err)
	}
	yoursOn(t, svc, from, proto.YoursRecord{Agent: "2", Suggest: &proto.YourAskSuggestion{ID: q, Resolution: "the config watcher fired twice"}})
	// Applied, with their words: told once, waking.
	ap, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursApply, Item: q, Said: []string{"it was the watcher, not the restart"}})
	if err != nil || ap.Items[0].Resolution != "the config watcher fired twice" || ap.Items[0].Suggestion != nil || ap.Items[0].Untold != "" {
		t.Fatalf("apply %+v %v", ap, err)
	}
	n := waitRecord(t, sp, "waking notice "+a1+": ")
	for _, want := range []string{q + " corrected by you", `from "a second engine restart" to "the config watcher fired twice"`, `"it was the watcher, not the restart"`} {
		if !strings.Contains(n, want) {
			t.Fatalf("the correction's notice has no %q: %q", want, n)
		}
	}
	// Accepted: told once, quietly, and its discussion is ended (6e: by
	// dund, a spawned session closed with no report); their words told
	// before are not told again.
	disc := subjectSpawnReq(svc, from, proto.PlanSpawnReq{Brief: "d", Subject: "yours:" + q, Say: "why?"})
	if disc.Error != "" {
		t.Fatal(disc.Error)
	}
	if _, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursAccept, Item: q, Said: []string{"it was the watcher, not the restart", "that's it"}}); err != nil {
		t.Fatal(err)
	}
	c := waitRecord(t, sp, "notice "+a1+": ")
	if !strings.Contains(c, q+` "why is CI red on dev?" confirmed by you`) || !strings.Contains(c, "the config watcher fired twice") || !strings.Contains(c, `"that's it"`) || strings.Contains(c, "not the restart") {
		t.Fatalf("the confirmation's notice: %q", c)
	}
	if !recOf(t, svc, disc.ID).Ended {
		t.Fatal("the accepted ask's discussion is open")
	}
	if l := noticesOf(sp, a1, q); len(l) != 2 {
		t.Fatalf("told %d times, not once per act: %q", len(l), l)
	}
	// A re-word to the same words changes nothing: nothing told. The rc
	// question accepted after it shows the order.
	if _, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursReword, Item: rc, Words: []string{"is the rc red too?"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursAccept, Item: rc}); err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the rc item's notice", 0, func() bool { return len(noticesOf(sp, a1, rc)) > 0 })
	if l := noticesOf(sp, a1, rc); len(l) != 1 || !strings.Contains(l[0], "confirmed") {
		t.Fatalf("the rc item's notices: %q", l)
	}

	// The session gone: the correction stands, recorded as untold.
	m2 := proto.YourQuote{ID: "m2", At: time.Now(), Text: "deploy it"}
	d := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: "request", Words: "deploy it", Message: m2, DoneWhen: "deployed"}}})[0]
	if err := svc.Forget(alice, a1); err != nil {
		t.Fatal(err)
	}
	rw, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursDoneWhen, Item: d.ID, Words: []string{"deployed on hz"}})
	if err != nil || rw.Items[0].DoneWhen != "deployed on hz" || !strings.Contains(rw.Items[0].Untold, "gone") {
		t.Fatalf("a correction with its session gone: %+v %v", rw, err)
	}
}

// An investigation set done with findings: dund tells the item's session,
// a waking notice that names it, so the session lists the findings for
// the person (F20, docs/notes/improve-process.md).
func TestYourAsks_FindingsTellTheSession(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	m := proto.YourQuote{ID: "m1", At: time.Now(), Text: "why did refunds double?"}
	inv := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why did refunds double?", Message: m}}})[0]
	rep := filepath.Join(ws, "report.md")
	_ = os.WriteFile(rep, []byte("### f1: the job runs twice\nevidence: crontab.txt\nfix: drop a line\nmeasure: `grep -c refund crontab.txt`\n"), 0o644)
	yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "twice", Report: rep}}})
	n := waitRecord(t, sp, "waking notice "+a1+": ")
	if !strings.Contains(n, "[dun] findings by dun") || !strings.Contains(n, "ask:"+inv.ID+" has 1 findings") {
		t.Fatalf("the notice: %q", n)
	}
}

// An ask names its subject, an item of the asking session's in its folder:
// dund refuses another session's item or another folder, and copies the
// subject onto its decision when the person answers. The item's steps
// then stay, and the person's merge of it is refused
// (docs/notes/improve-process.md "What is trusted").
func TestYourAsks_AnAskNamesItsSubject(t *testing.T) {
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	a2, _ := svc.Create(alice, t.TempDir(), nil, "")
	from, _ := svc.Get(alice, a1)
	other, _ := svc.Get(alice, a2)
	m := proto.YourQuote{ID: "m1", At: time.Now(), Text: "why did refunds double?"}
	got := yoursOn(t, svc, from, proto.YoursRecord{Adds: []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why did refunds double?", Message: m}, {Kind: proto.YoursQuestion, Words: "and the cache?", Message: m}}})
	inv, q := got[0], got[1]
	ask := func(by *session, sub proto.AskSubject) proto.PeerReply {
		a := proto.StepAsk{Step: "2", Kind: proto.AskApprove, Question: "start the fixes?", Use: "fixes",
			Artifacts: []proto.Artifact{{Name: "pick", Text: "f1"}}, Subject: &sub}
		return svc.peerOp(by, nil, proto.PeerRequest{Op: "plan_ask", Ask: &a})
	}
	if r := ask(from, proto.AskSubject{Item: inv.ID, Folder: "/elsewhere"}); !strings.Contains(r.Error, "is not ask:"+inv.ID+"'s") {
		t.Fatalf("another folder: %+v", r)
	}
	if r := ask(other, proto.AskSubject{Item: inv.ID, Folder: ws}); !strings.Contains(r.Error, "another session's") {
		t.Fatalf("another session's item: %+v", r)
	}
	// A subject is an approval's: a choose ask, or an approve ask with no
	// document and no artifacts, naming one is refused at ask time.
	for _, a := range []proto.StepAsk{
		{Step: "2", Kind: proto.AskChoose, Question: "which fix?", Options: []proto.StepAskOption{{Label: "f1"}, {Label: "f2"}}},
		{Step: "2", Kind: proto.AskApprove, Question: "start the fixes?", Use: "fixes"},
	} {
		a.Subject = &proto.AskSubject{Item: inv.ID, Folder: ws}
		if r := svc.peerOp(from, nil, proto.PeerRequest{Op: "plan_ask", Ask: &a}); !strings.Contains(r.Error, "a subject is an approval's") {
			t.Fatalf("a %s ask with a subject: %+v", a.Kind, r)
		}
	}
	r := ask(from, proto.AskSubject{Item: inv.ID, Folder: ws})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	yoursOn(t, svc, from, proto.YoursRecord{Sets: []proto.YourAskSet{{ID: inv.ID, Steps: []string{"2"}}}})
	yes := true
	rec, ok := svc.asks.Get(alice, r.ID)
	if !ok {
		t.Fatal("no ask kept")
	}
	if _, err := svc.asks.Answer(alice, rec, proto.PlanAnswer{ID: r.ID, Approve: &yes}, plansvc.AnswerTo{Writer: planHost{svc}}); err != nil {
		t.Fatal(err)
	}
	if st := svc.asks.Status(a1, r.ID, nil); st.Subject == nil || st.Subject.Item != inv.ID || st.Subject.Folder != ws {
		t.Fatalf("the decision's subject: %+v", st)
	}
	if rep := svc.peerOp(from, nil, proto.PeerRequest{Op: "your_asks", Yours: &proto.YoursRecord{Sets: []proto.YourAskSet{{ID: inv.ID, Steps: []string{"9"}}}}}); !strings.Contains(rep.Error, "its steps stay") {
		t.Fatalf("a decided item's steps: %+v", rep)
	}
	if _, err := svc.YourAsks(alice, proto.YourAsks{Op: proto.YoursMerge, Item: q.ID, Into: inv.ID}); err == nil || !strings.Contains(err.Error(), "you answered an ask") {
		t.Fatalf("merged into a decided item: %v", err)
	}
}
