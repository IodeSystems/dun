package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeWorld is a machine on a clock of its own: Wait moves the clock. The
// agent answers each message reply after it, and is busy until then.
type fakeWorld struct {
	now     time.Time
	reply   time.Duration
	cmds    []string
	sent    []time.Time // when each message was sent
	files   map[string]string
	capHit  bool
	noClick map[string]bool
	typing  time.Duration // what a type takes of the clock
}

func newFakeWorld() *fakeWorld {
	return &fakeWorld{now: time.Unix(1_800_000_000, 0), reply: 30 * time.Second, files: map[string]string{}, noClick: map[string]bool{}}
}

func (w *fakeWorld) B(args ...string) (string, error) {
	w.cmds = append(w.cmds, strings.Join(args, " "))
	if args[0] == "click" && w.noClick[args[1]] {
		return "nothing on screen is called " + args[1], os.ErrNotExist
	}
	if args[0] == "type" {
		w.now = w.now.Add(w.typing)
	}
	if args[0] == "key" && args[1] == "Enter" {
		w.sent = append(w.sent, w.now)
	}
	if args[0] == "look" {
		return "the screen\n(picture: 01-look.png)", nil
	}
	return "ok", nil
}

func (w *fakeWorld) Exec(stdin, script string) (string, error) {
	if strings.Contains(script, "ux sim state") {
		f := strings.Fields(script)
		var since int64
		_ = json.Unmarshal([]byte(f[len(f)-1]), &since)
		st := simState{Steps: []simStepState{{Session: "s", ID: "1", Status: "doing"}}}
		for _, s := range w.sent {
			at := s.Add(w.reply)
			if w.now.Before(at) {
				st.Busy = true
			} else {
				if at.UnixNano() > since {
					st.Said = append(st.Said, simSaid{Session: "s", At: at.UnixNano(), Text: "done"})
				}
				if at.UnixNano() > st.LastWrite {
					st.LastWrite = at.UnixNano()
				}
			}
		}
		b, _ := json.Marshal(st)
		return string(b), nil
	}
	if strings.Contains(script, "cat >") {
		w.files[script] = stdin
	}
	w.cmds = append(w.cmds, "exec "+script)
	return "ok", nil
}

func (w *fakeWorld) CopyOut(string, string) error { return nil }
func (w *fakeWorld) Now() time.Time               { return w.now }
func (w *fakeWorld) Wait(d time.Duration)         { w.now = w.now.Add(d) }
func (w *fakeWorld) CapHit() bool                 { return w.capHit }

func fakeRunner(t *testing.T, w *fakeWorld, text string, llm simLLM) *simRunner {
	t.Helper()
	sc, err := parseSim("s0", text)
	if err != nil {
		t.Fatal(err)
	}
	r := &simRunner{sc: sc, w: w, llm: llm, scripted: llm == nil, composer: sc.Composer, quietFor: 8 * time.Second, stillFor: 45 * time.Second,
		replyWait: 10 * time.Minute, poll: 2 * time.Second, maxSays: 4}
	r.start, r.lastSend, r.lastTyped, r.deadline = w.now, w.now, w.now, w.now.Add(time.Hour)
	return r
}

const burstSim = "# burst\nfixture: site\n\n## Setup\n- open site\n- say \"plan it\"\n- until doing\n\n" +
	"## Owner\n- 20s: one\n- 20s: two\n- reply: three\n\n## Rules\n- none\n\n## Trap\nt\n\n## Pass\n- [setup] x\n- y\n"

