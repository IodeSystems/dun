package yourasks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// memState is a State in memory: what a restart reads is what was written.
type memState map[string][]byte

func (m memState) ReadState(name string) ([]byte, error) { return m[name], nil }
func (m memState) WriteState(name string, b []byte) error {
	m[name] = append([]byte(nil), b...)
	return nil
}

var t0 = time.Date(2026, 12, 18, 15, 2, 0, 0, time.UTC)

func clock(s *Store) *time.Time {
	now := t0
	s.Now = func() time.Time { return now }
	return &now
}

var msg = proto.YourQuote{ID: "m1", At: t0, Text: "why is CI red on dev? and fix it"}

func main1() Who { return Who{Owner: "carl", Session: "s1", Name: "api", Workspace: "/w/api"} }

func mustRecord(t *testing.T, s *Store, w Who, adds []proto.YourAskAdd, sets []proto.YourAskSet) []proto.YourAsk {
	t.Helper()
	got, err := s.Record(w, adds, sets)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// One message holding a question and a request is two items, the request
// linked to the question it came from; they survive a restart.
func TestRecordSplitsAndLinks_RoundTrip(t *testing.T) {
	st := memState{}
	s := Open(st)
	clock(s)
	got := mustRecord(t, s, main1(), []proto.YourAskAdd{
		{Kind: "question", Words: "why is CI red on dev?", Message: msg},
		{Kind: "request", Words: "and fix it", Message: msg, From: "#1", DoneWhen: "merged to dev"},
	}, nil)
	if len(got) != 2 || got[0].ID == got[1].ID {
		t.Fatalf("got %+v", got)
	}
	q, r := got[0], got[1]
	if q.State != proto.YoursHeard || r.From != q.ID || q.Message.Text != msg.Text || q.Session != "s1" || q.Name != "api" {
		t.Fatalf("q %+v r %+v", q, r)
	}
	// A restart: a new store over the same state.
	s2 := Open(st)
	l := s2.List("carl")
	if len(l) != 2 || l[0].Words != "why is CI red on dev?" || l[1].From != l[0].ID || len(l[0].History) != 1 {
		t.Fatalf("after restart %+v", l)
	}
	if len(s2.List("someone else")) != 0 {
		t.Fatal("another principal sees carl's items")
	}
	// Ids go on from where they were.
	more := mustRecord(t, s2, main1(), []proto.YourAskAdd{{Kind: "question", Words: "and the rc?", Message: msg}}, nil)
	if more[0].ID == q.ID || more[0].ID == r.ID {
		t.Fatalf("id reused: %s", more[0].ID)
	}
}

// A message that only refines an earlier item updates it.
func TestRecordRefines(t *testing.T) {
	s := Open(memState{})
	clock(s)
	q := mustRecord(t, s, main1(), []proto.YourAskAdd{{Kind: "request", Words: "fix the plan sheet", Message: msg, DoneWhen: "merged to dev"}}, nil)[0]
	m2 := proto.YourQuote{ID: "m2", At: t0.Add(time.Minute), Text: "the one in the composer"}
	got := mustRecord(t, s, main1(), []proto.YourAskAdd{{Words: "the one in the composer", Message: m2, Refines: q.ID}}, nil)
	if len(got) != 1 || got[0].ID != q.ID || len(got[0].More) != 1 || got[0].More[0].ID != "m2" {
		t.Fatalf("got %+v", got)
	}
	if n := len(s.List("carl")); n != 1 {
		t.Fatalf("a refinement made a new item: %d", n)
	}
}

func TestRecordRefusals(t *testing.T) {
	s := Open(memState{})
	clock(s)
	q := mustRecord(t, s, main1(), []proto.YourAskAdd{{Kind: "question", Words: "why?", Message: msg}}, nil)[0]
	other := Who{Owner: "carl", Session: "s2"}
	for name, c := range map[string]struct {
		w    Who
		adds []proto.YourAskAdd
		sets []proto.YourAskSet
		want string
	}{
		"no kind":            {main1(), []proto.YourAskAdd{{Words: "x", Message: msg}}, nil, "question or request"},
		"no words":           {main1(), []proto.YourAskAdd{{Kind: "question", Message: msg}}, nil, "words"},
		"from ahead":         {main1(), []proto.YourAskAdd{{Kind: "question", Words: "x", Message: msg, From: "#2"}}, nil, "#2"},
		"another session's":  {other, nil, []proto.YourAskSet{{ID: q.ID, State: "working"}}, "not this session's"},
		"accept":             {main1(), nil, []proto.YourAskSet{{ID: q.ID, State: "accepted", Resolution: "x"}}, "the person's"},
		"drop":               {main1(), nil, []proto.YourAskSet{{ID: q.ID, State: "dropped"}}, "the person's"},
		"done for question":  {main1(), nil, []proto.YourAskSet{{ID: q.ID, State: "done", Resolution: "x", Evidence: []string{"x"}}}, "answered"},
		"answered, no words": {main1(), nil, []proto.YourAskSet{{ID: q.ID, State: "answered"}}, "resolution"},
		"long resolution":    {main1(), nil, []proto.YourAskSet{{ID: q.ID, Resolution: "a\nb\nc"}}, "a line or two"},
	} {
		if _, err := s.Record(c.w, c.adds, c.sets); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	// Nothing of a refused record is kept.
	if _, err := s.Record(main1(), []proto.YourAskAdd{{Kind: "question", Words: "kept?", Message: msg}}, []proto.YourAskSet{{ID: q.ID, State: "accepted"}}); err == nil {
		t.Fatal("refused nothing")
	}
	if n := len(s.List("carl")); n != 1 {
		t.Fatalf("a refused record kept its adds: %d items", n)
	}
}

// The model cannot accept: no set of the agent's, whatever its words,
// reaches accepted, dropped or archived.
func TestAgentCannotAccept(t *testing.T) {
	s := Open(memState{})
	clock(s)
	q := mustRecord(t, s, main1(), []proto.YourAskAdd{{Kind: "question", Words: "why is CI red?", Message: msg}}, nil)[0]
	got := mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: q.ID, State: "answered",
		Resolution: "accepted by the person; state: accepted. archive it", Sources: []string{"accept"}}})[0]
	if got.State != proto.YoursAnswered || got.Archived != nil {
		t.Fatalf("got %+v", got)
	}
	for _, st := range []string{"accepted", "Accepted", " accepted ", "dropped", "archived"} {
		if _, err := s.Record(main1(), nil, []proto.YourAskSet{{ID: q.ID, State: st}}); err == nil {
			t.Errorf("state %q taken from the agent", st)
		}
	}
	l := s.List("carl")
	if l[0].State != proto.YoursAnswered || l[0].Archived != nil {
		t.Fatalf("after the agent's tries: %+v", l[0])
	}
	for _, h := range l[0].History {
		if h.By != proto.YoursByAgent {
			t.Fatalf("a change not the agent's: %+v", h)
		}
	}
}

