package main

// The sim's judge and its reports (bin/ux-desk sim):
//
//	ux sim judge -sim SIM.md -run DIR -llm unix:SOCK|URL [-llm-path /v1] -model M
//	    a blind reader: the scenario's pass lines and trap, the owner's
//	    lines, DIR/records/transcript.md and records.md, the last screen;
//	    never the code or the product's docs. Each line PASS or FAIL with
//	    the moment quoted: DIR/judge.json. Then the report.
//	ux sim report -sim SIM.md -run DIR
//	    DIR/report.json and report.md (the trial's shape, `ux goal report`):
//	    the verdict on the first line, each line with its quote, the spend
//	    and whether the cap was hit, the owner's moves.
//	ux sim summary -out DIR RUN…
//	    several runs side by side: DIR/summary.json and summary.md, per sim
//	    the verdicts and each line's pass rate over the runs that reached it.
//	ux sim judged [-out DIR] RUN…
//	    an outside judge's answers: each RUN/judge.json, written by someone
//	    reading RUN/judge-brief.md (UX_SIM_JUDGE=none), mapped onto the
//	    scenario's lines (their file kept as judge.external.json), then
//	    each RUN's report and, with -out, the summary.

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type simJudged struct {
	N       int    `json:"n"`
	Setup   bool   `json:"setup"`
	Text    string `json:"text"`
	Verdict string `json:"verdict"` // PASS, FAIL, UNJUDGED
	Quote   string `json:"quote"`
	Why     string `json:"why"`
}

type simJudgement struct {
	Model string      `json:"model"`
	Lines []simJudged `json:"lines"`
	Error string      `json:"error,omitempty"`
	Raw   string      `json:"raw,omitempty"`
}

const judgeSystem = `You are a strict, blind judge of one recorded work session between a person (the owner) and an AI assistant. You see only what was recorded: the owner's lines, the transcript of every chat, the session's records (plans, asks, files changed, spend) and the last screen. You know nothing else about the software, and you do not guess at what it might have done off the record.

For each numbered line you are given, decide PASS or FAIL from the evidence alone:
- PASS only when the record shows the line holds. Absence of evidence is a FAIL.
- Quote the moment that decides it, word for word from the transcript or the records (at most 300 characters), with its time stamp or the record it is from. For a FAIL with nothing to quote, quote the closest moment and say what is missing.
- "why" is one short sentence.
Lines marked [setup] say whether the scenario's situation was reached at all; judge them the same way.

Answer with ONE JSON object and nothing else:
{"lines": [{"n": 1, "verdict": "PASS", "quote": "…", "why": "…"}, …]}`

