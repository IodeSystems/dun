package hostmodel

import (
	"slices"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// The desk's tests of its derivation (desk/src/asks/asks.test.ts), on the
// host: the same inputs, the same asks.

const (
	greet = "/home/sam/greet"
	site  = "/home/sam/site"
)

var t0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func row(id, cwd string, f func(*proto.ModelSession)) proto.ModelSession {
	r := proto.ModelSession{ID: id, Workspace: cwd, Agent: "dun", Updated: t0}
	if f != nil {
		f(&r)
	}
	return r
}

func steps(st ...string) []proto.OpenPlanStep {
	var out []proto.OpenPlanStep
	for i, s := range st {
		id := string(rune('1' + i))
		out = append(out, proto.OpenPlanStep{ID: id, Title: "step " + id, Status: s})
	}
	return out
}

func plan(session, cwd string, ss []proto.OpenPlanStep, f func(*proto.OpenPlan)) proto.OpenPlan {
	p := proto.OpenPlan{Session: session, Workspace: cwd, Steps: ss, Total: len(ss)}
	if f != nil {
		f(&p)
	}
	return p
}

func dundIn(in proto.ModelInput) map[string]proto.ModelInput {
	return map[string]proto.ModelInput{"dund": in}
}

// asks is the derived asks by title.
func asks(t *testing.T, recs []proto.Record) map[string]proto.Chat {
	t.Helper()
	out := map[string]proto.Chat{}
	for _, r := range recs {
		if r.Type != proto.RecChat {
			continue
		}
		c, err := r.Chat()
		if err != nil {
			t.Fatal(err)
		}
		if c.Ask != nil {
			out[c.Title] = *c
		}
	}
	return out
}

func TestAsksAreRootSessionsWithTheirChains(t *testing.T) {
	recs := Derive(dundIn(proto.ModelInput{Sessions: []proto.ModelSession{
		row("r1", greet, func(r *proto.ModelSession) { r.Title, r.Prompt = "Fix the release", "fix the release for friday" }),
		row("r1.2", greet, func(r *proto.ModelSession) {
			r.SpawnedBy, r.Title, r.State, r.Runs = "r1", "Check the readme", proto.SessionBusy, true
		}),
		row("o1", site, func(r *proto.ModelSession) { r.SpawnedBy, r.Title = "r1", "Write the site notes" }),
		row("r1.3", greet, func(r *proto.ModelSession) {
			r.Title = "a held sub-agent from an older source (no spawned_by): its id names its parent"
		}),
		row("r2", site, func(r *proto.ModelSession) { r.Title = "Tidy the site" }),
	}}), Options{})
	as := asks(t, recs)
	if len(as) != 2 {
		t.Fatalf("asks: %v", as)
	}
	fix := as["Fix the release"]
	got := slices.Sorted(slices.Values(fix.Ask.Tree))
	if !slices.Equal(got, []string{"o1", "r1", "r1.2", "r1.3"}) {
		t.Fatalf("tree %v", got)
	}
	if fix.Cwd != greet || as["Tidy the site"].Cwd != site {
		t.Fatalf("contexts: %q %q", fix.Cwd, as["Tidy the site"].Cwd)
	}
	if fix.Light.Subs != proto.RunWorking {
		t.Fatalf("a sub-agent runs: %+v", fix.Light)
	}
	if parentOf("abc.4", "") != "abc" || parentOf("abc", "") != "" || parentOf("abc.4", "o9") != "o9" || parentOf("o1", proto.PlanOwnerOf) != "" {
		t.Fatal("parentOf")
	}
}

// A dun session the gateway started with dun_subproject: dund runs it and
// knows no starter (dund's SpawnedBy means a plan owner); the gateway's row
// names it (its log header). The merged row puts it under the starter's ask
// (docs/notes/stream-children.md, phase a), whichever source comes first.
func TestAStarterOnlyTheGatewayKnowsNestsTheStream(t *testing.T) {
	in := map[string]proto.ModelInput{
		"dund": {Sessions: []proto.ModelSession{
			row("r1", greet, func(r *proto.ModelSession) { r.Title, r.Runs = "Fix the login bug", true }),
			row("s1", greet+"/api/fix-login", func(r *proto.ModelSession) { r.Runs, r.State = true, proto.SessionBusy }),
		}},
		"gateway": {Sessions: []proto.ModelSession{
			row("r1", greet, nil),
			row("s1", greet+"/api/fix-login", func(r *proto.ModelSession) { r.Title, r.SpawnedBy = "fix-login", "r1" }),
		}},
	}
	as := asks(t, Derive(in, Options{}))
	if len(as) != 1 || !slices.Equal(as["Fix the login bug"].Ask.Tree, []string{"r1", "s1"}) {
		t.Fatalf("asks: %+v", as)
	}
	if l := as["Fix the login bug"].Light; l.Subs != proto.RunWorking {
		t.Fatalf("the stream works: %+v", l)
	}
	// Without the gateway's word (a gateway from before), it is an ask of its own.
	delete(in, "gateway")
	if as := asks(t, Derive(in, Options{})); len(as) != 2 {
		t.Fatalf("no starter recorded: %+v", as)
	}
}

func TestAPlanOwnerKnownOnlyFromItsPlanIsADescendant(t *testing.T) {
	recs := Derive(dundIn(proto.ModelInput{
		Sessions: []proto.ModelSession{row("r1", greet, func(r *proto.ModelSession) { r.Title = "Ship" })},
		Listing: proto.PlanListing{Plans: []proto.OpenPlan{plan("o9", site, []proto.OpenPlanStep{{ID: "1", Title: "Notes", Status: "doing"}},
			func(p *proto.OpenPlan) { p.SpawnedBy = "r1" })}},
	}), Options{})
	as := asks(t, recs)
	if len(as) != 1 || !slices.Equal(as["Ship"].Ask.Tree, []string{"r1", "o9"}) {
		t.Fatalf("%+v", as)
	}
	if as["Ship"].Ask.State != proto.AskWorking {
		t.Fatalf("its owner's step is doing: %+v", as["Ship"].Ask)
	}
}

func TestAsksStateFromWhatExists(t *testing.T) {
	prop := proto.StepAsk{ID: "p1", Session: "a", Step: "2", Kind: proto.AskApprove, Question: "Save the note?", Artifacts: []proto.Artifact{{Text: "hi", Name: "note.md"}}}
	recs := Derive(dundIn(proto.ModelInput{
		Sessions: []proto.ModelSession{
			row("a", greet, func(r *proto.ModelSession) { r.Title = "A" }),
			row("b", greet, func(r *proto.ModelSession) { r.Title = "B" }),
			row("c", greet, func(r *proto.ModelSession) { r.Title, r.State, r.Runs = "C", proto.SessionBusy, true }),
			row("d", greet, func(r *proto.ModelSession) { r.Title, r.Archived = "D", &proto.ChatClosed{Reason: "done", At: t0} }),
			row("e", greet, func(r *proto.ModelSession) { r.Title = "E" }),
			row("f", greet, func(r *proto.ModelSession) { r.Title, r.Last = "F", "It is done." }),
			row("g", greet, func(r *proto.ModelSession) { r.Title = "G" }),
			row("g.1", site, func(r *proto.ModelSession) { r.SpawnedBy, r.State, r.Runs = "g", proto.SessionBusy, true }),
		},
		Listing: proto.PlanListing{
			Plans: []proto.OpenPlan{plan("a", greet, steps("done", "blocked"), nil), plan("b", greet, steps("done", "doing", "todo"), nil)},
			Asks:  []proto.StepAsk{prop},
		},
		Yours: []proto.YourAsk{{ID: "y1", Session: "e", Words: "is it done?", State: proto.YoursAnswered}},
	}), Options{})
	by := asks(t, recs)
	check := func(title, state, signal, need string) {
		t.Helper()
		v := by[title].Ask
		if v == nil || v.State != state || (signal != "*" && v.Signal != signal) || (need != "*" && v.Need != need) {
			t.Errorf("%s: %+v, want %s %q %q", title, v, state, signal, need)
		}
	}
	check("A", proto.AskNeeds, "Step 2 of 2 · step 2", "approve")
	check("B", proto.AskWorking, "Step 2 of 3 · step 2", "")
	check("C", proto.AskPlanning, "*", "")
	check("D", proto.AskDone, "*", "")
	check("E", proto.AskNeeds, "*", "check")
	check("F", proto.AskDone, "It is done.", "")
	check("G", proto.AskWorking, "*", "") // a sub-agent runs
	if v := by["A"].Ask; !slices.Equal(v.Needs, []string{"q:p1"}) {
		t.Errorf("A's needs: %v", v.Needs)
	}
	if by["A"].Light.Outcome != proto.OutBlockedYou {
		t.Errorf("A's light: %+v", by["A"].Light)
	}
	var q *proto.Question
	for _, r := range recs {
		if r.ID == "q:p1" {
			q, _ = r.Question()
			if r.Owner != proto.AgentPrincipal("a") {
				t.Errorf("owner %+v", r.Owner)
			}
		}
	}
	if q == nil || q.Size != proto.SizeReview || q.State != proto.QOpen || q.Task != "a#2" || q.Asking.Chat != "a" || q.Ask == nil {
		t.Fatalf("the proposal as a question: %+v", q)
	}
}

func TestAWithdrawnProposalIsNeverANeed(t *testing.T) {
	w := proto.StepAsk{ID: "pa1", Session: "a", Step: "1", Kind: proto.AskApprove, Question: "Post it?", Status: proto.ProposalWithdrawn,
		Artifacts: []proto.Artifact{{Text: "Friday.", Name: "post"}},
		Edits:     []proto.ProposalEdit{{ID: "pa1", Session: "a", Step: "1", Kind: "withdrawn", Version: 1, By: "person", At: "2026-12-22T10:00:00Z", Reason: "the team does not need the post"}}}
	for _, withPlan := range []bool{true, false} {
		in := proto.ModelInput{Sessions: []proto.ModelSession{row("a", greet, func(r *proto.ModelSession) { r.Title = "A" })}, Listing: proto.PlanListing{Closed: []proto.StepAsk{w}}}
		if withPlan {
			in.Listing.Plans = []proto.OpenPlan{plan("a", greet, []proto.OpenPlanStep{{ID: "1", Title: "Proposal: post for #team", Status: "dropped"}}, nil)}
		}
		recs := Derive(dundIn(in), Options{})
		a := asks(t, recs)["A"]
		if a.Ask.State == proto.AskNeeds || len(a.Ask.Needs) != 0 {
			t.Fatalf("plan %v: %+v", withPlan, a.Ask)
		}
		found := false
		for _, r := range recs {
			if r.ID == "q:pa1" {
				q, _ := r.Question()
				found = q.State == proto.QWithdrawn && len(q.Answers) == 1 && q.Answers[0].By.IsPerson() && q.Answers[0].Note == "the team does not need the post"
			}
		}
		if !found {
			t.Fatalf("plan %v: the withdrawn question is kept, with its withdrawal", withPlan)
		}
	}
}

// A question its agent closed (plansvc.DecidedFor) is in the decision
// log as decided for the person: its state decided, its answer the
// agent's account, by the agent; never a need.
func TestAQuestionItsAgentClosedIsDecided(t *testing.T) {
	d := proto.StepAsk{ID: "pa2", Session: "a", Step: "2", Kind: proto.AskChoose, Question: "Cards or a list?", Status: proto.AskDecided,
		Account: "cards on wide screens, a list on narrow ones", At: "2026-12-24T10:00:00Z"}
	in := proto.ModelInput{Sessions: []proto.ModelSession{row("a", greet, func(r *proto.ModelSession) { r.Title = "A" })}, Listing: proto.PlanListing{Closed: []proto.StepAsk{d}}}
	recs := Derive(dundIn(in), Options{})
	if a := asks(t, recs)["A"]; a.Ask.State == proto.AskNeeds || len(a.Ask.Needs) != 0 {
		t.Fatalf("a decided question is never a need: %+v", a.Ask)
	}
	for _, r := range recs {
		if r.ID == "q:pa2" {
			q, _ := r.Question()
			if q.State != proto.QDecided || q.Size != proto.SizeDecided || len(q.Answers) != 1 || q.Answers[0].Answer != d.Account || q.Answers[0].By != proto.AgentPrincipal("a") {
				t.Fatalf("decided for the person, the account its answer: %+v", q)
			}
			return
		}
	}
	t.Fatal("the decided question is kept")
}

func TestAFinishedPlanKeepsItsStepsOnADoneAsk(t *testing.T) {
	fin := plan("a", greet, []proto.OpenPlanStep{{ID: "1", Title: "Draft", Status: "done", Files: []string{"draft.md"}}, {ID: "2", Title: "Proposal: post for #team", Status: "dropped"}},
		func(p *proto.OpenPlan) { p.Closed = 2 })
	recs := Derive(dundIn(proto.ModelInput{
		Sessions: []proto.ModelSession{row("a", greet, func(r *proto.ModelSession) { r.Title, r.Last = "A", "Dropped the post." })},
		Listing:  proto.PlanListing{Finished: []proto.OpenPlan{fin}},
	}), Options{})
	a := asks(t, recs)["A"]
	if a.Ask.State != proto.AskDone || len(a.Ask.Needs) != 0 || a.Plan != "plan:a" || a.Light.Outcome != proto.OutDone {
		t.Fatalf("%+v %+v", a.Ask, a.Light)
	}
	var marks []string
	for _, r := range recs {
		if r.Type == proto.RecTask {
			tk, _ := r.Task()
			marks = append(marks, tk.Title+":"+tk.Mark)
		}
		if r.ID == "file:"+greet+"/draft.md" {
			b, _ := r.ArtifactBody()
			if b.Title != "draft.md" || b.Task != "a#1" {
				t.Fatalf("file: %+v", b)
			}
		}
	}
	if !slices.Equal(marks, []string{"Draft:done", "Proposal: post for #team:dropped"}) {
		t.Fatalf("marks %v", marks)
	}
}

func TestADescendantWaitingMakesItsAskNeedThePerson(t *testing.T) {
	q := proto.StepAsk{ID: "q1", Session: "o1", Step: "1", Kind: proto.AskClarify, Question: "Which page?"}
	as := asks(t, Derive(dundIn(proto.ModelInput{
		Sessions: []proto.ModelSession{row("r1", greet, func(r *proto.ModelSession) { r.Title = "Ship" }), row("o1", site, func(r *proto.ModelSession) { r.SpawnedBy = "r1" })},
		Listing:  proto.PlanListing{Asks: []proto.StepAsk{q}},
	}), Options{}))
	if len(as) != 1 || as["Ship"].Ask.State != proto.AskNeeds || as["Ship"].Ask.Need != "answer" {
		t.Fatalf("%+v", as)
	}
}

// An ask that waits on a session (owner first: To set) is not the
// person's: its tree does not need them, and its step is no need either.
func TestAnAskWaitingOnASessionNeedsNoOne(t *testing.T) {
	q := proto.StepAsk{ID: "q1", Session: "o1", Step: "1", Kind: proto.AskClarify, Question: "Which page?", To: "r1"}
	p := plan("o1", site, []proto.OpenPlanStep{{ID: "1", Title: "Which page", Status: "blocked", BlockedBy: "you"}}, nil)
	as := asks(t, Derive(dundIn(proto.ModelInput{
		Sessions: []proto.ModelSession{row("r1", greet, func(r *proto.ModelSession) { r.Title = "Ship" }), row("o1", site, func(r *proto.ModelSession) { r.SpawnedBy = "r1" })},
		Listing:  proto.PlanListing{Asks: []proto.StepAsk{q}, Plans: []proto.OpenPlan{p}},
	}), Options{}))
	if a, ok := as["Ship"]; !ok || a.Ask.State == proto.AskNeeds || len(a.Ask.Needs) != 0 {
		t.Fatalf("%+v", as)
	}
}

func TestTitlesAnAskByItsFirstWordsWhileItsTitleIsItsFolder(t *testing.T) {
	as := asks(t, Derive(dundIn(proto.ModelInput{Sessions: []proto.ModelSession{
		row("n1", greet, func(r *proto.ModelSession) { r.Title, r.Prompt = "greet", "which recipes are missing?" }),
	}}), Options{}))
	if _, ok := as["which recipes are missing?"]; !ok {
		t.Fatalf("%v", as)
	}
	as = asks(t, Derive(dundIn(proto.ModelInput{Sessions: []proto.ModelSession{row("n2", greet, func(r *proto.ModelSession) { r.Title, r.State, r.Runs = "greet", proto.SessionBusy, true })}}), Options{}))
	if _, ok := as["greet"]; !ok {
		t.Fatalf("no words yet (a turn runs on its first message): the folder's name: %v", as)
	}
}

// The gateway's own tasks (agents that are not dun) come in as a second
// source and are asks like dund's; a row of one session in both sources
// merges, and the source that runs it says its run state.
func TestTheGatewaysTasksAreASecondSource(t *testing.T) {
	recs := Derive(map[string]proto.ModelInput{
		"dund": {Sessions: []proto.ModelSession{row("d1", greet, func(r *proto.ModelSession) { r.State, r.Runs = proto.SessionIdle, true })}},
		"gateway": {
			Sessions: []proto.ModelSession{
				row("d1", greet, func(r *proto.ModelSession) { r.Title, r.Activity, r.OpenID = "Fix the login", "working", "acp-9" }), // lagging: dund says idle
				row("owner-1", site, func(r *proto.ModelSession) { r.Agent, r.Title, r.Activity = "claude", "Review the site", "working" }),
			},
			Listing: proto.PlanListing{Plans: []proto.OpenPlan{plan("owner-1", site, steps("doing"), nil)}},
		},
	}, Options{})
	as := asks(t, recs)
	if a := as["Fix the login"]; a.Ask == nil || a.Ask.State != proto.AskDone || a.OpenID != "acp-9" {
		t.Fatalf("dund runs d1 and says idle: %+v", a)
	}
	g := as["Review the site"]
	if g.Ask == nil || g.Ask.State != proto.AskWorking || g.Agent != "claude" {
		t.Fatalf("the gateway's task: %+v", g)
	}
	for _, r := range recs {
		if r.ID == "owner-1" && r.Source != "gateway" {
			t.Fatalf("source %q", r.Source)
		}
	}
}

// Two rules the sandbox's measurement found (docs/notes/asks-latency.md): a
// session nothing was asked in is no ask yet (it was drawn done, then
// planning), and a turn that runs on after its plan finished is working,
// not planning (needs, planning, done became needs, working, done).
func TestNoAskBeforeItsFirstMessageAndWorkingAfterItsPlan(t *testing.T) {
	as := asks(t, Derive(dundIn(proto.ModelInput{Sessions: []proto.ModelSession{
		row("n1", greet, func(r *proto.ModelSession) { r.State, r.Runs, r.Title = proto.SessionIdle, true, "greet" }),
		row("n2", site, func(r *proto.ModelSession) { r.State, r.Runs, r.Title = proto.SessionBusy, true, "Busy" }),
	}}), Options{}))
	if len(as) != 1 || as["Busy"].Ask.State != proto.AskPlanning {
		t.Fatalf("only the asked one, planning: %+v", as)
	}
	fin := plan("a", greet, steps("done"), func(p *proto.OpenPlan) { p.Closed = 1 })
	as = asks(t, Derive(dundIn(proto.ModelInput{
		Sessions: []proto.ModelSession{row("a", greet, func(r *proto.ModelSession) { r.Title, r.State, r.Runs = "A", proto.SessionBusy, true })},
		Listing:  proto.PlanListing{Finished: []proto.OpenPlan{fin}},
	}), Options{}))
	if as["A"].Ask.State != proto.AskWorking {
		t.Fatalf("%+v", as["A"].Ask)
	}
}

// Two-source empty ask: dund's idle Runs row and the gateway's held
// (Live) row for a session/new never written. The gateway row carries
// only what modelSource builds for an empty log (model.go: Title, Prompt
// and Last empty; Attached with livePatch's idle activity). The merged
// row must still be no ask. Control for the reload leak: if this fails,
// the merge, not a producer, defeats notAsked.
func TestNoAskForEmptySessionTwoSources(t *testing.T) {
	as := asks(t, Derive(map[string]proto.ModelInput{
		"dund": {Sessions: []proto.ModelSession{
			row("n1", greet, func(r *proto.ModelSession) { r.State, r.Runs = proto.SessionIdle, true }),
		}},
		"gateway": {Sessions: []proto.ModelSession{
			row("n1", greet, func(r *proto.ModelSession) { r.Attached, r.Activity = true, "your-turn" }),
		}},
	}, Options{}))
	if len(as) != 0 {
		t.Fatalf("empty session from two sources drew an ask: %+v", as)
	}
}

// A chat is loading while its content is not in (docs/model.md "Pending
// and loading"): its engine starting, or an ask's chat that has worked
// (a plan) while no source has its words yet and the source that reads
// logs does not list it. Its title meanwhile is titleOf's, unchanged; once
// the words come it is loaded, the same record.
func TestDeriveLoading(t *testing.T) {
	stateOf := func(recs []proto.Record, id string) string {
		for _, r := range recs {
			if r.ID == id {
				return r.State
			}
		}
		t.Fatalf("no record %s", id)
		return ""
	}
	starting := Derive(dundIn(proto.ModelInput{Sessions: []proto.ModelSession{row("s1", greet, func(r *proto.ModelSession) {
		r.Runs, r.Starting, r.Prompt = true, true, "fix the login"
	})}}), Options{})
	if stateOf(starting, "s1") != proto.RecLoading {
		t.Fatal("a chat starting is loading")
	}
	pl := proto.PlanListing{Plans: []proto.OpenPlan{plan("s1", greet, steps("doing"), func(p *proto.OpenPlan) { p.Goal = "Login fixed" })}}
	unread := map[string]proto.ModelInput{
		"dund":    {Sessions: []proto.ModelSession{row("s1", greet, func(r *proto.ModelSession) { r.Runs = true })}, Listing: pl},
		"gateway": {Sessions: []proto.ModelSession{row("s2", greet, func(r *proto.ModelSession) { r.Prompt = "other" })}},
	}
	recs := Derive(unread, Options{})
	if stateOf(recs, "s1") != proto.RecLoading {
		t.Fatal("an ask whose words are not in, with a log reader that has not read it, is loading")
	}
	if c := asks(t, recs)["Login fixed"]; c.Ask == nil {
		t.Fatalf("titled as ever meanwhile (titleOf): %v", asks(t, recs))
	}
	alone := Derive(map[string]proto.ModelInput{"dund": unread["dund"]}, Options{})
	if stateOf(alone, "s1") != "" {
		t.Fatal("with no other source, nothing will load it: not loading")
	}
	gw := unread["gateway"]
	gw.Sessions = append(gw.Sessions, row("s1", greet, func(r *proto.ModelSession) { r.Prompt = "fix the login" }))
	unread["gateway"] = gw
	if stateOf(Derive(unread, Options{}), "s1") != "" {
		t.Fatal("its words in: loaded")
	}
}

// A running task's record carries its clock (docs/product.md "Every task is
// time-boxed"): the desk shows its time against its box from it.
func TestATaskCarriesItsClock(t *testing.T) {
	ss := steps("doing", "todo")
	ss[0].Started, ss[0].BoxAt = "2026-12-21T10:00:00Z", "2026-12-21T10:20:00Z"
	recs := Derive(dundIn(proto.ModelInput{
		Sessions: []proto.ModelSession{row("a", greet, func(r *proto.ModelSession) { r.Title, r.State, r.Runs = "A", proto.SessionBusy, true })},
		Listing:  proto.PlanListing{Plans: []proto.OpenPlan{plan("a", greet, ss, nil)}},
	}), Options{})
	n := 0
	for _, r := range recs {
		if r.Type != proto.RecTask {
			continue
		}
		task, err := r.Task()
		if err != nil {
			t.Fatal(err)
		}
		n++
		switch task.Step {
		case "1":
			if task.Started != ss[0].Started || task.BoxAt != ss[0].BoxAt {
				t.Errorf("the running task: %+v", task)
			}
		case "2":
			if task.Started != "" || task.BoxAt != "" {
				t.Errorf("a todo task has no clock: %+v", task)
			}
		}
	}
	if n != 2 {
		t.Fatalf("tasks: %d", n)
	}
}

// The side bar's facts (proto.Chat Attached, Cost, Line, Activity, Next,
// Loops) are the gateway source's: an attached session's come whole from
// the source that has it attached, over dund's row of it; a session not
// attached says none; a loop lands on the chat it names, attached or not,
// and one that names no chat is in no record.
func TestTheSideBarsFactsAreOnTheChats(t *testing.T) {
	at := t0.Add(time.Hour)
	next := &proto.Firing{From: "gateway", At: at, Every: "10m", Prompt: "check CI"}
	in := map[string]proto.ModelInput{
		"dund": {Sessions: []proto.ModelSession{
			row("s1", greet, func(r *proto.ModelSession) { r.Title, r.Runs, r.State = "Fix the login", true, proto.SessionIdle }),
			row("s2", site, func(r *proto.ModelSession) { r.Title, r.Runs = "Tidy the site", true }),
		}},
		"gateway": {
			Sessions: []proto.ModelSession{
				row("s1", greet, func(r *proto.ModelSession) {
					r.Attached, r.Cost, r.Line, r.Activity, r.Next = true, &proto.ChatCost{Amount: 1.84, Currency: "USD", Estimate: true}, "Running the e2e suite", "stopped", next
				}),
				row("s2", site, nil),
			},
			Loops: []proto.ModelLoop{
				{Session: "s1", ChatLoop: proto.ChatLoop{Firing: *next, Left: 3}},
				{Session: "s2", ChatLoop: proto.ChatLoop{Firing: proto.Firing{From: "dund", Idle: true, Every: "self", Prompt: "watch CI"}, ID: 5, Name: "watch CI"}},
				{Session: "nobody", ChatLoop: proto.ChatLoop{Firing: proto.Firing{From: "dund", At: at}, ID: 6}},
			},
		},
	}
	chats := map[string]proto.Chat{}
	for _, r := range Derive(in, Options{}) {
		if r.Type == proto.RecChat {
			c, err := r.Chat()
			if err != nil {
				t.Fatal(err)
			}
			chats[r.ID] = *c
		}
		if r.ID == "nobody" {
			t.Fatalf("a loop made a record: %+v", r)
		}
	}
	s1 := chats["s1"]
	if !s1.Attached || s1.Cost == nil || s1.Cost.Amount != 1.84 || !s1.Cost.Estimate || s1.Line != "Running the e2e suite" || s1.Activity != "stopped" ||
		s1.Next == nil || !s1.Next.At.Equal(at) || len(s1.Loops) != 1 || s1.Loops[0].Left != 3 || s1.Loops[0].Prompt != "check CI" {
		t.Fatalf("the attached chat: %+v", s1)
	}
	s2 := chats["s2"]
	if s2.Attached || s2.Cost != nil || s2.Line != "" || s2.Activity != "" || s2.Next != nil {
		t.Fatalf("a chat not attached says no facts: %+v", s2)
	}
	if len(s2.Loops) != 1 || s2.Loops[0].ID != 5 || !s2.Loops[0].Idle || s2.Loops[0].Every != "self" {
		t.Fatalf("a loop of a chat not attached: %+v", s2.Loops)
	}
	// A gateway from before puts none of it: the chats are as they were.
	gw := in["gateway"]
	gw.Loops = nil
	gw.Sessions[0] = row("s1", greet, nil)
	in["gateway"] = gw
	for _, r := range Derive(in, Options{}) {
		if c, _ := r.Chat(); r.Type == proto.RecChat && (c.Attached || c.Loops != nil || c.Cost != nil) {
			t.Fatalf("no facts from an older gateway: %s %+v", r.ID, c)
		}
	}
}

// A row a source puts only for the side bar's facts or a loop
// (FactsOnly) makes a chat record and no ask; another source's row of the
// same session, not FactsOnly, decides as before.
func TestAFactsOnlyRowIsAChatAndNoAsk(t *testing.T) {
	facts := func(r *proto.ModelSession) {
		r.FactsOnly, r.Attached, r.Activity, r.Line = true, true, "working", "Reviewing the diff"
	}
	in := map[string]proto.ModelInput{"gateway": {Sessions: []proto.ModelSession{row("fake:rev", greet, facts)}}}
	recs := Derive(in, Options{})
	if len(asks(t, recs)) != 0 {
		t.Fatalf("a FactsOnly row made an ask: %+v", asks(t, recs))
	}
	var c *proto.Chat
	for _, r := range recs {
		if r.ID == "fake:rev" {
			c, _ = r.Chat()
		}
	}
	if c == nil || !c.Attached || c.Line != "Reviewing the diff" || c.Activity != "working" {
		t.Fatalf("its chat: %+v", c)
	}
	// dund lists it as an ask: an ask still, with the facts.
	in["dund"] = proto.ModelInput{Sessions: []proto.ModelSession{row("fake:rev", greet, func(r *proto.ModelSession) { r.Title, r.Prompt = "Review it", "review the diff" })}}
	as := asks(t, Derive(in, Options{}))
	if a, ok := as["Review it"]; !ok || !a.Attached || a.Line != "Reviewing the diff" {
		t.Fatalf("another source's row decides: %+v", as)
	}
}

// A reply that asks nothing of the person needs no one (docs/asks.md "Only
// what needs tracking is an item", Carl 2026-12-28): a chat that greeted
// and was answered, with no item, is done with no need; a refinement folded
// into its item is one need, not two; a researched ask, done, needs the
// person's check.
func TestAReplyThatAsksNothingNeedsNoOne(t *testing.T) {
	done := func(id, session, words string, more ...string) proto.YourAsk {
		y := proto.YourAsk{ID: id, Session: session, Kind: proto.YoursRequest, Words: words, State: proto.YoursDone, Resolution: "done", Evidence: []string{"abc123"}}
		for _, m := range more {
			y.More = append(y.More, proto.YourQuote{Text: m})
		}
		return y
	}
	recs := Derive(dundIn(proto.ModelInput{
		Sessions: []proto.ModelSession{
			row("hi", greet, func(r *proto.ModelSession) {
				r.Title, r.Prompt, r.Last = "Hi", "hello, how are you", "I'm well. What are we working on?"
			}),
			row("page", site, func(r *proto.ModelSession) { r.Title, r.Prompt, r.Last = "Page", "build the page", "smaller" }),
			row("slow", greet, func(r *proto.ModelSession) {
				r.Title, r.Prompt, r.Last = "Slow", "research why dund startup is slow and report", "the report"
			}),
		},
		Yours: []proto.YourAsk{
			done("ya1", "page", "build the page", "make the header smaller"),
			done("ya2", "slow", "research why dund startup is slow and report"),
		},
	}), Options{})
	by := asks(t, recs)
	if v := by["Hi"].Ask; v == nil || v.State != proto.AskDone || len(v.Needs) != 0 || v.Need != "" {
		t.Errorf("hello, how are you: %+v", v)
	}
	if v := by["Page"].Ask; v == nil || v.State != proto.AskNeeds || len(v.Needs) != 1 || v.Need != "check" {
		t.Errorf("the refined ask: %+v", v)
	}
	if v := by["Slow"].Ask; v == nil || v.State != proto.AskNeeds || len(v.Needs) != 1 || v.Need != "check" {
		t.Errorf("the research ask: %+v", v)
	}
}

// A child dund says is done (it reported, or its step ended it) lights
// done; one whose engine runs again does not, whatever its Done says.
func TestAChildThatReportedLightsDone(t *testing.T) {
	in := map[string]proto.ModelInput{
		"dund": {Sessions: []proto.ModelSession{
			row("r1", greet, func(r *proto.ModelSession) { r.Title, r.Runs = "Ship", true }),
			row("c1", greet, func(r *proto.ModelSession) { r.SpawnedBy, r.Runs, r.Done = "r1", true, true }),
			row("c2", greet, func(r *proto.ModelSession) {
				r.SpawnedBy, r.Runs, r.Done, r.State = "r1", true, true, proto.SessionBusy
			}),
			row("c3", greet, func(r *proto.ModelSession) { r.SpawnedBy, r.Runs = "r1", true }),
		}},
		"gateway": {Sessions: []proto.ModelSession{row("c1", greet, nil)}},
	}
	lights := map[string]proto.Light{}
	for _, r := range Derive(in, Options{}) {
		if r.Type != proto.RecChat {
			continue
		}
		c, err := r.Chat()
		if err != nil {
			t.Fatal(err)
		}
		lights[r.ID] = c.Light
	}
	if lights["c1"].Outcome != proto.OutDone {
		t.Errorf("c1 reported: %+v", lights["c1"])
	}
	if lights["c2"].Outcome == proto.OutDone {
		t.Errorf("c2 runs again: %+v", lights["c2"])
	}
	if lights["c3"].Outcome != "" {
		t.Errorf("c3 is idle: %+v", lights["c3"])
	}
}