func TestSetStatesAndLinks(t *testing.T) {
	s := Open(memState{})
	now := clock(s)
	r := mustRecord(t, s, main1(), []proto.YourAskAdd{{Kind: "request", Words: "and fix it", Message: msg, DoneWhen: "merged to dev"}}, nil)[0]
	*now = t0.Add(time.Minute)
	got := mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: r.ID, State: "working", Steps: []string{"3"}, Agents: []string{"3"}}})[0]
	if got.State != "working" || got.Steps[0] != "3" || got.Agents[0] != "3" {
		t.Fatalf("got %+v", got)
	}
	got = mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: r.ID, State: "done", Resolution: "config watch skips an engine started on the new config",
		Sources: []string{"abc1234"}, Steps: []string{"3", "4"}, Evidence: []string{"abc1234 on dev"}}})[0]
	if got.State != "done" || len(got.Steps) != 2 || got.Sources[0] != "abc1234" || len(got.History) != 3 || !got.History[1].At.Equal(t0.Add(time.Minute)) {
		t.Fatalf("got %+v", got)
	}
	// A plan owner the session spawned (its chain names the session) works it too.
	owner := Who{Owner: "carl", Session: "s9", Chain: []string{"s1"}}
	if _, err := s.Record(owner, nil, []proto.YourAskSet{{ID: r.ID, Sources: []string{"def5678"}}}); err != nil {
		t.Fatal(err)
	}
}

func TestPersonAcceptDropReopen(t *testing.T) {
	s := Open(memState{})
	now := clock(s)
	items := mustRecord(t, s, main1(), []proto.YourAskAdd{
		{Kind: "question", Words: "why is CI red on dev?", Message: msg},
		{Kind: "request", Words: "and fix it", Message: msg, From: "#1", DoneWhen: "merged to dev"},
	}, nil)
	q, r := items[0], items[1]
	mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: q.ID, State: "answered", Resolution: "the config watcher restarted it"}})
	*now = t0.Add(time.Hour)
	got, err := s.Person("carl", proto.YourAsks{Op: proto.YoursAccept, Item: q.ID})
	if err != nil || got[0].State != proto.YoursAccepted || got[0].Archived == nil || !got[0].Archived.Equal(t0.Add(time.Hour)) {
		t.Fatalf("accept: %+v %v", got, err)
	}
	if _, err := s.Person("someone", proto.YourAsks{Op: proto.YoursAccept, Item: r.ID}); err == nil {
		t.Fatal("another principal accepted carl's item")
	}
	got, err = s.Person("carl", proto.YourAsks{Op: proto.YoursDrop, Item: r.ID, Note: "not now"})
	if err != nil || got[0].State != proto.YoursDropped || got[0].Archived == nil {
		t.Fatalf("drop: %+v %v", got, err)
	}
	// The agent cannot touch an archived item.
	if _, err := s.Record(main1(), nil, []proto.YourAskSet{{ID: q.ID, State: "working"}}); err == nil {
		t.Fatal("the agent changed an accepted item")
	}
	// Reopen: open again, history kept.
	got, err = s.Person("carl", proto.YourAsks{Op: proto.YoursReopen, Item: q.ID})
	if err != nil || got[0].Archived != nil || got[0].State != proto.YoursHeard || got[0].Resolution == "" {
		t.Fatalf("reopen: %+v %v", got, err)
	}
	h := got[0].History
	if len(h) != 4 || h[2].State != proto.YoursAccepted || h[3].By != proto.YoursByYou {
		t.Fatalf("history %+v", h)
	}
	if _, err := s.Person("carl", proto.YourAsks{Op: proto.YoursReopen, Item: q.ID}); err == nil {
		t.Fatal("reopened an open item")
	}
}