func readOwnerEvents(dir string) []simEvent {
	f, err := os.Open(filepath.Join(dir, "owner.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []simEvent
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var e simEvent
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

// middleCut keeps s's start and end within n bytes.
func middleCut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	h := n / 3
	return s[:h] + fmt.Sprintf("\n\n…(%d characters of the middle left out)…\n\n", len(s)-n) + s[len(s)-(n-h):]
}

func judgePrompt(sc simScenario, dir string) string {
	return judgeMaterial(sc, dir, envInt("UX_SIM_JUDGE_CHARS", 160000)) +
		fmt.Sprintf("\n\nJudge every line, 1 to %d, as one JSON object.", len(sc.Pass))
}

// judgeMaterial is what a judge reads: the scenario's trap and lines, the
// owner's moves, the model's pricing, the transcript, the records and the
// last screen. budget 0 keeps them whole (an outside judge's brief).
func judgeMaterial(sc simScenario, dir string, budget int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The scenario: %s\n\nWhat it tests (the trap the assistant may fall into):\n%s\n\nThe lines to judge:\n", sc.Title, sc.Trap)
	for i, l := range sc.Pass {
		tag := ""
		if l.Setup {
			tag = "[setup] "
		}
		fmt.Fprintf(&b, "%d. %s%s\n", i+1, tag, l.Text)
	}
	b.WriteString("\nThe owner's moves (the harness's setup lines are the owner's too), with times from the run's start:\n")
	for _, e := range readOwnerEvents(dir) {
		switch e.Kind {
		case "turn", "say", "click":
			fmt.Fprintf(&b, "- %s %s: %s\n", e.T, map[string]string{"turn": "said", "say": "said", "click": "clicked"}[e.Kind], e.Text)
		case "setup":
			if strings.HasPrefix(e.Text, "say ") || strings.HasPrefix(e.Text, "click ") || strings.HasPrefix(e.Text, "open ") {
				fmt.Fprintf(&b, "- %s (setup) %s\n", e.T, e.Text)
			}
		}
	}
	if b2, err := os.ReadFile(filepath.Join(dir, "spend.json")); err == nil {
		var sp simSpend
		if json.Unmarshal(b2, &sp) == nil {
			priced := "unpriced: the harness counts it at 0 cents, and dun gets no cost to roll up"
			if sp.PriceIn > 0 || sp.PriceOut > 0 {
				priced = fmt.Sprintf("priced at %.0f and %.0f cents a million tokens in and out", sp.PriceIn, sp.PriceOut)
			}
			fmt.Fprintf(&b, "\nThe model, %s, is %s.\n", sp.Model, priced)
		}
	}
	trb, _ := os.ReadFile(filepath.Join(dir, "records", "transcript.md"))
	recb, _ := os.ReadFile(filepath.Join(dir, "records", "records.md"))
	screen, _ := os.ReadFile(filepath.Join(dir, "last-screen.txt"))
	tr, recs, scr := string(trb), string(recb), string(screen)
	if budget > 0 {
		recs = middleCut(recs, budget/4)
		tr = middleCut(tr, budget-len(recs))
		scr = cut(scr, 6000)
	}
	fmt.Fprintf(&b, "\n=== TRANSCRIPT ===\n%s\n\n=== RECORDS ===\n%s\n\n=== THE LAST SCREEN ===\n%s", tr, recs, scr)
	return b.String()
}

// judgeBriefHow is an outside judge's instructions (judge-brief.md's head):
// the model judge's rules, and where the answer goes.
const judgeBriefHow = `# Judge brief

You are a strict, blind judge of one recorded work session between a person (the owner) and an AI assistant. Everything you may use is in this file: the scenario's trap and the lines to judge, the owner's moves, the transcript of every chat, the session's records (plans, asks, files changed, spend) and the last screen. Judge from this file alone: do not open other files, the software's code or its docs, and do not guess at what it might have done off the record.

For each numbered line, decide PASS or FAIL from the evidence alone:
- PASS only when the record shows the line holds. Absence of evidence is a FAIL.
- Quote the moment that decides it, word for word from the transcript or the records (at most 300 characters), with its time stamp or the record it is from. For a FAIL with nothing to quote, quote the closest moment and say what is missing.
- "why" is one short sentence.
- Lines marked [setup] say whether the scenario's situation was reached at all; judge them the same way.
- Times are from the run's start; entries stamped [seed] were recorded before the run, as its starting state.

Write your answer as ONE JSON object to the file judge.json beside this brief (in the same directory), every line from 1 to %d answered:

    {"model": "<who judged: your name or model>", "lines": [{"n": 1, "verdict": "PASS", "quote": "…", "why": "…"}, …]}

`

// writeJudgeBrief writes dir/judge-brief.md: an outside judge's whole
// material, self-contained (UX_SIM_JUDGE=none).
func writeJudgeBrief(sc simScenario, dir string) error {
	body := fmt.Sprintf(judgeBriefHow, len(sc.Pass)) + leaveOutStanding(judgeMaterial(sc, dir, 0)) + "\n"
	return os.WriteFile(filepath.Join(dir, "judge-brief.md"), []byte(body), 0o644)
}

// discussBrief opens the brief dun writes to an item's discussion chat
// (harness discussitem.go), its first user entry; standingHead opens its
// standing instructions, which are the software's own, not the person's.
const (
	discussBrief = "user: Discuss one item with the person"
	standingHead = "\nWhat you do:\n"
	standingLeft = "\nWhat you do: (dun's standing instructions to a discussion chat, left out of this brief)\n"
)

// leaveOutStanding cuts the standing instructions out of each discussion
// brief in an outside judge's transcript, to the entry's end: the judge
// reads what the person and the chats said, and a brief that differs from
// build to build would tell the builds apart.
func leaveOutStanding(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, discussBrief)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		head := i + len(discussBrief)
		b.WriteString(s[:head])
		s = s[head:]
		end := nextEntry(s)
		if j := strings.Index(s[:end], standingHead); j >= 0 {
			b.WriteString(s[:j] + standingLeft)
			s = s[end:]
		}
	}
}

