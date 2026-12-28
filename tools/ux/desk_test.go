package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// A desk walk's sizes are pixels, a phone's to a monitor's; none is a
// laptop's 1440×900.
func TestWalkSizes_Desk(t *testing.T) {
	got, err := walkSizes(walk{Kind: "desk", Sizes: []string{"390x844", "1440x900"}}, nil)
	if err != nil || !reflect.DeepEqual(got, []size{{390, 844}, {1440, 900}}) {
		t.Fatalf("got %v %v", got, err)
	}
	if got, err := walkSizes(walk{Kind: "desk"}, nil); err != nil || !reflect.DeepEqual(got, []size{{1440, 900}}) {
		t.Fatalf("none: got %v %v", got, err)
	}
	if _, err := walkSizes(walk{Kind: "desk", Sizes: []string{"48x24"}}, nil); err == nil {
		t.Error("a terminal's size accepted for the desk")
	}
	if _, err := walkSizes(walk{Sizes: []string{"390x844"}}, nil); err == nil {
		t.Error("a phone's pixels accepted for the terminal")
	}
}

// The desk's session, in order: the person's request makes the main
// agent ask with dunctl ask (its briefing whole), the call's result gets
// a reply, the discussion answers, and the person's answer resumes main.
func TestDeskReply_TheAsksWalk(t *testing.T) {
	tools := []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"bash"}}`)}
	req := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Get greet ready for Friday's release")}}
	_, call, args := cannedCall(req)
	var a struct{ Command string }
	if call != "bash" || json.Unmarshal([]byte(args), &a) != nil || !strings.HasPrefix(a.Command, "dunctl ask ") ||
		!strings.Contains(a.Command, "--recommend") || !strings.Contains(a.Command, "--why") {
		t.Fatalf("the request: call %q args %s", call, args)
	}
	req.Messages = append(req.Messages, msg("assistant", ""), msg("tool", "Added as step 1 of your plan: …"))
	if reply, call, _ := cannedCall(req); call != "" || reply != deskAsked {
		t.Fatalf("after the call: %q %q", reply, call)
	}
	// The discussion's brief quotes the request: it must not ask again.
	disc := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Discuss one item with the person: … Get greet ready for Friday's release …")}}
	if reply, call, _ := cannedCall(disc); call != "" || reply != deskReady {
		t.Fatalf("the discussion's brief: %q %q", reply, call)
	}
	disc.Messages = append(disc.Messages, msg("assistant", deskReady), msg("user", "What will the team see each way?"))
	if reply, _, _ := cannedCall(disc); reply != deskDiscussed {
		t.Fatalf("the discussion: %q", reply)
	}
	for _, wake := range []string{`[dun] step 1 ("Which greeting…") answered by you` + "\nyou chose \"Keep it as it is\"",
		`[plan ask] step 1 ("Which greeting…"): you chose "Keep it as it is".`} {
		if reply, _, _ := cannedCall(chatRequest{Tools: tools, Messages: append(req.Messages, msg("user", wake))}); reply != deskKept {
			t.Fatalf("the answer %q: %q", wake, reply)
		}
	}
}

// A desk run's brief describes the screen it was walked on and names only
// its own step files; its marks come from the walk's result.
func TestAssemble_DeskBrief(t *testing.T) {
	dir := t.TempDir()
	run := filepath.Join(dir, "run")
	if err := os.Mkdir(run, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	walkPath := filepath.Join(dir, "w.json")
	write(walkPath, `{"name":"desk-w","kind":"desk","sizes":["390x844","1440x900"],"steps":[{"id":"first","promise":"p"}]}`)
	write(filepath.Join(dir, "s.md"), "scenario")
	write(filepath.Join(run, "harness-walk.json"), `{"ok":true,"steps":[{"id":"first","ok":true,"did":["tapped \"Start\""]}],`+
		`"marks":[{"n":1,"label":"first","png":"01-first.png","txt":"01-first.txt"}]}`)
	write(filepath.Join(run, "01-first.png"), "png")
	write(filepath.Join(run, "01-first.txt"), "screen")
	write(filepath.Join(run, "harness-gateway.log"), "log")
	if err := runAssemble([]string{"-walk", walkPath, "-scenario", filepath.Join(dir, "s.md"), "-run", run,
		"-result", filepath.Join(run, "harness-walk.json"), "-size", "390x844"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(run, "BRIEF.md"))
	brief := string(b)
	if !strings.Contains(brief, "Your phone's browser, 390 by 844") || strings.Contains(brief, "terminal") {
		t.Errorf("brief does not describe the phone:\n%s", brief)
	}
	if strings.Contains(brief, "harness-") {
		t.Errorf("brief names a harness file:\n%s", brief)
	}
	txt, _ := os.ReadFile(filepath.Join(run, "01-first.txt"))
	if !strings.HasPrefix(string(txt), "STEP 01 — first\nYou did this to get here: tapped \"Start\"\n") {
		t.Errorf("step header: %q", txt)
	}
	var rf runFile
	if err := readJSON(filepath.Join(run, "run.json"), &rf); err != nil || !strings.HasPrefix(rf.Screen, "a phone, 390×844") || rf.Terminal != "" {
		t.Errorf("run.json screen %q terminal %q %v", rf.Screen, rf.Terminal, err)
	}
}

// The other desk walks' flows (deskflows.go): each request starts its
// own, and each turn after it follows from the last message.
func TestDeskFlows(t *testing.T) {
	tools := []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"bash"}}`), json.RawMessage(`{"type":"function","function":{"name":"write"}}`)}
	cmdOf := func(args string) string {
		var a struct{ Command string }
		_ = json.Unmarshal([]byte(args), &a)
		return a.Command
	}
	step := func(ms ...json.RawMessage) (string, string, string) {
		return cannedCall(chatRequest{Tools: tools, Messages: ms})
	}
	// Proposals: propose, then revise on a rejection, then save the approved one.
	req := msg("user", "Write the release note for Friday")
	if _, call, args := step(req); call != "bash" || !strings.HasPrefix(cmdOf(args), "dunctl propose ") || !strings.Contains(cmdOf(args), "--risks") {
		t.Fatalf("propose: %s %s", call, args)
	}
	added := msg("tool", "Added as step 1 of your plan: your proposal, [!] blocked by you")
	if r, _, _ := step(req, msg("assistant", ""), added); r != propAsked {
		t.Fatalf("proposed: %q", r)
	}
	rej := msg("user", `[dun] step 1 ("x") rejected by you`+"\nyou rejected proposal pa1 (x): say it is quiet.")
	if _, call, args := step(req, added, rej); call != "bash" || !strings.Contains(cmdOf(args), "quiet release") {
		t.Fatalf("revise: %s %s", call, args)
	}
	if r, _, _ := step(req, added, rej, msg("tool", "Added as step 2 of your plan: your proposal")); r != propRevisedS {
		t.Fatalf("revised: %q", r)
	}
	appr := msg("user", `[dun] step 2 ("x") approved by you`)
	if _, call, _ := step(req, rej, appr); call != "write" {
		t.Fatalf("save: %s", call)
	}
	if r, _, _ := step(req, rej, appr, msg("tool", "Wrote release-note.md")); r != propSaved {
		t.Fatalf("saved: %q", r)
	}
	// Its discussion answers about the greeting, and reports at the end.
	disc := msg("user", "Discuss one item with the person: your parent's proposal … release-note.md …")
	if r, _, _ := step(disc, msg("user", "Does it say anything about the greeting?")); r != propAnswer {
		t.Fatalf("discussion: %q", r)
	}
	// Plans: import, close 1, write the changelog, close 2, wait; close 3 on the answer.
	// The system prompt names the notice ("answered by you") before any answer.
	sys := msg("system", `A notice reads [dun] step N ("Q") answered by you.`)
	p := msg("user", "Plan Friday's release and work through it")
	if _, call, args := step(sys, p); call != "bash" || !strings.Contains(cmdOf(args), "dunctl plan import") || !strings.Contains(cmdOf(args), "ask: Which version") {
		t.Fatalf("plan: %s %s", call, args)
	}
	imp := msg("tool", "Imported 3 step(s) from the plan")
	w1 := msg("tool", "Wrote the plan /home/sam/.dun/acp/x/plan.md. Ready: 2.")
	w2 := msg("tool", "Wrote /home/sam/greet/CHANGELOG.md")
	for i, c := range []struct {
		ms   []json.RawMessage
		want string // the call's path or the reply
	}{
		{[]json.RawMessage{sys, p, imp}, "$DUN_PLAN"},
		{[]json.RawMessage{sys, p, imp, w1}, "CHANGELOG.md"},
		{[]json.RawMessage{sys, p, imp, w1, w2}, "$DUN_PLAN"},
		{[]json.RawMessage{sys, p, imp, w1, w2, w1}, planWaiting},
		{[]json.RawMessage{sys, p, imp, w1, w2, w1, msg("user", `[dun] step 3 ("Which version should Friday's release be?") answered by you`+"\nyou chose \"v1.1.0\".")}, "$DUN_PLAN"},
	} {
		r, _, args := step(c.ms...)
		var a struct{ Path string }
		_ = json.Unmarshal([]byte(args), &a)
		if r != c.want && a.Path != c.want {
			t.Errorf("plans %d: reply %q path %q, want %q", i, r, a.Path, c.want)
		}
	}
	// Sub-agents: a plan with a sub step, then the child started; the child works slowly, then reports.
	s := msg("user", "Have someone check the README and go.mod while I look at the code")
	if _, _, args := step(s); !strings.Contains(cmdOf(args), "agent: sub") {
		t.Fatalf("sub plan: %s", args)
	}
	if _, _, args := step(s, imp); cmdOf(args) != subRun {
		t.Fatalf("run: %s", args)
	}
	// The child's report closes step 1, then the person is told.
	report := msg("user", "[notification] step 1: child 1 done after 21s: "+subReport)
	if _, call, args := step(s, imp, report); call != "write" || !strings.Contains(args, `"section":"1"`) || !strings.Contains(args, "[x]") {
		t.Fatalf("close step 1: %s %s", call, args)
	}
	if r, _, _ := step(s, imp, report, msg("tool", "Wrote the plan /home/sam/.dun/acp/x/plan.md.")); r != subDone {
		t.Fatalf("after closing: %q", r)
	}
	child := msg("user", "Work step 1 of your parent's plan:\n\n## 1 [>] Check the README and go.mod")
	if _, _, args := step(child); !strings.Contains(cmdOf(args), "sleep") {
		t.Fatalf("child: %s", args)
	}
	// Artifacts: a plan with its page, then an answer about it.
	a := msg("user", "Keep a page of what goes out on Friday")
	if _, _, args := step(a); !strings.Contains(cmdOf(args), "artifact: "+artFile) {
		t.Fatalf("artifact plan: %s", args)
	}
}