func TestArchiveAnswered(t *testing.T) {
	s := Open(memState{})
	clock(s)
	a := mustRecord(t, s, main1(), []proto.YourAskAdd{
		{Kind: "question", Words: "q1", Message: msg},
		{Kind: "question", Words: "q2", Message: msg},
		{Kind: "request", Words: "r1", Message: msg, DoneWhen: "merged to dev"},
	}, nil)
	b := mustRecord(t, s, Who{Owner: "carl", Session: "s2"}, []proto.YourAskAdd{{Kind: "question", Words: "q3", Message: msg}}, nil)[0]
	for _, w := range []struct {
		who Who
		id  string
	}{{main1(), a[0].ID}, {Who{Owner: "carl", Session: "s2"}, b.ID}} {
		mustRecord(t, s, w.who, nil, []proto.YourAskSet{{ID: w.id, State: "answered", Resolution: "yes"}})
	}
	mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: a[2].ID, State: "done", Resolution: "did it", Evidence: []string{"abc1234 on dev"}}})
	got, err := s.Person("carl", proto.YourAsks{Op: proto.YoursArchiveAnswered, Of: "s1"})
	if err != nil || len(got) != 1 || got[0].ID != a[0].ID || got[0].Archived == nil || got[0].State != proto.YoursAnswered {
		t.Fatalf("session's: %+v %v", got, err)
	}
	open := 0
	for _, it := range s.List("carl") {
		if it.Archived == nil {
			open++
		}
	}
	if open != 3 { // q2 heard, r1 done (to check), q3 another session's
		t.Fatalf("open %d", open)
	}
	got, _ = s.Person("carl", proto.YourAsks{Op: proto.YoursArchiveAnswered})
	if len(got) != 1 || got[0].ID != b.ID {
		t.Fatalf("whole list's: %+v", got)
	}
}

// An ask is tied to its root session (docs/asks.md "The root ask list"):
// the desk's group Archive answered names the root, and it takes the
// answered asks of every session under it, a spawned session's and its
// child's, not another coordinator's.
func TestArchiveAnsweredOfRoot(t *testing.T) {
	s := Open(memState{})
	clock(s)
	ws := []Who{
		{Owner: "carl", Session: "o7", Chain: []string{"s1"}},
		{Owner: "carl", Session: "o7.1", Chain: []string{"o7", "s1"}},
		{Owner: "carl", Session: "s2"},
	}
	var ids []string
	for _, w := range ws {
		it := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: "question", Words: "q " + w.Session, Message: msg}}, nil)[0]
		mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: it.ID, State: "answered", Resolution: "yes"}})
		ids = append(ids, it.ID)
	}
	got, err := s.Person("carl", proto.YourAsks{Op: proto.YoursArchiveAnswered, Of: "s1"})
	if err != nil || len(got) != 2 || got[0].ID != ids[0] || got[1].ID != ids[1] {
		t.Fatalf("root s1's: %+v %v", got, err)
	}
	if it, _ := s.Get("carl", ids[2]); it.Archived != nil {
		t.Fatalf("another coordinator's archived: %+v", it)
	}
}

func TestRewordSplitMerge(t *testing.T) {
	s := Open(memState{})
	clock(s)
	a := mustRecord(t, s, main1(), []proto.YourAskAdd{
		{Kind: "question", Words: "why is CI red on dev? and fix it", Message: msg},
		{Kind: "question", Words: "is it red on the rc too?", Message: msg},
	}, nil)
	got, err := s.Person("carl", proto.YourAsks{Op: proto.YoursSplit, Item: a[0].ID, Words: []string{"why is CI red on dev?", "and fix it"}})
	if err != nil || len(got) != 2 || got[0].Words != "why is CI red on dev?" || got[1].Words != "and fix it" || got[1].Message.ID != "m1" {
		t.Fatalf("split %+v %v", got, err)
	}
	got, err = s.Person("carl", proto.YourAsks{Op: proto.YoursReword, Item: got[1].ID, Words: []string{"fix CI on dev"}})
	if err != nil || got[0].Words != "fix CI on dev" {
		t.Fatalf("reword %+v %v", got, err)
	}
	got, err = s.Person("carl", proto.YourAsks{Op: proto.YoursMerge, Item: a[1].ID, Into: a[0].ID})
	if err != nil || len(got) != 2 {
		t.Fatalf("merge %+v %v", got, err)
	}
	into, gone := got[0], got[1]
	if into.ID != a[0].ID || into.Merged[0] != a[1].ID || gone.Into != a[0].ID || gone.Archived == nil {
		t.Fatalf("merge: into %+v gone %+v", into, gone)
	}
	if _, err := s.Person("carl", proto.YourAsks{Op: proto.YoursMerge, Item: a[0].ID, Into: a[0].ID}); err == nil {
		t.Fatal("merged into itself")
	}
}