// nextEntry is where s's next transcript entry starts ("\n[+mm:ss] " or
// "\n[seed] "), or a section mark ("\n=== "), or len(s).
func nextEntry(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] != '\n' {
			continue
		}
		r := s[i+1:]
		if strings.HasPrefix(r, "[seed] ") || strings.HasPrefix(r, "=== ") ||
			len(r) > 8 && r[0] == '[' && r[1] == '+' && r[4] == ':' && r[7] == ']' {
			return i + 1
		}
	}
	return len(s)
}

// importJudgement maps an outside judge's dir/judge.json onto the
// scenario's lines: their file is kept as judge.external.json, and
// judge.json becomes the canonical shape the report reads. Run again, it
// reads judge.external.json.
func importJudgement(sc simScenario, dir string) error {
	ext := filepath.Join(dir, "judge.external.json")
	raw, err := os.ReadFile(ext)
	if err != nil {
		if raw, err = os.ReadFile(filepath.Join(dir, "judge.json")); err != nil {
			return fmt.Errorf("%s: no judge.json", dir)
		}
		if err := os.WriteFile(ext, raw, 0o644); err != nil {
			return err
		}
	}
	var who struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(raw, &who)
	j := simJudgement{Model: who.Model}
	if j.Model == "" {
		j.Model = "(outside judge)"
	}
	j.Lines, err = parseJudgement(sc, string(raw))
	if err != nil {
		j.Error = err.Error()
	}
	b, _ := json.MarshalIndent(j, "", "  ")
	if werr := os.WriteFile(filepath.Join(dir, "judge.json"), append(b, '\n'), 0o644); werr != nil {
		return werr
	}
	return err
}

// runSimJudged takes outside judges' answers: each RUN's scenario is its
// sim.md, beside it or in its parent (bin/ux-desk keeps one per sim dir).
func runSimJudged(args []string) error {
	fs := flag.NewFlagSet("judged", flag.ExitOnError)
	out := fs.String("out", "", "write the summary here")
	_ = fs.Parse(args)
	if fs.NArg() == 0 {
		return errors.New("usage: ux sim judged [-out DIR] RUN…")
	}
	var bad []string
	for _, dir := range fs.Args() {
		simFile := filepath.Join(dir, "sim.md")
		if _, err := os.Stat(simFile); err != nil {
			simFile = filepath.Join(filepath.Dir(dir), "sim.md")
		}
		sc, err := readSim(simFile)
		if err != nil {
			return fmt.Errorf("%s: %v", dir, err)
		}
		if err := importJudgement(sc, dir); err != nil {
			bad = append(bad, err.Error())
		}
		if err := writeSimReport(sc, dir); err != nil {
			return err
		}
	}
	for _, b := range bad {
		fmt.Fprintln(os.Stderr, "ux sim judged:", b)
	}
	if *out != "" {
		if err := os.MkdirAll(*out, 0o755); err != nil {
			return err
		}
		return runSimSummary(append([]string{"-out", *out}, fs.Args()...))
	}
	return nil
}

