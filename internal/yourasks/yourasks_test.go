package yourasks

import (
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
		{Kind: "request", Words: "and fix it", Message: msg, From: "#1"},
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
	q := mustRecord(t, s, main1(), []proto.YourAskAdd{{Kind: "request", Words: "fix the plan sheet", Message: msg}}, nil)[0]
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
		"done for question":  {main1(), nil, []proto.YourAskSet{{ID: q.ID, State: "done", Resolution: "x"}}, "answered"},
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
	r := mustRecord(t, s, main1(), []proto.YourAskAdd{{Kind: "request", Words: "and fix it", Message: msg}}, nil)[0]
	*now = t0.Add(time.Minute)
	got := mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: r.ID, State: "working", Steps: []string{"3"}, Agents: []string{"3"}}})[0]
	if got.State != "working" || got.Steps[0] != "3" || got.Agents[0] != "3" {
		t.Fatalf("got %+v", got)
	}
	got = mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: r.ID, State: "done", Resolution: "config watch skips an engine started on the new config",
		Sources: []string{"abc1234"}, Steps: []string{"3", "4"}}})[0]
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
		{Kind: "request", Words: "and fix it", Message: msg, From: "#1"},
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
		{Kind: "request", Words: "r1", Message: msg},
	}, nil)
	b := mustRecord(t, s, Who{Owner: "carl", Session: "s2"}, []proto.YourAskAdd{{Kind: "question", Words: "q3", Message: msg}}, nil)[0]
	for _, w := range []struct {
		who Who
		id  string
	}{{main1(), a[0].ID}, {Who{Owner: "carl", Session: "s2"}, b.ID}} {
		mustRecord(t, s, w.who, nil, []proto.YourAskSet{{ID: w.id, State: "answered", Resolution: "yes"}})
	}
	mustRecord(t, s, main1(), nil, []proto.YourAskSet{{ID: a[2].ID, State: "done", Resolution: "did it"}})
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
	mustRecord(t, s, main1(), []proto.YourAskAdd{{Kind: "request", Words: "deploy the relay", Message: msg}}, nil)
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