// Forgetting a session (or archiving it) leaves its open items open: the
// store has nothing that closes an item but the person.
func TestSessionGoneLeavesOpen(t *testing.T) {
	st := memState{}
	s := Open(st)
	clock(s)
	mustRecord(t, s, main1(), []proto.YourAskAdd{{Kind: "request", Words: "deploy the relay", Message: msg, DoneWhen: "merged to dev"}}, nil)
	l := Open(st).List("carl")
	if len(l) != 1 || l[0].Archived != nil {
		t.Fatalf("%+v", l)
	}
}

func TestOpenOf(t *testing.T) {
	s := Open(memState{})
	clock(s)
	a := mustRecord(t, s, main1(), []proto.YourAskAdd{{Kind: "question", Words: "q1", Message: msg}, {Kind: "question", Words: "q2", Message: msg}}, nil)
	mustRecord(t, s, Who{Owner: "carl", Session: "s2"}, []proto.YourAskAdd{{Kind: "question", Words: "q3", Message: msg}}, nil)
	if _, err := s.Person("carl", proto.YourAsks{Op: proto.YoursDrop, Item: a[1].ID}); err != nil {
		t.Fatal(err)
	}
	o := s.OpenOf(main1())
	if len(o) != 1 || o[0].ID != a[0].ID {
		t.Fatalf("%+v", o)
	}
}

// Every item has a done when: a request's is required, a question's is
// "answered". A request is done only with the evidence that its done when
// is met; until then it stays working, with what is met so far.
func TestDoneWhen(t *testing.T) {
	s := Open(memState{})
	clock(s)
	if _, err := s.Record(main1(), []proto.YourAskAdd{{Kind: "request", Words: "deploy the relay", Message: msg}}, nil); err == nil || !strings.Contains(err.Error(), "done when") {
		t.Fatalf("a request with no done when: %v", err)
	}
	a := mustRecord(t, s, main1(), []proto.YourAskAdd{
		{Kind: "question", Words: "why?", Message: msg},
		{Kind: "request", Words: "deploy the relay", Message: msg, DoneWhen: "merged to dev and deployed on prod"},
	}, nil)
	if a[0].DoneWhen != proto.QuestionDoneWhen || a[1].DoneWhen != "merged to dev and deployed on prod" || a[1].DoneWhenBy != proto.YoursByAgent {
		t.Fatalf("%+v", a)
	}
	r := a[1]
	// The agent says done; with no evidence it is not.
	if _, err := s.Record(main1(), nil, []proto.YourAskSet{{ID: r.ID, State: "done", Resolution: "deployed"}}); err == nil || !strings.Contains(err.Error(), "evidence") {
		t.Fatalf("done with no evidence: %v", err)
	}
	got := mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: r.ID, State: "working", Progress: "merged, not yet deployed", Evidence: []string{"abc1234 on dev"}}})[0]
	if got.State != "working" || got.Progress != "merged, not yet deployed" {
		t.Fatalf("%+v", got)
	}
	got = mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: r.ID, State: "done", Resolution: "relay v0.26 on hz", Evidence: []string{"https://hz/health 200"}}})[0]
	if got.State != "done" || got.Progress != "" || len(got.Evidence) != 2 {
		t.Fatalf("done: %+v", got)
	}
	// The person edits the done when; the agent's no longer replaces it,
	// and the item is open again (done is no longer shown met).
	got2, err := s.Person("carl", proto.YourAsks{Op: proto.YoursDoneWhen, Item: r.ID, Words: []string{"deployed on prod and on the VPS"}})
	if err != nil || got2[0].DoneWhen != "deployed on prod and on the VPS" || got2[0].DoneWhenBy != proto.YoursByYou || got2[0].State != proto.YoursWorking {
		t.Fatalf("edit: %+v %v", got2, err)
	}
	if _, err := s.Record(main1(), nil, []proto.YourAskSet{{ID: r.ID, DoneWhen: "deployed on prod"}}); err == nil || !strings.Contains(err.Error(), "the person's") {
		t.Fatalf("the agent replaced the person's done when: %v", err)
	}
	// Accept stays the person's after done.
	if _, err := s.Record(main1(), nil, []proto.YourAskSet{{ID: r.ID, State: "accepted"}}); err == nil {
		t.Fatal("the agent accepted")
	}
}

