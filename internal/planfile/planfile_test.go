package planfile

import (
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
)

const good = Header + `# Plan: ship it

## 1 [x] read the code
effort: low
done when: the entry points are listed
account: main.go and server.go

Notes about the code.

## 2 [>] write the fix
effort: high
needs: 1
done when: go test ./... passes
rules: workspace

` + "```" + `
## not a heading, in a fence
` + "```" + `

## 3 [-] old idea
done when: never
reason: superseded by 4

## 4 [ ] new idea
needs: 2
done when: the demo runs
replaces: 3
`

func TestParse_Good(t *testing.T) {
	g, probs := Parse(good)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", Problems(probs))
	}
	if len(g.Nodes) != 4 || g.Goal != "ship it" {
		t.Fatalf("nodes %d goal %q", len(g.Nodes), g.Goal)
	}
	n := g.Get("2")
	if n.Effort != "high" || strings.Join(n.Needs, ",") != "1" || Rules(n) != "workspace" || !strings.Contains(n.Details, "not a heading") {
		t.Errorf("step 2: %+v", n)
	}
	if d := Doing(g); len(d) != 1 || d[0].ID != "2" {
		t.Errorf("doing: %v", d)
	}
}

// The canonical text round-trips: Markdown(Parse(Markdown)) is the same.
func TestRoundTrip(t *testing.T) {
	g, _ := Parse(good)
	once := Markdown(g)
	if once != good {
		t.Errorf("not canonical:\n--- got\n%s\n--- want\n%s", once, good)
	}
	h, probs := Parse(once)
	if len(probs) > 0 || Markdown(h) != once {
		t.Errorf("second round: %v\n%s", probs, Markdown(h))
	}
	// A hand-written plan with " · " fields, rules among them.
	hand := "# Plan: x\n\n## 1 [ ] a\neffort: low · rules: workspace · done when: ok\n\nbody\n"
	h1, probs := Parse(hand)
	if len(probs) > 0 || Rules(h1.Get("1")) != "workspace" || h1.Get("1").DoneWhen != "ok" {
		t.Fatalf("hand: %v %+v", probs, h1.Get("1"))
	}
	h2, _ := Parse(Markdown(h1))
	if Markdown(h1) != Markdown(h2) {
		t.Errorf("not stable:\n%s\n%s", Markdown(h1), Markdown(h2))
	}
	if empty := Markdown(&taskgraph.Graph{}); empty != Header+"# Plan:\n" {
		t.Errorf("empty: %q", empty)
	}
	if g, probs := Parse(Header + "# Plan:\n"); len(probs) > 0 || len(g.Nodes) != 0 {
		t.Errorf("empty parse: %v", probs)
	}
}

func TestCheck_Rules(t *testing.T) {
	base := Header + "# Plan: g\n\n"
	for _, c := range []struct {
		name, text, want string
	}{
		{"duplicate id", "## 1 [ ] a\ndone when: x\n\n## 1 [ ] b\ndone when: y\n", "line 18: step 1 id is used twice"},
		{"need missing", "## 1 [ ] a\nneeds: 9\ndone when: x\n", "step 1 needs 9, which is not a step"},
		{"cycle", "## 1 [ ] a\nneeds: 2\ndone when: x\n\n## 2 [ ] b\nneeds: 1\ndone when: y\n", "a cycle"},
		{"done when", "## 1 [ ] a\neffort: low\n", "line 15: step 1 needs done when"},
		{"account", "## 1 [x] a\ndone when: x\n", "step 1 is done and needs an account"},
		{"block reason", "## 1 [!] a\ndone when: x\n", "step 1 is blocked and needs a reason"},
		{"drop reason", "## 1 [-] a\ndone when: x\n", "step 1 is dropped and needs a reason"},
		{"replaces", "## 1 [ ] a\ndone when: x\nreplaces: 7\n", "step 1 replaces 7, which is not a step"},
		{"effort", "## 1 [ ] a\neffort: huge\ndone when: x\n", "huge"},
		{"box", "## 1 [?] a\ndone when: x\n", "box"},
		{"rules", "## 1 [ ] a\ndone when: x\nrules: all\n", `line 17: step 1 rules "all"`},
		{"field", "## 1 [ ] a\ndone when: x\ncolour: me\n", `is not a field`},
	} {
		_, err := Check(nil, base+c.text)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), Form) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	// Every problem at once.
	_, err := Check(nil, base+"## 1 [x] a\n\n## 2 [!] b\nneeds: 5\n")
	if probs, _ := err.(Problems); len(probs) < 4 {
		t.Errorf("want every problem, got %v", err)
	}
}