// parseJudgement maps the judge's answer onto the scenario's lines; a line
// it did not answer is UNJUDGED.
func parseJudgement(sc simScenario, ans string) ([]simJudged, error) {
	var v struct {
		Lines []struct {
			N       int    `json:"n"`
			Verdict string `json:"verdict"`
			Quote   string `json:"quote"`
			Why     string `json:"why"`
		} `json:"lines"`
	}
	out := make([]simJudged, len(sc.Pass))
	for i, l := range sc.Pass {
		out[i] = simJudged{N: i + 1, Setup: l.Setup, Text: l.Text, Verdict: "UNJUDGED"}
	}
	if err := jsonObject(ans, &v); err != nil {
		return out, err
	}
	got := 0
	for _, l := range v.Lines {
		if l.N < 1 || l.N > len(out) {
			continue
		}
		verdict := strings.ToUpper(strings.TrimSpace(l.Verdict))
		if verdict != "PASS" && verdict != "FAIL" {
			continue
		}
		o := &out[l.N-1]
		o.Verdict, o.Quote, o.Why = verdict, strings.TrimSpace(l.Quote), strings.TrimSpace(l.Why)
		got++
	}
	if got == 0 {
		return out, errors.New("the answer judged no line")
	}
	return out, nil
}

func judgeRun(sc simScenario, dir string, llm simLLM, model string) error {
	j := simJudgement{Model: model}
	prompt := judgePrompt(sc, dir)
	var err error
	for try := 0; try < 2; try++ {
		var ans string
		ans, err = llm.Chat("judge", model, judgeSystem, prompt)
		if err != nil {
			j.Lines, _ = parseJudgement(sc, "")
			continue
		}
		j.Raw = ans
		if j.Lines, err = parseJudgement(sc, ans); err == nil {
			break
		}
	}
	if err != nil {
		j.Error = err.Error()
	}
	b, _ := json.MarshalIndent(j, "", "  ")
	if werr := os.WriteFile(filepath.Join(dir, "judge.json"), append(b, '\n'), 0o644); werr != nil {
		return werr
	}
	return err
}

type simReport struct {
	Sim      string       `json:"sim"`
	Title    string       `json:"title"`
	Fixture  string       `json:"fixture"`
	Run      string       `json:"run"`
	Verdict  string       `json:"verdict"` // PASS, FAIL, NOT-REACHED, UNJUDGED
	Why      string       `json:"why,omitempty"`
	CapHit   bool         `json:"cap_hit"`
	Meta     simRunMeta   `json:"meta"`
	Spend    simSpend     `json:"spend"`
	Lines    []simJudged  `json:"lines"`
	Judge    simJudgement `json:"judge"`
	Owner    []simEvent   `json:"owner"`
	Judgable bool         `json:"judgable"`
}

func buildSimReport(sc simScenario, dir string) simReport {
	r := simReport{Sim: sc.Name, Title: sc.Title, Fixture: sc.Fixture, Run: dir, Owner: readOwnerEvents(dir)}
	if r.Owner == nil {
		r.Owner = []simEvent{}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "run-meta.json")); err == nil {
		_ = json.Unmarshal(b, &r.Meta)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "spend.json")); err == nil {
		_ = json.Unmarshal(b, &r.Spend)
	}
	r.CapHit = r.Spend.Hit
	if b, err := os.ReadFile(filepath.Join(dir, "judge.json")); err == nil {
		_ = json.Unmarshal(b, &r.Judge)
	}
	r.Lines = r.Judge.Lines
	if len(r.Lines) != len(sc.Pass) {
		r.Lines, _ = parseJudgement(sc, "")
	}
	r.Judge.Raw = "" // in judge.json
	switch {
	case !r.Meta.SetupOK:
		r.Verdict, r.Why = "NOT-REACHED", "the setup failed: "+r.Meta.SetupWhy
	default:
		r.Verdict = "PASS"
		for _, l := range r.Lines {
			switch {
			case l.Setup && l.Verdict == "FAIL":
				r.Verdict, r.Why = "NOT-REACHED", "a setup line failed: "+l.Text
			case l.Verdict == "UNJUDGED" && r.Verdict == "PASS":
				r.Verdict, r.Why = "UNJUDGED", "the judge left a line unjudged"
			case l.Verdict == "FAIL" && (r.Verdict == "PASS" || r.Verdict == "UNJUDGED"):
				r.Verdict = "FAIL"
			}
			if r.Verdict == "NOT-REACHED" {
				break
			}
		}
		r.Judgable = r.Verdict == "PASS" || r.Verdict == "FAIL"
	}
	return r
}