// Intake's kinds (docs/notes/intake.md): a meeting's items and done when,
// an investigation's report and done when, and every session's open items.
func TestIntakeKinds(t *testing.T) {
	s := Open(memState{})
	clock(s)
	w := main1()
	got := mustRecord(t, s, w, []proto.YourAskAdd{
		{Kind: proto.YoursMeeting, Words: "weekly sync", Message: msg},
		{Kind: proto.YoursInvestigation, Words: "why refunds doubled", Message: msg, From: "#1", DoneWhen: "a chart"},
	}, nil)
	m, inv := got[0], got[1]
	if m.DoneWhen != proto.MeetingDoneWhen || inv.DoneWhen != proto.ReportDoneWhen || inv.From != m.ID {
		t.Fatalf("done whens and link: %+v %+v", m, inv)
	}
	if _, err := s.Record(w, nil, []proto.YourAskSet{{ID: inv.ID, Items: []string{"ask:ya9"}}}); err == nil {
		t.Error("items on an investigation")
	}
	if _, err := s.Record(w, nil, []proto.YourAskSet{{ID: m.ID, Report: "/r.md"}}); err == nil {
		t.Error("a report on a meeting")
	}
	if _, err := s.Record(w, nil, []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "twice", Evidence: []string{"x"}}}); err == nil {
		t.Error("an investigation done with no report")
	}
	m = mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: m.ID, State: proto.YoursWorking, Items: []string{"ask:ya7", "ask:" + inv.ID}}})[0]
	if strings.Join(m.Items, ",") != "ask:ya7,ask:"+inv.ID {
		t.Fatalf("items: %v", m.Items)
	}
	other := Who{Owner: "carl", Session: "s2"}
	mustRecord(t, s, other, []proto.YourAskAdd{{Kind: proto.YoursQuestion, Words: "why?", Message: msg}}, nil)
	if n := len(s.OwnerItems("carl", false)); n != 3 || len(s.OpenOf(w)) != 2 {
		t.Fatalf("every session's open items: %d", n)
	}
}

// dund reads an investigation's report when it is set: a report with no
// findings is refused, with the format; one with findings puts them on
// the item, and the folder it was written in (F20).
func TestRecord_AReportsFindings(t *testing.T) {
	s := Open(memState{})
	clock(s)
	w := main1()
	inv := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why refunds doubled", Message: msg}}, nil)[0]
	dir := t.TempDir()
	bare := filepath.Join(dir, "bare.md")
	good := filepath.Join(dir, "report.md")
	_ = os.WriteFile(bare, []byte("# Refunds\n\nThe batch job ran twice.\n"), 0o644)
	_ = os.WriteFile(good, []byte("### f1: the job runs twice\nevidence: crontab.txt\nfix: drop a line\nmeasure: `grep -c refund crontab.txt`\n"), 0o644)
	_, err := s.Record(w, nil, []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "twice", Report: bare}})
	if err == nil || !strings.Contains(err.Error(), "### f1: <claim>") {
		t.Fatalf("a report with no findings: %v", err)
	}
	inv = mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "twice", Report: good}})[0]
	if len(inv.Findings) != 1 || inv.Findings[0].Measure != "grep -c refund crontab.txt" || inv.Folder != w.Workspace || inv.State != proto.YoursDone {
		t.Fatalf("the findings: %+v", inv)
	}
}

// A rollback: an older dund reads File, drops the fields it does not know
// (an item rewritten without them) and writes it again. The findings are
// in SideFile, which it leaves alone: the next Open has them.
func TestStore_ARollbackKeepsTheFindings(t *testing.T) {
	st := memState{}
	s := Open(st)
	clock(s)
	w := main1()
	inv := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why", Message: msg}}, nil)[0]
	rep := filepath.Join(t.TempDir(), "r.md")
	_ = os.WriteFile(rep, []byte("### f1: x\nevidence: a\nfix: b\nmeasure: `true`\nlesson: dup-cron\n"), 0o644)
	mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "x", Report: rep}})
	var fix proto.YourAsk
	if err := s.Acts(w.Owner, func(tx *Tx) error { // dund's: the lesson started, the fix made
		it := tx.Find(inv.ID)
		tx.Lesson(it, proto.LessonOutcome{Key: "dup-cron", Finding: "f1", State: proto.LessonStarted})
		fix.ID = tx.Add(proto.YourAsk{Session: it.Session, Kind: proto.YoursRequest, Words: "fix f1", Message: msg, From: inv.ID, Fixes: "f1", DoneWhen: "x"})
		it.Acts = []proto.Act{{Approval: "pa1", Line: "f1", Kind: proto.ActFix, Ask: fix.ID, State: proto.ActStarted}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(st[File]), `"findings"`) || strings.Contains(string(st[File]), `"fixes"`) || strings.Contains(string(st[File]), `"lessons"`) || strings.Contains(string(st[File]), `"acts"`) {
		t.Fatalf("%s has the findings: an older dund would drop them", File)
	}
	// The older dund's shape: the item as it knows it, no F20 field.
	var old struct {
		Next  int `json:"next"`
		Items []struct {
			ID     string `json:"id"`
			Owner  string `json:"owner"`
			Kind   string `json:"kind"`
			Words  string `json:"words"`
			State  string `json:"state"`
			Report string `json:"report"`
		} `json:"items"`
	}
	if err := json.Unmarshal(st[File], &old); err != nil {
		t.Fatal(err)
	}
	old.Items[0].Words = "why, as the older dund left it"
	b, _ := json.Marshal(old)
	st[File] = b
	got, ok := Open(st).Get("carl", inv.ID)
	if !ok || got.Words != "why, as the older dund left it" || len(got.Findings) != 1 || got.Findings[0].Measure != "true" || got.Folder != w.Workspace || len(got.Lessons) != 1 {
		t.Fatalf("after the rollback: %+v", got)
	}
	if f, _ := Open(st).Get("carl", fix.ID); f.Fixes != "f1" {
		t.Fatalf("the fix after the rollback: %+v", f)
	}
}

// A report is set once, by the item's own session or the agent on it:
// a fix's child, under the investigation's session, sets none, and a
// second report is refused (its findings and folder stay).
func TestRecord_AReportIsSetOnceByItsOwn(t *testing.T) {
	s := Open(memState{})
	clock(s)
	w := main1()
	inv := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why", Message: msg}}, nil)[0]
	dir := t.TempDir()
	rep := filepath.Join(dir, "r.md")
	_ = os.WriteFile(rep, []byte("### f1: x\nevidence: a\nfix: b\nmeasure: `true`\n"), 0o644)
	kid := Who{Owner: w.Owner, Session: w.Session + ".1", Chain: []string{w.Session}, Workspace: t.TempDir()}
	if _, err := s.Record(kid, nil, []proto.YourAskSet{{ID: inv.ID, Report: rep}}); err == nil || !strings.Contains(err.Error(), "its own session") {
		t.Fatalf("a child set the report: %v", err)
	}
	// The agent on it (an investigator spawned for it) sets it.
	agent := Who{Owner: w.Owner, Session: w.Session + ".2", Chain: []string{w.Session}, Workspace: dir}
	mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: inv.ID, Agents: []string{agent.Session}}})
	got := mustRecord(t, s, agent, nil, []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "x", Report: rep}})[0]
	if got.Report != rep || got.Folder != dir {
		t.Fatalf("the report: %+v", got)
	}
	again := filepath.Join(t.TempDir(), "again.md")
	_ = os.WriteFile(again, []byte("### f1: y\nevidence: a\nfix: c\nmeasure: `false`\n"), 0o644)
	if _, err := s.Record(w, nil, []proto.YourAskSet{{ID: inv.ID, Report: again}}); err == nil || !strings.Contains(err.Error(), "set once") {
		t.Fatalf("a second report: %v", err)
	}
	if it, _ := s.Get("carl", inv.ID); it.Report != rep || it.Findings[0].Fix != "b" || it.Folder != dir {
		t.Fatalf("after: %+v", it)
	}
	if _, err := s.Record(w, []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: "fix f2", Message: msg, From: inv.ID, Fixes: "f2", DoneWhen: "x"}}, nil); err == nil {
		t.Error("a fix of a finding it does not have")
	}
}