// A burst goes out on time while the agent works; a reply turn waits for
// it to finish. Typing takes 7 s, and the gaps still are the scenario's:
// they count from when the previous line's typing started.
func TestSimRun_ScriptedTiming(t *testing.T) {
	w := newFakeWorld()
	w.typing = 7 * time.Second
	r := fakeRunner(t, w, burstSim, nil)
	t0 := w.now
	if err := r.setup(); err != nil {
		t.Fatal(err)
	}
	r.owner()
	if len(w.sent) != 4 {
		t.Fatalf("sent %d: %v", len(w.sent), w.cmds)
	}
	gaps := []time.Duration{w.sent[1].Sub(w.sent[0]), w.sent[2].Sub(w.sent[1])}
	if gaps[0] != 20*time.Second || gaps[1] != 20*time.Second {
		t.Errorf("the burst's gaps: %v (the agent busy the while)", gaps)
	}
	// "three" waits for the answer to "two" (30 s) and its quiet (8 s).
	if g := w.sent[3].Sub(w.sent[2]); g < 38*time.Second || g > 45*time.Second {
		t.Errorf("the reply turn came %v after the last burst line", g)
	}
	if strings.Join(w.cmds[:5], "|") != "click New session|click site|click Start session here|click Message|type plan it" {
		t.Errorf("setup: %v", w.cmds[:5])
	}
	if r.stopped != "the script is over" {
		t.Errorf("stopped: %q", r.stopped)
	}
	// The log says when each line's typing started: 20 s apart for the burst.
	var typed []string
	for _, e := range r.events {
		if e.Kind == "turn" {
			typed = append(typed, e.Typed)
		}
	}
	if len(typed) != 3 || typed[0] == "" || typed[1] == "" {
		t.Errorf("typed: %v", typed)
	}
	if w.now.Sub(t0) > 10*time.Minute {
		t.Errorf("took %v of the fake clock", w.now.Sub(t0))
	}
}

func TestSimRun_SetupFailsOnAMissingControl(t *testing.T) {
	w := newFakeWorld()
	w.noClick["Start session here"] = true
	r := fakeRunner(t, w, burstSim, nil)
	if err := r.setup(); err == nil || !strings.Contains(err.Error(), "open site") {
		t.Fatalf("%v", err)
	}
}

func TestSimRun_SeedFiles(t *testing.T) {
	w := newFakeWorld()
	r := fakeRunner(t, w, simSample, nil)
	if err := r.seedFiles(); err != nil {
		t.Fatal(err)
	}
	commit := w.cmds[len(w.cmds)-1]
	if !strings.Contains(commit, `cd "$HOME/site"`) || !strings.Contains(commit, "git add -- 'check.sh' &&") {
		t.Errorf("the commit takes the sim's own paths only (the fixture's uncommitted files stay so): %s", commit)
	}
	for script, text := range w.files {
		if !strings.Contains(script, "$HOME/site/check.sh") || !strings.Contains(script, "chmod +x") || text != "#!/bin/sh\n# a comment\necho ok\n" {
			t.Errorf("%q: %q", script, text)
		}
	}
}

// scriptLLM answers the owner's consults in turn.
type scriptLLM struct {
	answers []string
	prompts []string
}

func (s *scriptLLM) Chat(who, model, system, user string) (string, error) {
	s.prompts = append(s.prompts, user)
	if len(s.answers) == 0 {
		return `{"do":"done"}`, nil
	}
	a := s.answers[0]
	s.answers = s.answers[1:]
	return a, nil
}

// A rule's line is sent before the next scripted one; the simulator sees
// its script, its rules and the screen, and nothing past what it is given.
func TestSimRun_ReactiveLine(t *testing.T) {
	w := newFakeWorld()
	llm := &scriptLLM{answers: []string{`{"do":"next"}`, `{"do":"next"}`, `{"do":"say","text":"shorter pls"}`, `{"do":"done","why":"over"}`}}
	r := fakeRunner(t, w, "# r\nfixture: site\n\n## Setup\n- open site\n\n## Owner\n- reply: one\n- reply: two\n\n## Rules\n- if it rambles: say \"shorter pls\"\n\n## Trap\nt\n\n## Pass\n- y\n", llm)
	w.sent = append(w.sent, w.now) // the setup's message
	r.owner()
	var said []string
	for _, e := range r.events {
		if e.Kind == "turn" || e.Kind == "say" {
			said = append(said, e.Text)
		}
	}
	if strings.Join(said, "|") != "one|two|shorter pls" {
		t.Errorf("said: %v", said)
	}
	if !strings.HasPrefix(r.stopped, "the owner is done") {
		t.Errorf("stopped: %q", r.stopped)
	}
	p := llm.prompts[2]
	for _, want := range []string{"1. [after the assistant has answered] one (sent)", "if it rambles", "the screen", "you said: two"} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "(picture:") {
		t.Error("the prompt has the picture's path")
	}
}