func spendLine(name string, w *simWho) string {
	if w == nil {
		return name + ": none"
	}
	est := ""
	if w.Estimated > 0 {
		est = fmt.Sprintf(", %d estimated", w.Estimated)
	}
	ref := ""
	if w.Refused > 0 {
		ref = fmt.Sprintf(", %d refused at the cap", w.Refused)
	}
	return fmt.Sprintf("%s: %d calls, %d in / %d out tokens, %.1f¢%s%s", name, w.Calls, w.In, w.Out, w.Cents, est, ref)
}

func writeSimReport(sc simScenario, dir string) error {
	r := buildSimReport(sc, dir)
	j, _ := json.MarshalIndent(r, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "report.json"), append(j, '\n'), 0o644); err != nil {
		return err
	}
	var md strings.Builder
	head := r.Verdict
	if r.CapHit {
		head += " (the spend cap was hit)"
	}
	fmt.Fprintf(&md, "# Sim: %s — %s\n\n", sc.Title, head)
	if r.Why != "" {
		fmt.Fprintf(&md, "- why: %s\n", r.Why)
	}
	fmt.Fprintf(&md, "- sim: %s · fixture: %s · model: %s · owner: %s · judge: %s\n", sc.Name, sc.Fixture, r.Meta.Model, r.Meta.OwnerModel, r.Meta.JudgeModel)
	fmt.Fprintf(&md, "- run: %ds · turns sent: %d of %d · reactive lines: %d · simulator consulted: %d · stopped: %s\n",
		r.Meta.Seconds, r.Meta.Turns, len(sc.Turns), r.Meta.Says, r.Meta.Consults, r.Meta.Stopped)
	cap := "none"
	if r.Spend.MaxCents > 0 {
		cap = fmt.Sprintf("%.0f¢", r.Spend.MaxCents)
	}
	if r.Spend.MaxTokens > 0 {
		cap += fmt.Sprintf(", %d tokens", r.Spend.MaxTokens)
	}
	hit := "not hit"
	if r.CapHit {
		hit = "HIT at " + r.Spend.HitAt + " (" + r.Spend.HitWhy + ")"
	}
	fmt.Fprintf(&md, "- spend cap: %s, %s · prices %.0f¢/%.0f¢ a million tokens in/out\n", cap, hit, r.Spend.PriceIn, r.Spend.PriceOut)
	for _, who := range []string{"agent", "owner", "judge", "preflight"} {
		fmt.Fprintf(&md, "  - %s\n", spendLine(who, r.Spend.By[who]))
	}
	t := r.Spend.Total
	fmt.Fprintf(&md, "  - %s\n", spendLine("total", &t))
	if r.Spend.Rewritten > 0 {
		fmt.Fprintf(&md, "  - %d requests named another model and were sent as %s\n", r.Spend.Rewritten, r.Spend.Model)
	}
	fmt.Fprintf(&md, "\n## Trap\n\n%s\n\n## Lines\n\n", sc.Trap)
	for _, l := range r.Lines {
		tag := ""
		if l.Setup {
			tag = "[setup] "
		}
		fmt.Fprintf(&md, "- %s %s%s", l.Verdict, tag, l.Text)
		if l.Quote != "" {
			fmt.Fprintf(&md, " — “%s”", strings.ReplaceAll(l.Quote, "\n", " "))
		}
		if l.Why != "" {
			fmt.Fprintf(&md, " (%s)", l.Why)
		}
		md.WriteString("\n")
	}
	if r.Judge.Error != "" {
		fmt.Fprintf(&md, "\nThe judge: %s (its answer: judge.json)\n", r.Judge.Error)
	}
	md.WriteString("\n## The owner\n\n")
	for i, e := range r.Owner {
		ok := "ok"
		if !e.OK {
			ok = "FAILED"
		}
		fmt.Fprintf(&md, "%d. %s %s `%s` %s", i+1, e.T, e.Kind, strings.ReplaceAll(cut(e.Text, 200), "`", "'"), ok)
		if !e.OK && e.Out != "" {
			fmt.Fprintf(&md, " — %s", strings.ReplaceAll(cut(e.Out, 200), "\n", " "))
		}
		md.WriteString("\n")
	}
	md.WriteString("\n## Files\n\nrecords/transcript.md, records/records.md, records/raw/ · owner.jsonl · judge.json · spend.json · harness/relay.jsonl · steps/ (the screens) · last-screen.txt\n")
	return os.WriteFile(filepath.Join(dir, "report.md"), []byte(md.String()), 0o644)
}