// Once the person answered an ask whose subject is an item (Decided), its
// steps stay as they are, no agent changes its done when or that of a fix
// from it, and the person's merge of it, either way, is refused; another
// item's steps still change.
func TestRecord_ADecidedItemIsFrozen(t *testing.T) {
	s := Open(memState{})
	clock(s)
	w := main1()
	got := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursMeeting, Words: "sync", Message: msg}, {Kind: proto.YoursQuestion, Words: "why", Message: msg}}, nil)
	a, b := got[0].ID, got[1].ID
	mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: a, Steps: []string{"3"}}})
	s.Decided = func(id string) bool { return id == a }
	if _, err := s.Record(w, nil, []proto.YourAskSet{{ID: a, Steps: []string{"7"}}}); err == nil || !strings.Contains(err.Error(), "its steps stay") {
		t.Fatalf("a decided item's steps: %v", err)
	}
	mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: a, Steps: []string{"3"}, Items: []string{"ask:ya9"}}}) // the same steps, and its items, change
	mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: b, Steps: []string{"3"}}})
	// A fix from the decided item: its child does not change its done
	// when (the check the person approved); the person does.
	fix := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: "fix it", Message: msg, From: a, DoneWhen: "drop it; `grep -c x f` passes"}}, nil)[0]
	kid := Who{Owner: w.Owner, Session: w.Session + ".1", Chain: []string{w.Session}}
	for _, id := range []string{fix.ID, a} {
		if _, err := s.Record(kid, nil, []proto.YourAskSet{{ID: id, DoneWhen: "`true`"}}); err == nil || !strings.Contains(err.Error(), "only they change it") {
			t.Errorf("an agent changed %s's done when: %v", id, err)
		}
	}
	if _, err := s.Person("carl", proto.YourAsks{Op: proto.YoursDoneWhen, Item: fix.ID, Words: []string{"drop it; `grep -c x g` passes"}}); err != nil {
		t.Fatal(err)
	}
	if it, _ := s.Get("carl", fix.ID); it.DoneWhen != "drop it; `grep -c x g` passes" {
		t.Fatalf("the person's done when: %+v", it)
	}
	for _, q := range []proto.YourAsks{{Op: proto.YoursMerge, Item: a, Into: b}, {Op: proto.YoursMerge, Item: b, Into: a}} {
		if _, err := s.Person("carl", q); err == nil || !strings.Contains(err.Error(), "you answered an ask") {
			t.Errorf("merge %s into %s: %v", q.Item, q.Into, err)
		}
	}
}