// The site flow (first the Asks view's walk): the site ask imports a plan whose step 2 is
// handed to an owner in ~/site; the owner writes notes.md and starts a
// slow check; the notes' discussion answers about them; the plain
// question in site is answered at once.
func TestDeskFlows_TheSiteFlow(t *testing.T) {
	tools := []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"bash"}}`), json.RawMessage(`{"type":"function","function":{"name":"write"}}`)}
	req := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Get the site ready for Friday")}}
	_, call, args, ok := deskFlows(req)
	if !ok || call != "bash" || !strings.Contains(args, "Write the site notes") {
		t.Fatalf("the plan: %v %q %s", ok, call, args)
	}
	req.Messages = append(req.Messages, msg("assistant", ""), msg("tool", "imported 3 steps"))
	if _, call, args, _ := deskFlows(req); call != "write" || !strings.Contains(args, "## 1 [x]") {
		t.Fatalf("step 1: %q %s", call, args)
	}
	req.Messages = append(req.Messages, msg("assistant", ""), msg("tool", "Wrote the plan. Step 1 is [x] done."))
	if _, call, args, _ := deskFlows(req); call != "write" || !strings.Contains(args, "delegate: spawn") || !strings.Contains(args, `folder: `+siteFolder()) {
		t.Fatalf("step 2 handed out: %q %s", call, args)
	}
	req.Messages = append(req.Messages, msg("assistant", ""), msg("tool", "Wrote the plan. Spawned an owner for step 2."))
	if reply, _, _, _ := deskFlows(req); reply != siteWorking {
		t.Fatalf("after: %q", reply)
	}

	owner := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("system", "# You own the step handed to you, step 1 … Write the site notes"), msg("user", "[dun] your plan step 1: delegated to you")}}
	if _, call, args, _ := deskFlows(owner); call != "write" || !strings.Contains(args, "notes.md") {
		t.Fatalf("the owner: %q %s", call, args)
	}
	owner.Messages = append(owner.Messages, msg("assistant", ""), msg("tool", "wrote notes.md"))
	if _, call, args, _ := deskFlows(owner); call != "bash" || !strings.Contains(args, "sleep 900") {
		t.Fatalf("the owner's check: %q %s", call, args)
	}
	owner.Messages = append(owner.Messages, msg("assistant", `{"command":"sleep 900; echo links ok"}`), msg("tool", "job 1 started")) // the call's arguments are in the conversation
	if reply, _, _, _ := deskFlows(owner); reply != ownerWorking {
		t.Fatalf("the owner's word: %q", reply)
	}

	disc := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Discuss one item with the person: a file or link your parent wrote, /home/sam/site/notes.md.")}}
	if reply, _, _, _ := deskFlows(disc); reply != notesReady {
		t.Fatalf("the discussion: %q", reply)
	}
	disc.Messages = append(disc.Messages, msg("assistant", notesReady), msg("user", "Does it say when the page goes up on Friday?"))
	if reply, _, _, _ := deskFlows(disc); reply != notesAnswer {
		t.Fatalf("the answer: %q", reply)
	}
	if reply, _, _, _ := deskFlows(chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "What is in the site folder?")}}); reply != doneAnswer {
		t.Fatalf("the plain question: %q", reply)
	}
}

// The page walks: the welcome page proposed, then written once approved;
// the start page written and named alone on a line, and its own chat
// rewriting it dark in place.
func TestDeskFlows_ThePages(t *testing.T) {
	tools := []json.RawMessage{json.RawMessage(`{"type":"function","function":{"name":"bash"}}`), json.RawMessage(`{"type":"function","function":{"name":"write"}}`)}
	req := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Mock up a welcome page for greet")}}
	if _, call, args, _ := deskFlows(req); call != "bash" || !strings.Contains(args, "dunctl propose") || !strings.Contains(args, pagePropFile) {
		t.Fatalf("the proposal: %q %s", call, args)
	}
	req.Messages = append(req.Messages, msg("assistant", ""), msg("tool", "Your proposal is waiting for the person."))
	if reply, _, _, _ := deskFlows(req); reply != pagePropAsked {
		t.Fatalf("after the proposal: %q", reply)
	}
	req.Messages = append(req.Messages, msg("assistant", pagePropAsked), msg("user", "[dun] step 1 approved by you"))
	if _, call, args, _ := deskFlows(req); call != "write" || !strings.Contains(args, pagePropFile) {
		t.Fatalf("the write: %q %s", call, args)
	}
	req.Messages = append(req.Messages, msg("assistant", ""), msg("tool", "wrote welcome.html"))
	if reply, _, _, _ := deskFlows(req); !strings.HasSuffix(reply, "\n"+greetFile(pagePropFile)) {
		t.Fatalf("saved: %q", reply)
	}

	main := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Show me a mockup of greet's start page")}}
	if _, call, args, _ := deskFlows(main); call != "write" || !strings.Contains(args, pageFile) {
		t.Fatalf("the page: %q %s", call, args)
	}
	main.Messages = append(main.Messages, msg("assistant", ""), msg("tool", "wrote start-page.html"))
	if reply, _, _, _ := deskFlows(main); !strings.Contains(reply, "\n"+greetFile(pageFile)+"\n") {
		t.Fatalf("named: %q", reply)
	}
	// Its chat, the page only named in the reply: the change is staged with
	// the main chat, which proposes it, and writes it once approved.
	disc := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Discuss one item with the person: a file or link your parent's chat named, "+greetFile(pageFile)+". … Your parent did not write it, so you never edit it.")}}
	if reply, _, _, _ := deskFlows(disc); reply != pageReady {
		t.Fatalf("the page's chat: %q", reply)
	}
	disc.Messages = append(disc.Messages, msg("assistant", pageReady), msg("user", "make it dark"))
	if _, call, args, _ := deskFlows(disc); call != "bash" || !strings.Contains(args, "dunctl propose") || !strings.Contains(args, "#111") {
		t.Fatalf("dark, staged: %q %s", call, args)
	}
	disc.Messages = append(disc.Messages, msg("assistant", ""), msg("tool", "Sent to your parent: it proposes the change to the person."))
	if reply, _, _, _ := deskFlows(disc); reply != pageDarkStaged {
		t.Fatalf("staged: %q", reply)
	}
	main.Messages = append(main.Messages, msg("assistant", "Here is …"), msg("user", "agent #1: the person and I want a change to "+greetFile(pageFile)+", which you did not write. If you agree, propose it to them: dunctl propose --artifacts '[]' --use 'u'"))
	if _, call, args, _ := deskFlows(main); call != "bash" || !strings.Contains(args, "dunctl propose --artifacts") {
		t.Fatalf("proposed by main: %q %s", call, args)
	}
	main.Messages = append(main.Messages, msg("assistant", ""), msg("tool", "Your proposal is waiting for the person."))
	if reply, _, _, _ := deskFlows(main); reply != pageDarkAsked {
		t.Fatalf("asked: %q", reply)
	}
	main.Messages = append(main.Messages, msg("assistant", pageDarkAsked), msg("user", "[dun] step 1 approved by you"))
	if _, call, args, _ := deskFlows(main); call != "write" || !strings.Contains(args, "#111") {
		t.Fatalf("the dark write: %q %s", call, args)
	}
	main.Messages = append(main.Messages, msg("assistant", ""), msg("tool", "wrote start-page.html"))
	if reply, _, _, _ := deskFlows(main); !strings.HasPrefix(reply, "Saved the dark start page") {
		t.Fatalf("saved: %q", reply)
	}

	// A page its parent wrote: its chat edits it in place.
	own := chatRequest{Tools: tools, Messages: []json.RawMessage{msg("user", "Discuss one item with the person: a file or link your parent wrote, "+greetFile(pageFile)+"."), msg("assistant", pageReady), msg("user", "make it dark")}}
	if _, call, args, _ := deskFlows(own); call != "write" || !strings.Contains(args, "#111") {
		t.Fatalf("dark, in place: %q %s", call, args)
	}
	own.Messages = append(own.Messages, msg("assistant", ""), msg("tool", "wrote start-page.html"))
	if reply, _, _, _ := deskFlows(own); reply != pageDarkSaid {
		t.Fatalf("said: %q", reply)
	}
}