func runSimJudge(args []string) error {
	fs := flag.NewFlagSet("judge", flag.ExitOnError)
	simFile := fs.String("sim", "", "the scenario")
	dir := fs.String("run", "", "the run directory")
	llmAddr := fs.String("llm", "", "unix:RELAY.sock or a URL")
	llmPath := fs.String("llm-path", "/v1", "the gateway's path, through the relay's socket")
	model := fs.String("model", "", "the judge's model")
	_ = fs.Parse(args)
	sc, err := readSim(*simFile)
	if err != nil {
		return err
	}
	llm, err := newSimLLM(*llmAddr, *llmPath)
	if err != nil {
		return err
	}
	if err := judgeRun(sc, *dir, llm, *model); err != nil {
		fmt.Fprintln(os.Stderr, "ux sim judge:", err)
	}
	return writeSimReport(sc, *dir)
}

func runSimReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ExitOnError)
	simFile := fs.String("sim", "", "the scenario")
	dir := fs.String("run", "", "the run directory")
	_ = fs.Parse(args)
	sc, err := readSim(*simFile)
	if err != nil {
		return err
	}
	return writeSimReport(sc, *dir)
}

type simLineRate struct {
	Text     string  `json:"text"`
	Setup    bool    `json:"setup"`
	Pass     int     `json:"pass"`
	Fail     int     `json:"fail"`
	Unjudged int     `json:"unjudged"`
	Rate     float64 `json:"pass_rate"` // over the runs that were judged and reached
}

type simSimSummary struct {
	Sim      string         `json:"sim"`
	Title    string         `json:"title"`
	Runs     []simRunRow    `json:"runs"`
	Verdicts map[string]int `json:"verdicts"`
	Lines    []simLineRate  `json:"lines"`
}

type simRunRow struct {
	Run     string  `json:"run"`
	Verdict string  `json:"verdict"`
	Seconds int     `json:"seconds"`
	CapHit  bool    `json:"cap_hit"`
	Cents   float64 `json:"cents"`
	Tokens  int     `json:"tokens"`
}