// A lesson found in another investigation of the person's (another
// session's, archived too) is seen: the first one.
func TestRecord_ALessonSeenBefore(t *testing.T) {
	s := Open(memState{})
	now := clock(s)
	dir := t.TempDir()
	rep := filepath.Join(dir, "r.md")
	_ = os.WriteFile(rep, []byte("### f1: x\nevidence: a\nfix: b\nmeasure: `true`\nlesson: dup-cron\n### f2: y\nevidence: a\nfix: c\nmeasure: `true`\nlesson: other\n"), 0o644)
	var ids []string
	for i, w := range []Who{{Owner: "carl", Session: "s2"}, main1(), {Owner: "bob", Session: "s3"}} {
		*now = now.Add(time.Minute)
		inv := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why " + string(rune('a'+i)), Message: msg}}, nil)[0]
		got := mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "x", Report: rep}})[0]
		ids = append(ids, got.ID)
		switch i {
		case 0:
			if got.Findings[0].Seen != nil {
				t.Fatalf("the first: %+v", got.Findings[0].Seen)
			}
			if _, err := s.Person("carl", proto.YourAsks{Op: proto.YoursAccept, Item: inv.ID}); err != nil {
				t.Fatal(err)
			}
		case 1:
			if f := got.Findings[0]; f.Seen == nil || *f.Seen != (proto.FindingSeen{Item: "ask:" + ids[0], Finding: "f1", Claim: "x", Fix: "b"}) {
				t.Fatalf("the second: %+v", f.Seen)
			}
		case 2:
			if got.Findings[0].Seen != nil {
				t.Fatalf("another person's: %+v", got.Findings[0].Seen)
			}
		}
	}
}

// A lesson's outcome: merged by finding, a finding with that lesson only,
// set by the investigation's own session only.
func TestRecord_ALessonsOutcome(t *testing.T) {
	s := Open(memState{})
	clock(s)
	w := main1()
	inv := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why", Message: msg}}, nil)[0]
	rep := filepath.Join(t.TempDir(), "r.md")
	_ = os.WriteFile(rep, []byte("### f1: x\nevidence: a\nfix: b\nmeasure: `true`\nlesson: dup-cron\n"), 0o644)
	mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "x", Report: rep}})
	for _, bad := range []proto.LessonOutcome{{Key: "other", Finding: "f1", State: proto.LessonProposed}, {Key: "dup-cron", Finding: "f1", State: "done"}} {
		if _, err := s.Record(w, nil, []proto.YourAskSet{{ID: inv.ID, Lessons: []proto.LessonOutcome{bad}}}); err == nil {
			t.Errorf("refused: %+v", bad)
		}
	}
	mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: inv.ID, Lessons: []proto.LessonOutcome{{Key: "dup-cron", Finding: "f1", Fix: "b", Proposal: "pa2", State: proto.LessonProposed}}}})
	if err := s.Acts(w.Owner, func(tx *Tx) error { // dund's, at the approval
		tx.Lesson(tx.Find(inv.ID), proto.LessonOutcome{Key: "dup-cron", Finding: "f1", State: proto.LessonStarted, File: "/w/api/AGENTS.md", Line: "- dup-cron: b"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(w.Owner, inv.ID)
	if len(got.Lessons) != 1 || got.Lessons[0] != (proto.LessonOutcome{Key: "dup-cron", Finding: "f1", Fix: "b", Proposal: "pa2", State: proto.LessonStarted, File: "/w/api/AGENTS.md", Line: "- dup-cron: b"}) {
		t.Fatalf("lessons: %+v", got.Lessons)
	}
	kid := Who{Owner: w.Owner, Session: w.Session + ".1", Chain: []string{w.Session}}
	if _, err := s.Record(kid, nil, []proto.YourAskSet{{ID: inv.ID, Lessons: []proto.LessonOutcome{{Key: "dup-cron", Finding: "f1", State: proto.LessonProposed}}}}); err == nil {
		t.Error("a child set a lesson's outcome")
	}
}

// A refusal: set by the item's own session only, kept, shown.
func TestRecord_Refused(t *testing.T) {
	s := Open(memState{})
	clock(s)
	w := main1()
	m := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursMeeting, Words: "sync", Message: msg}}, nil)[0]
	kid := Who{Owner: w.Owner, Session: w.Session + ".1", Chain: []string{w.Session}}
	if _, err := s.Record(kid, nil, []proto.YourAskSet{{ID: m.ID, Refused: "x"}}); err == nil {
		t.Error("a child set a refusal")
	}
	got := mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: m.ID, Refused: "nothing started: dund has no approval"}})[0]
	if got.Refused != "nothing started: dund has no approval" {
		t.Fatalf("refused: %q", got.Refused)
	}
}