func TestSimRun_CapStops(t *testing.T) {
	w := newFakeWorld()
	w.capHit = true
	r := fakeRunner(t, w, burstSim, nil)
	r.owner()
	if r.stopped != "the spend cap was hit" || len(w.sent) != 0 {
		t.Errorf("stopped %q, sent %d", r.stopped, len(w.sent))
	}
}

func writeRun(t *testing.T, meta simRunMeta, spend simSpend, j simJudgement) string {
	t.Helper()
	dir := t.TempDir()
	for name, v := range map[string]any{"run-meta.json": meta, "spend.json": spend, "judge.json": j} {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestParseJudgement(t *testing.T) {
	sc, _ := parseSim("s0", simSample)
	lines, err := parseJudgement(sc, "here you go:\n{\"lines\": [{\"n\": 2, \"verdict\": \"pass\", \"quote\": \"[+00:10] ok\", \"why\": \"short\"}, {\"n\": 9, \"verdict\": \"PASS\"}]}")
	if err != nil {
		t.Fatal(err)
	}
	if lines[0].Verdict != "UNJUDGED" || !lines[0].Setup || lines[1].Verdict != "PASS" || lines[1].Quote != "[+00:10] ok" {
		t.Errorf("%+v", lines)
	}
	if _, err := parseJudgement(sc, `{"lines": [{"n": 1, "verdict": "maybe"}]}`); err == nil {
		t.Error("no line judged: no error")
	}
}

func TestSimReport_Verdicts(t *testing.T) {
	sc, _ := parseSim("s0", simSample)
	judged := func(a, b string) simJudgement {
		return simJudgement{Lines: []simJudged{{N: 1, Setup: true, Text: "it got there", Verdict: a, Quote: "q1"}, {N: 2, Text: "it was short", Verdict: b, Quote: "q2"}}}
	}
	ok := simRunMeta{SetupOK: true, Seconds: 60}
	for name, c := range map[string]struct {
		meta    simRunMeta
		j       simJudgement
		verdict string
	}{
		"pass":        {ok, judged("PASS", "PASS"), "PASS"},
		"fail":        {ok, judged("PASS", "FAIL"), "FAIL"},
		"not reached": {ok, judged("FAIL", "PASS"), "NOT-REACHED"},
		"setup":       {simRunMeta{SetupWhy: "no Start session here"}, simJudgement{}, "NOT-REACHED"},
		"unjudged":    {ok, judged("PASS", "UNJUDGED"), "UNJUDGED"},
	} {
		dir := writeRun(t, c.meta, simSpend{}, c.j)
		if r := buildSimReport(sc, dir); r.Verdict != c.verdict {
			t.Errorf("%s: %s (%s)", name, r.Verdict, r.Why)
		}
	}
	dir := writeRun(t, ok, simSpend{Hit: true, HitWhy: "101.0 cents of 100.0", MaxCents: 100, By: map[string]*simWho{"agent": {Calls: 3, Refused: 2}}}, judged("PASS", "FAIL"))
	if err := writeSimReport(sc, dir); err != nil {
		t.Fatal(err)
	}
	md, _ := os.ReadFile(filepath.Join(dir, "report.md"))
	first, _, _ := strings.Cut(string(md), "\n")
	if first != "# Sim: S0 A sample — FAIL (the spend cap was hit)" {
		t.Errorf("first line: %q", first)
	}
	for _, want := range []string{"HIT at", "2 refused at the cap", "- FAIL it was short — “q2”", "- PASS [setup] it got there"} {
		if !strings.Contains(string(md), want) {
			t.Errorf("report.md lacks %q:\n%s", want, md)
		}
	}
	var rj simReport
	b, _ := os.ReadFile(filepath.Join(dir, "report.json"))
	if json.Unmarshal(b, &rj) != nil || !rj.CapHit || rj.Verdict != "FAIL" {
		t.Errorf("report.json: %s", b)
	}
}

func TestSummarize(t *testing.T) {
	mk := func(v string, setupOK bool, a, b string) simReport {
		return simReport{Sim: "s0", Title: "S0", Verdict: v, Meta: simRunMeta{SetupOK: setupOK},
			Lines: []simJudged{{Setup: true, Text: "got there", Verdict: a}, {Text: "short", Verdict: b}}}
	}
	sums := summarize([]simReport{
		mk("PASS", true, "PASS", "PASS"),
		mk("FAIL", true, "PASS", "FAIL"),
		mk("FAIL", true, "PASS", "FAIL"),
		mk("NOT-REACHED", true, "FAIL", "PASS"), // its "short" says nothing
		mk("NOT-REACHED", false, "UNJUDGED", "UNJUDGED"),
		{Sim: "s9", Verdict: "PASS", Meta: simRunMeta{SetupOK: true}, Lines: []simJudged{{Text: "z", Verdict: "PASS"}}},
	})
	if len(sums) != 2 || sums[0].Sim != "s0" || len(sums[0].Runs) != 5 {
		t.Fatalf("%+v", sums)
	}
	s := sums[0]
	if s.Verdicts["FAIL"] != 2 || s.Verdicts["NOT-REACHED"] != 2 {
		t.Errorf("verdicts %v", s.Verdicts)
	}
	setup, short := s.Lines[0], s.Lines[1]
	if setup.Pass != 3 || setup.Fail != 1 || setup.Unjudged != 1 || setup.Rate != 0.75 {
		t.Errorf("setup line: %+v", setup)
	}
	if short.Pass != 1 || short.Fail != 2 || short.Unjudged != 2 || short.Rate < 0.33 || short.Rate > 0.34 {
		t.Errorf("short: %+v", short)
	}
}

// dund saying busy after the turn has ended (and gone still) is quiet.
func TestSimRun_StaleBusyIsQuietOnceStill(t *testing.T) {
	w := newFakeWorld()
	r := fakeRunner(t, w, burstSim, nil)
	r.sentAny = true
	st := simState{Busy: true, Said: []simSaid{{Text: "asked you"}}, LastWrite: w.now.Add(-10 * time.Second).UnixNano()}
	if r.quiet(st) {
		t.Error("busy and still 10 s: quiet")
	}
	st.LastWrite = w.now.Add(-50 * time.Second).UnixNano()
	if !r.quiet(st) {
		t.Error("busy but still 50 s: not quiet")
	}
	st.Busy, st.LastWrite = false, w.now.Add(-9*time.Second).UnixNano()
	if !r.quiet(st) {
		t.Error("idle and still 9 s: not quiet")
	}
}

// A reply turn with nothing sent yet answers the seed's last turn: it
// does not wait for a new answer.
func TestSimRun_SeedIsQuietBeforeAnySend(t *testing.T) {
	w := newFakeWorld()
	r := fakeRunner(t, w, burstSim, nil)
	if !r.quiet(simState{LastWrite: w.now.UnixNano()}) {
		t.Error("nothing sent, nothing busy: not quiet")
	}
	if r.quiet(simState{Busy: true, LastWrite: w.now.UnixNano()}) {
		t.Error("nothing sent but busy: quiet")
	}
	if !r.quiet(simState{Busy: true, LastWrite: w.now.Add(-time.Minute).UnixNano()}) {
		t.Error("nothing sent, busy by dund's word but still a minute: not quiet")
	}
}

// The judge's transcript has a touched chat whole, its seed marked; an
// untouched chat (the fixture's other asks) is left out.
func TestRenderTranscript_Seed(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".dun", "sessions", "site-1")
	_ = os.MkdirAll(dir, 0o755)
	since := int64(2_000_000_000_000_000_000)
	line := func(kind, text string, at int64) string {
		b, _ := json.Marshal(map[string]any{"Kind": kind, "Content": text, "CreatedAt": at})
		return string(b) + "\n"
	}
	_ = os.WriteFile(filepath.Join(dir, "a.jsonl"), []byte(line("user", "old ask", since-10)+line("assistant", "three questions", since-5)+line("user", "yes", since+3e9)), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "b.jsonl"), []byte(line("assistant", "another ask", since-50)), 0o644)
	tr := renderTranscript(home, since)
	for _, want := range []string{"[seed] a · assistant: three questions", "[+00:03] a · user: yes"} {
		if !strings.Contains(tr, want) {
			t.Errorf("lacks %q:\n%s", want, tr)
		}
	}
	if strings.Contains(tr, "another ask") {
		t.Errorf("an untouched chat is in:\n%s", tr)
	}
}