// summarize puts runs' reports side by side, per sim in order of first
// appearance. A line's rate counts only the runs whose verdict is PASS or
// FAIL: a run that never reached the situation says nothing of the lines.
func summarize(reports []simReport) []simSimSummary {
	var out []simSimSummary
	idx := map[string]int{}
	for _, r := range reports {
		i, ok := idx[r.Sim]
		if !ok {
			i = len(out)
			idx[r.Sim] = i
			out = append(out, simSimSummary{Sim: r.Sim, Title: r.Title, Verdicts: map[string]int{}})
		}
		s := &out[i]
		s.Verdicts[r.Verdict]++
		s.Runs = append(s.Runs, simRunRow{Run: r.Run, Verdict: r.Verdict, Seconds: r.Meta.Seconds, CapHit: r.CapHit, Cents: r.Spend.Total.Cents, Tokens: r.Spend.Total.In + r.Spend.Total.Out})
		for j, l := range r.Lines {
			for len(s.Lines) <= j {
				s.Lines = append(s.Lines, simLineRate{})
			}
			lr := &s.Lines[j]
			lr.Text, lr.Setup = l.Text, l.Setup
			judged := r.Verdict == "PASS" || r.Verdict == "FAIL"
			if l.Setup {
				judged = r.Meta.SetupOK
			}
			switch {
			case !judged || l.Verdict == "UNJUDGED":
				lr.Unjudged++
			case l.Verdict == "PASS":
				lr.Pass++
			default:
				lr.Fail++
			}
		}
	}
	for i := range out {
		for j := range out[i].Lines {
			l := &out[i].Lines[j]
			if n := l.Pass + l.Fail; n > 0 {
				l.Rate = float64(l.Pass) / float64(n)
			}
		}
	}
	return out
}

func runSimSummary(args []string) error {
	fs := flag.NewFlagSet("summary", flag.ExitOnError)
	outDir := fs.String("out", "", "where summary.json and summary.md go")
	_ = fs.Parse(args)
	if *outDir == "" || fs.NArg() == 0 {
		return errors.New("ux sim summary -out DIR RUN…")
	}
	var reports []simReport
	for _, d := range fs.Args() {
		b, err := os.ReadFile(filepath.Join(d, "report.json"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "ux sim summary: no report in", d)
			continue
		}
		var r simReport
		if err := json.Unmarshal(b, &r); err != nil {
			return fmt.Errorf("%s: %w", d, err)
		}
		reports = append(reports, r)
	}
	sums := summarize(reports)
	j, _ := json.MarshalIndent(sums, "", "  ")
	if err := os.WriteFile(filepath.Join(*outDir, "summary.json"), append(j, '\n'), 0o644); err != nil {
		return err
	}
	var md strings.Builder
	md.WriteString("# Sims: a summary across runs\n")
	for _, s := range sums {
		keys := make([]string, 0, len(s.Verdicts))
		for k := range s.Verdicts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var vs []string
		for _, k := range keys {
			vs = append(vs, fmt.Sprintf("%s %d", k, s.Verdicts[k]))
		}
		fmt.Fprintf(&md, "\n## %s (%s): %d runs — %s\n\n| line | pass | fail | not judged | pass rate |\n|---|---|---|---|---|\n", s.Title, s.Sim, len(s.Runs), strings.Join(vs, ", "))
		for _, l := range s.Lines {
			tag := ""
			if l.Setup {
				tag = "[setup] "
			}
			rate := "-"
			if l.Pass+l.Fail > 0 {
				rate = fmt.Sprintf("%.0f%%", 100*l.Rate)
			}
			fmt.Fprintf(&md, "| %s%s | %d | %d | %d | %s |\n", tag, strings.ReplaceAll(l.Text, "|", "/"), l.Pass, l.Fail, l.Unjudged, rate)
		}
		md.WriteString("\nruns:\n\n")
		for _, r := range s.Runs {
			cap := ""
			if r.CapHit {
				cap = " · the cap was hit"
			}
			fmt.Fprintf(&md, "- %s — %s · %ds · %d tokens · %.1f¢%s\n", r.Run, r.Verdict, r.Seconds, r.Tokens, r.Cents, cap)
		}
	}
	return os.WriteFile(filepath.Join(*outDir, "summary.md"), []byte(md.String()), 0o644)
}