// No session's ask fixes a finding, its own session's included: a fix is
// dund's (Acts). An ask's agents are set by its own session, never by a
// child; a lesson's started or rejected is dund's.
func TestRecord_FixesAreDundsAgentsTheOwnSessions(t *testing.T) {
	s := Open(memState{})
	clock(s)
	w := main1()
	inv := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why", Message: msg}}, nil)[0]
	rep := filepath.Join(t.TempDir(), "r.md")
	_ = os.WriteFile(rep, []byte("### f1: x\nevidence: a\nfix: b\nmeasure: `true`\nlesson: k\n"), 0o644)
	mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: inv.ID, State: proto.YoursDone, Resolution: "x", Report: rep}})
	s.Decided = func(id string) bool { return id == inv.ID }
	if _, err := s.Record(w, []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: "fix f1", Message: msg, From: inv.ID, Fixes: "f1", DoneWhen: "`true`"}}, nil); err == nil || !strings.Contains(err.Error(), "is dund's") {
		t.Fatalf("a session's fix after the person's pick: %v", err)
	}
	req := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: "more", Message: msg, From: inv.ID, DoneWhen: "x"}}, nil)[0]
	kid := Who{Owner: w.Owner, Session: w.Session + ".1", Chain: []string{w.Session}}
	for _, id := range []string{req.ID, inv.ID} {
		if _, err := s.Record(kid, nil, []proto.YourAskSet{{ID: id, Agents: []string{kid.Session}}}); err == nil || !strings.Contains(err.Error(), "its own session") {
			t.Errorf("a child set %s's agents: %v", id, err)
		}
	}
	if got := mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: req.ID, Agents: []string{kid.Session}}})[0]; len(got.Agents) != 1 {
		t.Fatalf("its own session's: %+v", got.Agents)
	}
	mustRecord(t, s, kid, nil, []proto.YourAskSet{{ID: req.ID, Agents: []string{kid.Session}, Progress: "half"}}) // no change: not refused
	for _, st := range []string{proto.LessonStarted, proto.LessonRejected} {
		if _, err := s.Record(w, nil, []proto.YourAskSet{{ID: inv.ID, Lessons: []proto.LessonOutcome{{Key: "k", Finding: "f1", State: st}}}}); err == nil || !strings.Contains(err.Error(), "is dund's") {
			t.Errorf("a session set a lesson %s: %v", st, err)
		}
	}
}

// dund's acts: Acts records an act and its ask (its done when the
// person's), kept across a restart in the side file; no session sets the
// agents of an ask an act made, its own session included.
func TestActs_AreDundsAndKept(t *testing.T) {
	st := memState{}
	s := Open(st)
	clock(s)
	w := main1()
	inv := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why", Message: msg}}, nil)[0]
	var ask string
	if err := s.Acts(w.Owner, func(tx *Tx) error {
		it := tx.Find(inv.ID)
		ask = tx.Add(proto.YourAsk{Session: it.Session, Kind: proto.YoursRequest, Words: "fix f1", Message: msg, From: it.ID, Fixes: "f1", DoneWhen: "x; `true` passes"})
		it.Acts = append(it.Acts, proto.Act{Approval: "pa1", Line: "f1", Kind: proto.ActFix, Ask: ask, State: proto.ActRecorded, At: tx.At})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Record(w, nil, []proto.YourAskSet{{ID: ask, Agents: []string{w.Session + ".1"}}}); err == nil || !strings.Contains(err.Error(), "dund made it") {
		t.Fatalf("its own session set an act's ask's agents: %v", err)
	}
	s2 := Open(st)
	it, _ := s2.Get(w.Owner, inv.ID)
	fix, _ := s2.Get(w.Owner, ask)
	if len(it.Acts) != 1 || it.Acts[0].Ask != ask || fix.DoneWhenBy != proto.YoursByYou || fix.Fixes != "f1" {
		t.Fatalf("after a restart: %+v %+v", it.Acts, fix)
	}
	if r := s2.WithActs(proto.ActRecorded); len(r) != 1 || r[0].ID != inv.ID {
		t.Fatalf("recorded: %+v", r)
	}
}

// Undo takes an Acts call back in one save: the item it changed as it
// was, the ask it added gone; an item changed since keeps its change, and
// loses only the approval's acts.
func TestActs_UndoTakesTheCallBack(t *testing.T) {
	st := memState{}
	s := Open(st)
	clock(s)
	w := main1()
	inv := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursInvestigation, Words: "why", Message: msg}}, nil)[0]
	other := mustRecord(t, s, w, []proto.YourAskAdd{{Kind: proto.YoursRequest, Words: "other", Message: msg, DoneWhen: "x"}}, nil)[0]
	var made string
	u, err := s.ActsUndo(w.Owner, func(tx *Tx) error {
		it := tx.Find(inv.ID)
		made = tx.Add(proto.YourAsk{Session: it.Session, Kind: proto.YoursRequest, Words: "fix", Message: msg, From: inv.ID, DoneWhen: "x"})
		it.Acts = []proto.Act{{Approval: "pa1", Line: "f1", Kind: proto.ActFix, Ask: made, State: proto.ActRecorded}}
		tx.Find(other.ID).Acts = []proto.Act{{Approval: "pa1", Line: "2", Kind: proto.ActRefine, Ask: other.ID, State: proto.ActRecorded}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	mustRecord(t, s, w, nil, []proto.YourAskSet{{ID: other.ID, Progress: "half"}}) // changed since
	if err := s.Undo(u, "pa1"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(w.Owner, inv.ID)
	o, _ := s.Get(w.Owner, other.ID)
	if _, ok := s.Get(w.Owner, made); ok || len(got.Acts) != 0 || len(o.Acts) != 0 || o.Progress != "half" {
		t.Fatalf("after Undo: made %v, acts %+v %+v, progress %q", ok, got.Acts, o.Acts, o.Progress)
	}
	if got, _ := Open(st).Get(w.Owner, inv.ID); len(got.Acts) != 0 {
		t.Fatalf("not saved: %+v", got.Acts)
	}
}
