package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sp(s string) *string { return &s }

func rowsP(r ...[3]string) *[][3]string { return &r }

func stepsP(s ...[2]string) *[][2]string { return &s }

// writeTrial writes a trial browser's directory: budget.jsonl and
// commands.jsonl.
func writeTrial(t *testing.T, page []pageLine, cmds []budgetCommand) string {
	t.Helper()
	dir := t.TempDir()
	var b strings.Builder
	for _, l := range page {
		j, _ := json.Marshal(l)
		b.Write(j)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "budget.jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	b.Reset()
	for _, c := range cmds {
		j, _ := json.Marshal(c)
		b.Write(j)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "commands.jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// An open is timed from the page's click to the frame its new screen's
// composer takes input in; a screen with no composer, to the frame it
// came in; a click that changed no screen is no open.
func TestOpens_ComposerScreenAndNone(t *testing.T) {
	page := []pageLine{
		{T: 100, Href: sp("/"), Screen: sp("drafts |  |  | "), Comp: sp("")},
		{T: 1010, Click: sp("New ask")},
		{T: 1200, Screen: sp("drafts |  | New ask | ")}, // the screen, its composer not there yet
		{T: 1390, Comp: sp("1:0")},
		{T: 1450, Comp: sp("1:1")},
		{T: 2005, Click: sp("Approve")},
		{T: 2100, Needs: sp("")},
		{T: 3002, Click: sp("Mark as project")},
		{T: 3040, Screen: sp("recipes |  |  | "), Comp: sp("")},
	}
	cmds := []budgetCommand{
		{N: 1, Cmd: "click", Arg: `"New ask"`, OK: true, T0: 1000, T1: 1900},
		{N: 2, Cmd: "click", Arg: `"Approve"`, OK: true, T0: 2000, T1: 2900},
		{N: 3, Cmd: "click", Arg: `"Mark as project"`, OK: true, T0: 3000, T1: 3900},
	}
	got := opens(page, cmds)
	if len(got) != 3 {
		t.Fatalf("opens: %+v", got)
	}
	if o := got[0]; !o.opened || o.how != "composer" || o.ms != 440 {
		t.Errorf("New ask: %+v, want composer 440 ms", o)
	}
	if o := got[1]; o.opened {
		t.Errorf("Approve opened a screen: %+v", o)
	}
	if o := got[2]; !o.opened || o.how != "screen" || o.ms != 38 {
		t.Errorf("Mark as project: %+v, want screen 38 ms", o)
	}

	dir := writeTrial(t, page, cmds)
	if _, err := checkOpens(dir, 100*time.Millisecond, nil); err == nil || !strings.Contains(err.Error(), `1 of 2 opens, worst 440 ms`) {
		t.Errorf("over the budget: %v", err)
	}
	if line, err := checkOpens(dir, time.Second, []string{"New ask"}); err != nil || !strings.Contains(line, "2 opens") {
		t.Errorf("within: %q %v", line, err)
	}
	if _, err := checkOpens(dir, time.Second, []string{"Approve"}); err == nil || !strings.Contains(err.Error(), `"Approve" opened nothing`) {
		t.Errorf("a click that must open: %v", err)
	}
}

// writeTranscript is a session's transcript in home, entries at their
// times (epoch ms).
func writeTranscript(t *testing.T, home string, entries ...map[string]any) {
	t.Helper()
	d := filepath.Join(home, ".dun", "sessions", "drafts-1")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		e["CreatedAt"] = int64(e["CreatedAt"].(int)) * 1e6
		j, _ := json.Marshal(e)
		b.Write(j)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(d, "20261223-080000.jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	// a sub-agent's is not on screen: never judged
	if err := os.WriteFile(filepath.Join(d, "20261223-080000.sub1.jsonl"), []byte(`{"Kind":"assistant","Content":"a sub-agent's report that is never on the screen at all","CreatedAt":2000000000}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func toolCallEntry(at int, args map[string]any) map[string]any {
	j, _ := json.Marshal(args)
	return map[string]any{"Kind": "tool_call", "Content": string(j), "CreatedAt": at}
}

// Each change in the transcript is timed to the first frame that shows
// it: the plan, a step's mark, the question, a turn's last words, the
// ask's row once the session is idle.
func TestChangeTimes_FromTranscriptToFrame(t *testing.T) {
	home := t.TempDir()
	const words = "plan and write a welcome note for drafts"
	writeTranscript(t, home,
		map[string]any{"Kind": "user", "Content": "Plan and write a welcome note for drafts", "CreatedAt": 1000},
		toolCallEntry(1010, map[string]any{"command": "dunctl plan import - <<'EOF'\n# Plan: x\n\n## 1 [ ] Read it\n\n## 2 [ ] Write it\nEOF"}),
		map[string]any{"Kind": "tool_result", "Content": "Imported 2 step(s)", "CreatedAt": 1100},
		toolCallEntry(1110, map[string]any{"path": "$DUN_PLAN", "section": "1", "content": "## 1 [x] Read it\naccount: read"}),
		map[string]any{"Kind": "tool_result", "Content": "Wrote the plan /x/plan.md.", "CreatedAt": 1200},
		toolCallEntry(1210, map[string]any{"command": "dunctl propose --name w.md"}),
		map[string]any{"Kind": "tool_result", "Content": `{"id":"pa1","status":"pending","step":"3"}` + "\nAdded as step 3", "CreatedAt": 1300},
		map[string]any{"Kind": "assistant", "Content": "I proposed **welcome.md**. Approve it and I write it.", "CreatedAt": 1400},
		map[string]any{"Kind": "assistant", "Content": "Noted.", "CreatedAt": 9000},
	)
	page := []pageLine{
		{T: 500, Rows: rowsP([3]string{words, "Working", "working"}), Steps: stepsP()},
		{T: 1150, Steps: stepsP([2]string{"Read it", "doing"})},
		{T: 1350, Steps: stepsP([2]string{"Read it", "doing"}, [2]string{"Write it", "todo"})},            // the plan, 250 ms after
		{T: 1390, Add: []string{"I proposed welcome.md. Approve it and I write it."}},                     // the words before their entry: 0
		{T: 2200, Steps: stepsP([2]string{"Read it", "done"}, [2]string{"Write it", "todo"})},             // step 1: 1000 ms
		{T: 4300, Needs: sp("Needs you · Proposal"), Rows: rowsP([3]string{words, "Needs you", "needs"})}, // 3000 ms
	}
	dir := writeTrial(t, page, nil)
	changes, short, err := serverChanges(home)
	if err != nil {
		t.Fatal(err)
	}
	if short != 1 {
		t.Errorf("short turns: %d, want 1 (Noted.)", short)
	}
	got := map[string]changeTime{}
	for _, c := range changeTimes(page, changes) {
		got[c.what] = c
	}
	want := map[string]float64{
		"plan of 2 steps":     250,
		`step "Read it" done`: 1000,
		"question asked":      3000,
		"turn ended (i proposed welcome.md. approve it and i write it.)":     0,
		`ask idle after "i proposed welcome.md. approve it and i write it."`: 2900,
		`ask idle after "noted."`: 0,
	}
	for w, v := range want {
		c, ok := got[w]
		if !ok || !c.shown || c.ms != v {
			t.Errorf("%s: %+v (ok %v), want %v ms; all: %+v", w, c, ok, v, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("changes: %+v", got)
	}
	if _, err := checkChanges(home, dir, 500*time.Millisecond); err == nil || !strings.Contains(err.Error(), "3 over: 6 changes, worst 3000 ms") {
		t.Errorf("check: %v", err)
	}
	if line, err := checkChanges(home, dir, 5*time.Second); err != nil || !strings.HasPrefix(line, "6 changes, worst 3000 ms") {
		t.Errorf("check within: %q %v", line, err)
	}
}

// A change the screen never shows fails, whatever the budget.
func TestChangeTimes_NeverShown(t *testing.T) {
	home := t.TempDir()
	writeTranscript(t, home,
		map[string]any{"Kind": "user", "Content": "hello there", "CreatedAt": 1000},
		map[string]any{"Kind": "assistant", "Content": "A reply long enough to look for on the screen.", "CreatedAt": 1200},
	)
	dir := writeTrial(t, []pageLine{{T: 500, Add: []string{"hello there"}}}, nil)
	if _, err := checkChanges(home, dir, time.Hour); err == nil || !strings.Contains(err.Error(), "never shown") {
		t.Errorf("check: %v", err)
	}
}

// A state that changes back within the window with nothing the person did
// is a flap, and so is an ask shown done that was not, and a reorder with
// no state changed; a change back the person made is none.
func TestFlaps(t *testing.T) {
	a, b := [3]string{"first ask", "Working", "working"}, [3]string{"second ask", "Working", "working"}
	page := []pageLine{
		{T: 1, Rows: rowsP(a, b), Title: sp("first ask")},
		{T: 1000, Rows: rowsP([3]string{"first ask", "Done", "done"}, b)}, // done…
		{T: 1100, Rows: rowsP(a, b)},                                      // …and working again: back
		{T: 5000, Rows: rowsP(b, a)},                                      // reordered, nothing changed
		{T: 9000, Rows: rowsP(b, [3]string{"first ask", "Needs you", "needs"})},
		{T: 9500, Click: sp("Approve")},
		{T: 9600, Rows: rowsP(b, a)},                                                // the person's approve: no flap
		{T: 12000, Rows: rowsP(b, a, [3]string{"third ask", "Done", "done"})},       // a new ask shown done…
		{T: 12100, Rows: rowsP(b, a, [3]string{"third ask", "Working", "working"})}, // …that was not
		{T: 20000, Title: sp("first")},
		{T: 20100, Title: sp("first ask")}, // the title back in 100 ms
		{T: 25000, Title: sp("drafts")},
		{T: 25100, Title: sp("A plan's goal")},
		{T: 26000, Title: sp("first ask")}, // back through two others in 1 s
		{T: 30000, Steps: stepsP([2]string{"Read it", "doing"})},
		{T: 40000, Steps: stepsP([2]string{"Read it", "done"})},
		{T: 45000, Steps: stepsP([2]string{"Read it", "doing"})}, // back after 5 s: outside the window
	}
	got := flaps(page, nil, 3*time.Second)
	var whats []string
	for _, f := range got {
		whats = append(whats, f.what)
	}
	all := strings.Join(whats, "\n")
	for _, w := range []string{
		`the row "third ask": shown Done · done, then Working · working`,
		`the row "first ask": Working · working → Done · done → back`,
		"the Asks list reordered with no state changed",
		"the title: first ask → first → back",
		"the title: first ask → drafts → … → back",
	} {
		if !strings.Contains(all, w) {
			t.Errorf("missing %q in:\n%s", w, all)
		}
	}
	if len(got) != 5 {
		t.Errorf("flaps: %d, want 5:\n%s", len(got), all)
	}
	dir := writeTrial(t, page, nil)
	if _, err := checkFlaps(dir, 3*time.Second); err == nil || !strings.HasPrefix(err.Error(), "5 flaps over 45 s") {
		t.Errorf("check: %v", err)
	}
	// a reorder is one whatever the window
	if _, err := checkFlaps(dir, 50*time.Millisecond); err == nil || !strings.HasPrefix(err.Error(), "1 flaps") {
		t.Errorf("a short window: %v", err)
	}
}

// The budgets are ux check kinds, their flags parsed as the others'.
func TestRunCheck_BudgetKinds(t *testing.T) {
	dir := writeTrial(t, []pageLine{{T: 1, Rows: rowsP()}}, nil)
	if line, err := runCheck([]string{"flaps", "-log", dir}, t.TempDir()); err != nil || !strings.HasPrefix(line, "no flaps") {
		t.Errorf("flaps: %q %v", line, err)
	}
	if _, err := runCheck([]string{"open-to-screen", "-log", dir, "-budget", "100ms"}, t.TempDir()); err == nil || !strings.Contains(err.Error(), "no click opened") {
		t.Errorf("open-to-screen: %v", err)
	}
	if _, err := runCheck([]string{"change-to-screen", "-log", dir}, t.TempDir()); err == nil || !strings.Contains(err.Error(), "no change") {
		t.Errorf("change-to-screen: %v", err)
	}
}

// A rename (dun_rename's call) is a change: from its entry to the frame
// whose title, or a row's, is the new one.
func TestChangeTimes_Renamed(t *testing.T) {
	home := t.TempDir()
	call := toolCallEntry(1000, map[string]any{"title": "Welcome note"})
	call["ToolName"] = "mcp__dun-acp-msg__dun_rename"
	writeTranscript(t, home,
		map[string]any{"Kind": "user", "Content": "plan and write a welcome note for drafts", "CreatedAt": 900},
		call,
		map[string]any{"Kind": "tool_result", "Content": "this session is Welcome note now", "CreatedAt": 1010},
	)
	page := []pageLine{
		{T: 500, Title: sp("drafts · plan and write a welcome note for drafts"), Rows: rowsP([3]string{"plan and write a welcome note for drafts", "Working", "working"})},
		{T: 1200, Rows: rowsP([3]string{"Welcome note", "Working", "working"})},
		{T: 1400, Title: sp("drafts · Welcome note")},
	}
	changes, _, err := serverChanges(home)
	if err != nil {
		t.Fatal(err)
	}
	var got []changeTime
	for _, c := range changeTimes(page, changes) {
		if strings.HasPrefix(c.what, "renamed") {
			got = append(got, c)
		}
	}
	if len(got) != 1 || !got[0].shown || got[0].ms != 190 || got[0].what != `renamed "Welcome note"` {
		t.Fatalf("%+v", got)
	}
}