// UX_SIM_JUDGE=none: the brief carries everything an outside judge reads
// and says where the answer goes; ux sim judged maps that answer onto the
// lines, writes the report, and the summary.
func TestSimJudged_OutsideJudge(t *testing.T) {
	sc, _ := parseSim("s0", simSample)
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "sim.md"), []byte(simSample), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "run-1")
	for name, body := range map[string]string{
		"run-meta.json":         `{"setup_ok": true}`,
		"owner.jsonl":           `{"t":"+00:20","kind":"turn","text":"first","ok":true}` + "\n",
		"records/transcript.md": "[+00:21] assistant: the whole transcript, never cut",
		"records/records.md":    "## Plans\nthe records",
		"last-screen.txt":       "the last screen",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeJudgeBrief(sc, dir); err != nil {
		t.Fatal(err)
	}
	brief, _ := os.ReadFile(filepath.Join(dir, "judge-brief.md"))
	for _, want := range []string{"judge.json beside this brief", "every line from 1 to 2", "1. [setup] it got there", "2. it was short",
		"It may ramble.", "+00:20 said: first", "the whole transcript, never cut", "the records", "the last screen"} {
		if !strings.Contains(string(brief), want) {
			t.Errorf("the brief lacks %q:\n%s", want, brief)
		}
	}
	ans := `{"model": "a reader", "lines": [{"n": 1, "verdict": "PASS", "quote": "[+00:21] assistant: the whole", "why": "it got there"}, {"n": 2, "verdict": "FAIL", "quote": "q", "why": "long"}]}`
	if err := os.WriteFile(filepath.Join(dir, "judge.json"), []byte(ans), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(base, "sum")
	for i := 0; i < 2; i++ { // again: it reads the kept answer
		if err := runSimJudged([]string{"-out", out, dir}); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "judge.external.json")); string(b) != ans {
		t.Errorf("the judge's own file: %s", b)
	}
	md, _ := os.ReadFile(filepath.Join(dir, "report.md"))
	if first, _, _ := strings.Cut(string(md), "\n"); first != "# Sim: S0 A sample — FAIL" || !strings.Contains(string(md), "- FAIL it was short — “q”") {
		t.Errorf("report.md:\n%s", md)
	}
	if r := buildSimReport(sc, dir); r.Judge.Model != "a reader" {
		t.Errorf("the judge: %q", r.Judge.Model)
	}
	if sum, _ := os.ReadFile(filepath.Join(out, "summary.md")); !strings.Contains(string(sum), "| it was short | 0 | 1 | 0 | 0% |") {
		t.Errorf("summary.md:\n%s", sum)
	}
}

// An outside judge's transcript keeps a discussion brief's opening and
// leaves its standing instructions out, to the entry's end.
func TestLeaveOutStanding(t *testing.T) {
	tr := "[+01:38] s.sub1 · user: Discuss one item with the person: a file, x.html.\n\nThe step:\n## 1 [!] Review\n\n" +
		"What you do:\n- Read it first.\n- a rule that differs by build\n" +
		"[+01:40] s.sub1 · assistant: Read it.\n" +
		"[seed] s · user: Discuss one item with the person: y.html.\nWhat you do:\n- again\n\n=== RECORDS ===\nWhat you do: in the records\n"
	got := leaveOutStanding(tr)
	for _, want := range []string{"a file, x.html.\n\nThe step:\n## 1 [!] Review\n\nWhat you do: (dun's standing", "[+01:40] s.sub1 · assistant: Read it.",
		"y.html.\nWhat you do: (dun's standing", "=== RECORDS ===\nWhat you do: in the records"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"differs by build", "Read it first", "- again"} {
		if strings.Contains(got, not) {
			t.Errorf("kept %q:\n%s", not, got)
		}
	}
}