// A text is checked against the stored graph and merged into it: no step
// deleted; owner, closed time and meta kept from the store.
func TestCheck_AgainstStore(t *testing.T) {
	stored, _ := Parse(Header + "# Plan: g\n\n## 1 [x] a\ndone when: x\naccount: did\n\n## 2 [ ] b\ndone when: y\n")
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	stored.Get("1").ClosedAt, stored.Get("1").ClosedBy, stored.Get("1").Owner = at, "m", "agent:1"
	stored.Get("2").Meta = map[string]string{"k": "v"}
	stored.Seq = 7
	if _, err := Check(stored, Header+"# Plan: g\n\n## 1 [x] a\ndone when: x\naccount: did\n"); err == nil || !strings.Contains(err.Error(), "step 2 is gone") {
		t.Errorf("deletion: %v", err)
	}
	g, err := Check(stored, Header+"# Plan: g\n\n## 1 [x] a renamed\nowner: child 1\ndone when: x\naccount: did\n\n## 2 [-] b\ndone when: y\nreason: no\nrules: workspace\n")
	if err != nil {
		t.Fatal(err)
	}
	n1, n2 := g.Get("1"), g.Get("2")
	if n1.Title != "a renamed" || !n1.ClosedAt.Equal(at) || n1.ClosedBy != "m" || n1.Owner != "child 1" || g.Seq != 7 {
		t.Errorf("1: %+v seq %d", n1, g.Seq)
	}
	if n2.ClosedAt.IsZero() || n2.Meta["k"] != "v" || Rules(n2) != "workspace" {
		t.Errorf("2: %+v", n2)
	}
}

func TestOps(t *testing.T) {
	g := &taskgraph.Graph{Goal: "goal"}
	n, err := Add(g, "first", "low", nil, "it runs", "", "body text")
	if err != nil || n.ID != "1" {
		t.Fatalf("add: %v %v", n, err)
	}
	if _, err := Add(g, "second", "medium", []string{"1"}, "it passes", "check it", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(g, "bad", "low", []string{"9"}, "x", "", ""); err == nil || strings.Contains(err.Error(), "node") {
		t.Errorf("bad need: %v", err)
	}
	if err := SetStatus(g, "2", taskgraph.Doing, ""); err == nil || !strings.Contains(err.Error(), "step 2 cannot start") {
		t.Errorf("start before need: %v", err)
	}
	if err := SetStatus(g, "1", taskgraph.Doing, ""); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(g, "1", taskgraph.Done, ""); err == nil {
		t.Error("done without account")
	}
	if err := SetStatus(g, "1", taskgraph.Done, "ran it"); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(g, "2", taskgraph.Blocked, "waiting on a key"); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(g, "2", taskgraph.Doing, ""); err != nil {
		t.Fatalf("restart a blocked step: %v", err)
	}
	if _, err := Check(nil, Markdown(g)); err != nil {
		t.Errorf("ops made an invalid plan: %v\n%s", err, Markdown(g))
	}
	if sh := Show(g); !strings.Contains(sh, "1 [x] first") || !strings.Contains(sh, "2 [>] second · effort: medium · needs: 1") {
		t.Errorf("show:\n%s", sh)
	}
	if s := Section(g, "1"); !strings.HasPrefix(s, "## 1 [x] first\neffort: low\ndone when: it runs\naccount: ran it\n\nbody text") {
		t.Errorf("section: %q", s)
	}
}

// A blocked step closes in one act: the close passes through todo and
// the block's reason is gone, with the account kept. A close with no
// account is refused and the step stays blocked.
func TestSetStatus_ClosesABlockedStepInOneAct(t *testing.T) {
	g := &taskgraph.Graph{Goal: "goal"}
	if _, err := Add(g, "first", "low", nil, "it runs", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := Add(g, "second", "low", nil, "it runs", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(g, "1", taskgraph.Blocked, "waiting on a key"); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(g, "1", taskgraph.Done, "ran it"); err != nil {
		t.Fatalf("close a blocked step: %v", err)
	}
	n := g.Get("1")
	if n.Status != taskgraph.Done || n.Account != "ran it" || n.Why != "" {
		t.Errorf("closed step: status %s account %q why %q", n.Status, n.Account, n.Why)
	}
	if err := SetStatus(g, "2", taskgraph.Blocked, "waiting on a key"); err != nil {
		t.Fatal(err)
	}
	if err := SetStatus(g, "2", taskgraph.Done, ""); err == nil {
		t.Fatal("closed a blocked step with no account")
	}
	n = g.Get("2")
	if n.Status != taskgraph.Blocked || n.Why != "waiting on a key" {
		t.Errorf("refused close unblocked the step: status %s why %q", n.Status, n.Why)
	}
}

// Free text between "# Plan:" and the first step is the preamble: not a
// problem, kept, and written back after the goal.
func TestPreamble(t *testing.T) {
	text := Header + "# Plan: fix it\n\nThe bug: a race in the cache.\n\nRepro: go test -race ./cache\n\n## 1 [ ] repro\ndone when: the race shows\n"
	g, pre, err := CheckPreamble(nil, text)
	if err != nil {
		t.Fatal(err)
	}
	if pre != "The bug: a race in the cache.\n\nRepro: go test -race ./cache" {
		t.Errorf("preamble %q", pre)
	}
	if len(g.Nodes) != 1 || g.Goal != "fix it" {
		t.Errorf("graph %+v", g)
	}
	md := MarkdownWith(g, pre)
	if !strings.Contains(md, "# Plan: fix it\n\nThe bug: a race in the cache.\n\nRepro: go test -race ./cache\n\n## 1 [ ] repro\n") {
		t.Errorf("written back:\n%s", md)
	}
	if g2, pre2, err := CheckPreamble(g, md); err != nil || pre2 != pre || len(g2.Nodes) != 1 {
		t.Errorf("round trip: %v %q", err, pre2)
	}
	// No steps yet: the preamble after the goal.
	if md := MarkdownWith(&taskgraph.Graph{Goal: "g"}, "notes"); !strings.HasSuffix(md, "# Plan: g\n\nnotes\n") {
		t.Errorf("no steps:\n%s", md)
	}
	// A broken step heading is still a problem, not preamble.
	if _, _, err := CheckPreamble(nil, "# Plan: x\n\n## 1 [?] bad\ndone when: y\n"); err == nil || !strings.Contains(err.Error(), "box not known") {
		t.Errorf("broken heading: %v", err)
	}
}

// Next: plan order, needs done, not a child's, not one already started.
func TestNext(t *testing.T) {
	g := &taskgraph.Graph{}
	for _, n := range []taskgraph.Node{
		{Title: "a", DoneWhen: "x"},
		{Title: "b", DoneWhen: "x", Needs: []string{"1"}},
		{Title: "c", DoneWhen: "x"},
		{Title: "d", DoneWhen: "x"},
	} {
		if _, err := g.Add(n); err != nil {
			t.Fatal(err)
		}
	}
	if n := Next(g); n == nil || n.ID != "1" {
		t.Fatalf("first: %+v", n)
	}
	_ = g.SetStatus("1", taskgraph.Doing, "")
	if n := Next(g); n == nil || n.ID != "3" {
		t.Errorf("1 doing, 2 needs it: %+v", n)
	}
	g.Get("3").Owner = "child 1"
	if n := Next(g); n == nil || n.ID != "4" {
		t.Errorf("3 a child's: %+v", n)
	}
	_ = g.SetStatus("1", taskgraph.Done, "ok")
	if n := Next(g); n == nil || n.ID != "2" {
		t.Errorf("1 done: %+v", n)
	}
	for _, id := range []string{"2", "4"} {
		_ = g.SetStatus(id, taskgraph.Doing, "")
	}
	if n := Next(g); n != nil {
		t.Errorf("none ready: %+v", n)
	}
}

// The effort scale (USER 2026-12-01; <tier>-low N.1, Carl 2026-12-09):
// words and integers are the tier, a decimal also the level; the plan file
// takes it, and refuses the rest with the scale's words.
func TestParseEffort_Scale(t *testing.T) {
	for in, want := range map[string]struct {
		tier string
		frac int
	}{
		"": {"", -1}, "low": {"low", 5}, " High ": {"high", 5}, "medium": {"medium", 5}, "1": {"low", -1}, "2": {"medium", -1}, "3": {"high", -1},
		"1.0": {"low", 0}, "2.5": {"medium", 5}, "3.9": {"high", 9}, "lowest": {"low", 0}, "highest": {"high", 9},
		"medium-low": {"medium", 1}, "low-low": {"low", 1}, "low-high": {"low", 9}, "high-high": {"high", 9}, "high-medium": {"high", 5},
	} {
		tier, frac, err := ParseEffort(in)
		if err != nil || tier != want.tier || frac != want.frac {
			t.Errorf("%q: %q %d %v", in, tier, frac, err)
		}
	}
	for _, bad := range []string{"0", "4", "0.5", "4.0", "2.55", "2.", ".5", "huge", "xhigh", "minimal", "none", "1,5", "low-", "mid-low"} {
		if _, _, err := ParseEffort(bad); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
	ok := "## 1 [ ] a\neffort: 2.5\ndone when: x\n\n## 2 [ ] b\neffort: 3\ndone when: x\n\n## 3 [ ] c\neffort: low-high\ndone when: x\n"
	if _, probs := Parse(ok); len(probs) != 0 {
		t.Errorf("scale refused: %v", probs)
	}
	_, probs := Parse("## 1 [ ] a\neffort: 4.2\ndone when: x\n")
	if len(probs) != 1 || !strings.Contains(Problems(probs).Error(), "want "+EffortScaleWords) {
		t.Errorf("4.2: %v", probs)
	}
}

// The main session keeps its effort as the scale writes it: a word as its
// point (USER 2026-12-01); PointName names the picker's points.
func TestCanonEffort(t *testing.T) {
	for in, want := range map[string]string{"medium": "2.5", "HIGH-HIGH": "3.9", "lowest": "1.0", "2": "2", "1.5": "1.5", "": ""} {
		if got, err := CanonEffort(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"xhigh", "4", "2.55"} {
		if _, err := CanonEffort(bad); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
	if len(MainPoints) > 10 {
		t.Errorf("%d points: the ACP option lists at most 10 with default", len(MainPoints))
	}
	for _, p := range MainPoints {
		if v, err := CanonEffort(p.Name); err != nil || v != p.Value || PointName(v) != p.Name {
			t.Errorf("%+v: %q %v", p, v, err)
		}
	}
	if PointName("2.7") != "" {
		t.Error("2.7 named")
	}
}

// A blocked step's blocker is a field, not words in its reason: blocked by
// and ready when (also written blocked_by and ready_when, which dunctl
// refused as unknown) are read, written back, shown by plan show, and only
// "you" is the person (i_1m9y3x3xp65t1qjcac5hfs).
func TestBlockerFields(t *testing.T) {
	text := "# Plan: ship\n\n## 1 [!] review\neffort: low · done when: `true`\nreason: his review\nblocked_by: vranovaz · ready_when: he approves\n\n## 2 [!] pick a host\neffort: low · done when: `true`\nreason: which host?\nblocked by: you\n"
	g, probs := Parse(text)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	if BlockedBy(g.Get("1")) != "vranovaz" || ReadyWhen(g.Get("1")) != "he approves" || g.Get("1").Why != "his review" {
		t.Fatalf("step 1: %+v", g.Get("1"))
	}
	md := Markdown(g)
	if !strings.Contains(md, "blocked by: vranovaz\nready when: he approves") {
		t.Fatalf("written back:\n%s", md)
	}
	again, probs := Parse(md)
	if len(probs) > 0 || BlockedBy(again.Get("2")) != "you" {
		t.Fatalf("round trip: %v %+v", probs, again.Get("2"))
	}
	if show := Show(g); !strings.Contains(show, "1 [!] review · effort: low · blocked by: vranovaz · ready when: he approves · reason: his review") {
		t.Fatalf("show:\n%s", show)
	}
	if !OnPerson("you") || !OnPerson(" User ") || OnPerson("vranovaz") || OnPerson("step 2") || OnPerson("") {
		t.Fatal("OnPerson")
	}
}

// worked by is dun's closing-worker field: read as worked_by or worked
// by, written back, and kept when a text edit drops the line.
func TestWorkedByField(t *testing.T) {
	text := "# Plan: ship\n\n## 1 [x] a\ndone when: `true`\naccount: done\nworked_by: child 3\n\n## 2 [x] b\ndone when: `true`\naccount: done\nworked by: child kid1\n"
	g, probs := Parse(text)
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	if WorkedBy(g.Get("1")) != "child 3" || WorkedBy(g.Get("2")) != "child kid1" {
		t.Fatalf("parsed: %q %q", WorkedBy(g.Get("1")), WorkedBy(g.Get("2")))
	}
	md := Markdown(g)
	if !strings.Contains(md, "worked by: child 3") || !strings.Contains(md, "worked by: child kid1") {
		t.Fatalf("written back:\n%s", md)
	}
	dropped := strings.ReplaceAll(md, "worked by: child 3\n", "")
	kept, err := Check(g, dropped)
	if err != nil {
		t.Fatalf("check without the line: %v", err)
	}
	if WorkedBy(kept.Get("1")) != "child 3" {
		t.Fatalf("dropped line not kept: %q", WorkedBy(kept.Get("1")))
	}
}
