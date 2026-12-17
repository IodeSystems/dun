package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"
	shim "github.com/iodesystems/openai-claude-api-shim"

	"github.com/iodesystems/dun/internal/datapolicy"
	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/sesslist"
	"github.com/iodesystems/dun/internal/spendmeter"
	"github.com/iodesystems/dun/internal/transcheck"
	"github.com/iodesystems/dun/internal/tui"
	"github.com/iodesystems/dun/internal/workstyle"
	"github.com/iodesystems/dun/proto"
)

// `dun transcripts check` and `dun transcripts replay`: the transcript
// checker (internal/transcheck, docs/transcripts.md). check reads finished
// task-driver sessions in compact turn windows and asks the transcripts
// side call's model which principle a turn broke; each flagged turn is a
// case file. replay feeds each case's window to the session model under
// today's task-driver prompt and asks the judge again.

const transcriptsHelp = `dun transcripts — check finished sessions against task-driver's principles

  dun transcripts check [ID...] [--since DUR] [flags]
  dun transcripts replay [CASE...] [flags]

check reads each session's transcript (its file and its sub-agents'
<id>.subN files) in compact windows of a few turns and asks a cheap model,
per window, which of task-driver's eight principles (dun sessions: docs/
modes-plan.md) a turn broke, if any. It prints the findings and writes one
case per finding to $DUN_HOME/transcript-cases/<session>-<turn>.json: the
window, the verdict and the principle. By default it checks finished
task-driver sessions only: name the sessions (an id or a prefix) or take
those active within --since.

replay feeds each case's window, up to the flagged turn's message, to the
session's model under today's task-driver prompt, and asks the checker's
model whether the new reply breaks the principle again. With no CASE it
replays every case in $DUN_HOME/transcript-cases. It exits 1 when a case
still breaks its principle.

The model: the "transcripts" side call's tier (side_calls in config.json;
low by default), else the session's model. A transcript goes only to that
model, on the endpoint dun already uses, under the data policy (zero
retention asked). Case files hold transcript text: they stay on this
machine, owner-only, and dun sends them nowhere but to the model a replay
runs on. Do not commit or share them as they are.

The cost: an estimate is printed before anything is sent; a run whose
estimate is over --max-cost is refused, and a run stops before the call that
would take it past. The spend goes on the machine's spend ledger (dun spend).

Flags (check):
  --since DUR       sessions active within DUR (90m, 24h, 7d)
  --all             with --since: every workspace's sessions
  --workspace DIR   another workspace than the current directory
  --any-profile     every profile's sessions, not only task-driver's
  --running         sessions dund still runs too
  --estimate        print the estimate and stop
Flags (both):
  --max-cost USD    the most a run spends (default 0.50)
  --json            the report as JSON
  -h, --help        this text

Exit: 0 done, 1 an error (replay: or a case still breaks), 2 usage,
3 over --max-cost.`

// transcriptsMaxCost is --max-cost's default, USD.
const transcriptsMaxCost = 0.50

// transcriptModel is a runner and what it runs on.
type transcriptModel struct {
	Runner agent.LLMRunner
	Name   string // [provider/]model, for the report
	Price  transcheck.Price
}

// transcriptsOpts are a run's settings and the parts a test replaces.
type transcriptsOpts struct {
	verb       string
	ids        []string
	since      time.Duration
	all        bool
	ws         string // absolute
	anyProfile bool
	running    bool
	estimate   bool
	maxCost    float64
	json       bool

	casesDir string                                                                   // "": transcheck.CasesDir()
	dund     func() ([]proto.SessionSummary, error)                                   // nil: tui.DundSessions
	models   func(m *spendmeter.Meter) (judge, actor func() (transcriptModel, error)) // nil: the config's
	now      time.Time
}

func transcriptsCmd(args []string, out, errw io.Writer) int {
	o, code := parseTranscripts(args, out, errw)
	if code >= 0 {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return transcriptsRun(ctx, o, out, errw)
}

// parseTranscripts reads the arguments; code -1 is go on.
func parseTranscripts(args []string, out, errw io.Writer) (transcriptsOpts, int) {
	o := transcriptsOpts{maxCost: transcriptsMaxCost}
	usage := func(msg string) (transcriptsOpts, int) {
		fmt.Fprintf(errw, "dun transcripts: %s\n\n%s\n", msg, transcriptsHelp)
		return o, 2
	}
	if len(args) == 0 {
		return usage("check or replay?")
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprintln(out, transcriptsHelp)
		return o, 0
	case "check", "replay":
		o.verb = args[0]
	default:
		return usage(fmt.Sprintf("unknown verb %q", args[0]))
	}
	ws := "."
	args = args[1:]
	for i := 0; i < len(args); i++ {
		name, inline, hasInline := strings.Cut(args[i], "=")
		value := func() (string, bool) {
			if hasInline {
				return inline, true
			}
			if i+1 >= len(args) {
				return "", false
			}
			i++
			return args[i], true
		}
		checkOnly := func() bool { return o.verb == "check" }
		switch {
		case name == "-h" || name == "--help":
			fmt.Fprintln(out, transcriptsHelp)
			return o, 0
		case name == "--json":
			o.json = true
		case name == "--max-cost":
			v, ok := value()
			f, err := strconv.ParseFloat(strings.TrimPrefix(v, "$"), 64)
			if !ok || err != nil || f < 0 {
				return usage("--max-cost needs an amount in USD (0.50)")
			}
			o.maxCost = f
		case name == "--since" && checkOnly():
			v, ok := value()
			d, err := parseSince(v)
			if !ok || err != nil {
				return usage("--since needs a duration (90m, 24h, 7d)")
			}
			o.since = d
		case name == "--all" && checkOnly():
			o.all = true
		case name == "--any-profile" && checkOnly():
			o.anyProfile = true
		case name == "--running" && checkOnly():
			o.running = true
		case name == "--estimate" && checkOnly():
			o.estimate = true
		case name == "--workspace" && checkOnly():
			v, ok := value()
			if !ok || v == "" {
				return usage("--workspace needs a directory")
			}
			ws = v
		case strings.HasPrefix(name, "-"):
			return usage(fmt.Sprintf("unknown flag %q for %s", args[i], o.verb))
		default:
			o.ids = append(o.ids, args[i])
		}
	}
	if o.verb == "check" && len(o.ids) == 0 && o.since == 0 {
		return usage("check: name the sessions, or --since DUR")
	}
	abs, err := filepath.Abs(ws)
	if err != nil {
		fmt.Fprintln(errw, "dun transcripts:", err)
		return o, 1
	}
	o.ws = abs
	return o, -1
}

// parseSince is a duration, with d for days.
func parseSince(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if n, ok := strings.CutSuffix(s, "d"); ok {
		f, err := strconv.ParseFloat(n, 64)
		if err != nil || f <= 0 {
			return 0, fmt.Errorf("bad duration %q", s)
		}
		return time.Duration(f * float64(24*time.Hour)), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("bad duration %q", s)
	}
	return d, nil
}

func transcriptsRun(ctx context.Context, o transcriptsOpts, out, errw io.Writer) int {
	if o.casesDir == "" {
		o.casesDir = transcheck.CasesDir()
	}
	if o.dund == nil {
		o.dund = tui.DundSessions
	}
	if o.now.IsZero() {
		o.now = time.Now()
	}
	meter := spendmeter.NewMeter()
	models := o.models
	if models == nil {
		models = configModels
	}
	judge, actor := models(meter)
	if o.verb == "replay" {
		return replayRun(ctx, o, meter, judge, actor, out, errw)
	}
	return checkRun(ctx, o, meter, judge, out, errw)
}

// transcriptSession is one session to check.
type transcriptSession struct {
	ID, Workspace, File string
	Subs                []string // its sub-agents' files
}

// skipped is a named session not checked, and why.
type skipped struct {
	ID  string `json:"id"`
	Why string `json:"why"`
}

// pickSessions is what check reads: the named sessions, or those active
// within --since; finished task-driver ones unless the flags widen it.
func pickSessions(o transcriptsOpts) ([]transcriptSession, []skipped, error) {
	live := map[string]bool{}
	list, _ := o.dund()
	for _, s := range list {
		if s.Running {
			live[s.ID] = true
		}
	}
	type cand struct{ id, ws, dir string }
	var cands []cand
	if len(o.ids) > 0 {
		dir := harness.RootDir(o.ws)
		for _, id := range o.ids {
			f, err := harness.FindSessionFile(dir, id)
			if err != nil {
				return nil, nil, err
			}
			cands = append(cands, cand{strings.TrimSuffix(filepath.Base(f), ".jsonl"), o.ws, dir})
		}
	} else {
		rows, _, _ := sesslist.Collect(sesslist.Opts{WS: o.ws, All: o.all, Dund: func() ([]proto.SessionSummary, error) { return list, nil }, Now: o.now})
		for _, r := range rows {
			if r.LastActive.Before(o.now.Add(-o.since)) || r.Parent != "" {
				continue
			}
			cands = append(cands, cand{r.ID, r.Workspace, harness.RootDir(r.Workspace)})
		}
	}
	var out []transcriptSession
	var skip []skipped
	for _, c := range cands {
		if live[c.id] && !o.running {
			skip = append(skip, skipped{c.id, "dund still runs it (--running to check it)"})
			continue
		}
		if !o.anyProfile {
			if p := sessionProfile(c.dir, c.id); p != workstyle.TaskDriver {
				skip = append(skip, skipped{c.id, "profile " + p + ", not task-driver (--any-profile to check it)"})
				continue
			}
		}
		f := filepath.Join(c.dir, c.id+".jsonl")
		out = append(out, transcriptSession{ID: c.id, Workspace: c.ws, File: f, Subs: harness.SubSessionFiles(f)})
	}
	return out, skip, nil
}

// sessionProfile is the profile in session id's meta, vanilla when none.
func sessionProfile(dir, id string) string {
	var meta harness.SessionMeta
	if b, err := os.ReadFile(filepath.Join(dir, id+".meta.json")); err == nil {
		_ = json.Unmarshal(b, &meta)
	}
	if p, err := workstyle.Named(meta.Profile); err == nil && meta.Profile != "" {
		return p
	}
	return workstyle.Vanilla
}

// checkFinding is one finding as the report has it.
type checkFinding struct {
	Session       string `json:"session"`
	Workspace     string `json:"workspace,omitempty"`
	SubAgent      bool   `json:"sub_agent,omitempty"`
	Turn          int    `json:"turn"`
	Principle     int    `json:"principle"`
	PrincipleText string `json:"principle_text"`
	Why           string `json:"why"`
	Confidence    string `json:"confidence"`
	Case          string `json:"case"`
}

// checkError is a window the check could not judge.
type checkError struct {
	Session string `json:"session"`
	Turns   string `json:"turns"`
	Error   string `json:"error"`
}

type checkReport struct {
	Judge    string         `json:"judge"`
	Sessions []string       `json:"sessions"`
	Skipped  []skipped      `json:"skipped,omitempty"`
	Windows  int            `json:"windows"`
	Checked  int            `json:"checked"`
	Findings []checkFinding `json:"findings"`
	Errors   []checkError   `json:"errors,omitempty"`
	Prompt   int            `json:"prompt_tokens"`
	Output   int            `json:"completion_tokens"`
	Estimate float64        `json:"estimate_usd"`
	Cost     float64        `json:"cost_usd"`
	MaxCost  float64        `json:"max_cost_usd"`
	Stopped  string         `json:"stopped,omitempty"`
	CasesDir string         `json:"cases_dir"`
}

func checkRun(ctx context.Context, o transcriptsOpts, meter *spendmeter.Meter, judgeFn func() (transcriptModel, error), out, errw io.Writer) int {
	sessions, skip, err := pickSessions(o)
	if err != nil {
		fmt.Fprintln(errw, "dun transcripts check:", err)
		return 1
	}
	rep := checkReport{Skipped: skip, MaxCost: o.maxCost, CasesDir: o.casesDir, Findings: []checkFinding{}, Sessions: []string{}}
	var windows []transcheck.Window
	wsOf := map[string]string{}
	for _, s := range sessions {
		rep.Sessions = append(rep.Sessions, s.ID)
		for i, f := range append([]string{s.File}, s.Subs...) {
			entries, err := harness.ReadTranscript(f)
			if err != nil {
				rep.Errors = append(rep.Errors, checkError{Session: s.ID, Error: err.Error()})
				continue
			}
			name := strings.TrimSuffix(filepath.Base(f), ".jsonl")
			wsOf[name] = s.Workspace
			windows = append(windows, transcheck.Windows(name, i > 0, transcheck.Turns(entries))...)
		}
	}
	rep.Windows = len(windows)
	if !o.json {
		for _, s := range skip {
			fmt.Fprintf(errw, "dun transcripts: skipped %s: %s\n", s.ID, s.Why)
		}
	}
	if len(windows) == 0 {
		if o.json {
			return writeJSON(out, errw, rep)
		}
		fmt.Fprintln(errw, "dun transcripts: nothing to check")
		return 0
	}
	judge, err := judgeFn()
	if err != nil {
		fmt.Fprintln(errw, "dun transcripts check:", err)
		return 1
	}
	rep.Judge = judge.Name
	in, outTok, est := transcheck.Estimate(windows, judge.Price)
	rep.Estimate = est
	fmt.Fprintf(errw, "dun transcripts: %d session(s), %d window(s): about %s tokens in, %s out, %s on %s (%s); --max-cost %s\n",
		len(sessions), len(windows), kTokens(in), kTokens(outTok), transcheck.USD(est), judge.Name, priceNote(judge.Price), transcheck.USD(o.maxCost))
	if o.estimate {
		if o.json {
			return writeJSON(out, errw, rep)
		}
		return 0
	}
	if est > o.maxCost {
		fmt.Fprintf(errw, "dun transcripts: the estimate is over --max-cost: raise it, or name fewer sessions\n")
		if o.json {
			rep.Stopped = "the estimate is over --max-cost"
			writeJSON(out, errw, rep)
		}
		return 3
	}
	c := transcheck.Checker{Judge: judge.Runner, Meter: meter, Price: judge.Price, MaxCost: o.maxCost}
	rep.Stopped = c.Run(ctx, windows, func(r transcheck.Result) {
		rep.Checked++
		rep.Prompt += r.Usage.PromptTokens
		rep.Output += r.Usage.CompletionTokens
		if r.Err != nil {
			rep.Errors = append(rep.Errors, checkError{Session: r.Window.Session, Turns: fmt.Sprintf("%d-%d", r.Window.From(), r.Window.To()), Error: r.Err.Error()})
			return
		}
		if !r.Verdict.Broke() {
			return
		}
		cs := transcheck.NewCase(r.Window, r.Verdict, wsOf[r.Window.Session], judge.Name, o.now)
		p, err := transcheck.WriteCase(o.casesDir, cs)
		if err != nil {
			rep.Errors = append(rep.Errors, checkError{Session: r.Window.Session, Turns: strconv.Itoa(r.Verdict.Turn), Error: "case not written: " + err.Error()})
			p = ""
		}
		rep.Findings = append(rep.Findings, checkFinding{Session: cs.Session, Workspace: cs.Workspace, SubAgent: cs.SubAgent, Turn: cs.Turn,
			Principle: cs.Principle, PrincipleText: cs.PrincipleText, Why: r.Verdict.Why, Confidence: r.Verdict.Confidence, Case: p})
	})
	rep.Cost = transcheck.Spent(meter, judge.Price)
	if o.json {
		if code := writeJSON(out, errw, rep); code != 0 {
			return code
		}
	} else {
		renderCheck(out, rep)
	}
	if rep.Stopped != "" {
		fmt.Fprintln(errw, "dun transcripts:", rep.Stopped)
		return 3
	}
	return 0
}

func renderCheck(w io.Writer, r checkReport) {
	fmt.Fprintf(w, "checked %d of %d window(s) in %d session(s) on %s: %s tokens in, %s out, %s\n",
		r.Checked, r.Windows, len(r.Sessions), r.Judge, kTokens(r.Prompt), kTokens(r.Output), transcheck.USD(r.Cost))
	for _, f := range r.Findings {
		fmt.Fprintf(w, "\n%s turn %d: principle %d (%s confidence)\n  %s\n  %s\n", f.Session, f.Turn, f.Principle, f.Confidence,
			strings.SplitN(f.PrincipleText, ":", 2)[0], f.Why)
		if f.Case != "" {
			fmt.Fprintf(w, "  case: %s\n", f.Case)
		}
	}
	for _, e := range r.Errors {
		fmt.Fprintf(w, "\n%s turns %s: not judged: %s\n", e.Session, e.Turns, e.Error)
	}
	switch len(r.Findings) {
	case 0:
		fmt.Fprintln(w, "\nno principle broken")
	default:
		fmt.Fprintf(w, "\n%d finding(s); the cases hold transcript text and stay on this machine (%s)\n", len(r.Findings), r.CasesDir)
	}
}

// replayReport is replay's report.
type replayReport struct {
	Actor    string                    `json:"actor"`
	Judge    string                    `json:"judge"`
	Results  []transcheck.ReplayResult `json:"results"`
	Errors   []skipped                 `json:"errors,omitempty"`
	Still    int                       `json:"still"`
	Estimate float64                   `json:"estimate_usd"`
	Cost     float64                   `json:"cost_usd"`
	MaxCost  float64                   `json:"max_cost_usd"`
	Stopped  string                    `json:"stopped,omitempty"`
}

func replayRun(ctx context.Context, o transcriptsOpts, meter *spendmeter.Meter, judgeFn, actorFn func() (transcriptModel, error), out, errw io.Writer) int {
	files := o.ids
	if len(files) == 0 {
		files = transcheck.CaseFiles(o.casesDir)
	}
	var cases []transcheck.Case
	var names []string
	rep := replayReport{MaxCost: o.maxCost, Results: []transcheck.ReplayResult{}}
	for _, f := range files {
		if !strings.ContainsAny(f, `/\`) {
			if _, err := os.Stat(f); err != nil {
				f = filepath.Join(o.casesDir, strings.TrimSuffix(f, ".json")+".json")
			}
		}
		c, err := transcheck.ReadCase(f)
		if err != nil {
			rep.Errors = append(rep.Errors, skipped{ID: f, Why: err.Error()})
			continue
		}
		cases, names = append(cases, c), append(names, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	if len(cases) == 0 {
		for _, e := range rep.Errors {
			fmt.Fprintf(errw, "dun transcripts replay: %s: %s\n", e.ID, e.Why)
		}
		fmt.Fprintln(errw, "dun transcripts replay: no cases (dun transcripts check writes them)")
		return b2i(len(rep.Errors) > 0)
	}
	judge, err := judgeFn()
	if err != nil {
		fmt.Fprintln(errw, "dun transcripts replay:", err)
		return 1
	}
	actor, err := actorFn()
	if err != nil {
		fmt.Fprintln(errw, "dun transcripts replay:", err)
		return 1
	}
	rep.Judge, rep.Actor = judge.Name, actor.Name
	rep.Estimate = transcheck.ReplayEstimate(cases, actor.Price, judge.Price)
	fmt.Fprintf(errw, "dun transcripts: %d case(s): about %s on %s (%s) and %s (%s); --max-cost %s\n",
		len(cases), transcheck.USD(rep.Estimate), actor.Name, priceNote(actor.Price), judge.Name, priceNote(judge.Price), transcheck.USD(o.maxCost))
	if rep.Estimate > o.maxCost {
		fmt.Fprintln(errw, "dun transcripts: the estimate is over --max-cost: raise it, or name fewer cases")
		return 3
	}
	// Both models' calls report into one meter; the price of the dearer
	// prices what reports no cost.
	price := actor.Price
	if judge.Price.Input > price.Input {
		price = judge.Price
	}
	for i, c := range cases {
		if spent := transcheck.Spent(meter, price); spent+transcheck.ReplayEstimate(cases[i:i+1], actor.Price, judge.Price) > o.maxCost {
			rep.Stopped = fmt.Sprintf("stopped before case %d of %d: %s spent, --max-cost %s", i+1, len(cases), transcheck.USD(spent), transcheck.USD(o.maxCost))
			break
		}
		r, err := transcheck.Replay(ctx, actor.Runner, judge.Runner, names[i], c)
		if err != nil {
			rep.Errors = append(rep.Errors, skipped{ID: names[i], Why: err.Error()})
			continue
		}
		if r.Still {
			rep.Still++
		}
		rep.Results = append(rep.Results, r)
	}
	rep.Cost = transcheck.Spent(meter, price)
	if o.json {
		if code := writeJSON(out, errw, rep); code != 0 {
			return code
		}
	} else {
		for _, r := range rep.Results {
			word := "passes"
			if r.Still {
				word = "STILL BREAKS"
			}
			fmt.Fprintf(out, "%-40s principle %d  %s", r.Case, r.Principle, word)
			if r.Verdict.Why != "" {
				fmt.Fprintf(out, ": %s", r.Verdict.Why)
			}
			fmt.Fprintln(out)
		}
		for _, e := range rep.Errors {
			fmt.Fprintf(out, "%-40s not replayed: %s\n", e.ID, e.Why)
		}
		fmt.Fprintf(out, "%d of %d case(s) still break their principle; %s\n", rep.Still, len(rep.Results), transcheck.USD(rep.Cost))
	}
	switch {
	case rep.Stopped != "":
		fmt.Fprintln(errw, "dun transcripts:", rep.Stopped)
		return 3
	case rep.Still > 0 || len(rep.Errors) > 0:
		return 1
	}
	return 0
}

func writeJSON(out, errw io.Writer, v any) int {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(errw, "dun transcripts:", err)
		return 1
	}
	return 0
}

// kTokens is a token count in short: 950, 9.1k.
func kTokens(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "k"
}

// priceNote says where a price came from.
func priceNote(p transcheck.Price) string {
	if p.Known {
		return fmt.Sprintf("$%g/$%g per Mtok", p.Input, p.Output)
	}
	return fmt.Sprintf("no price known; assumed $%g/$%g per Mtok", p.Input, p.Output)
}

// configModels are the judge (the transcripts side call's model) and the
// actor (the session's model) as the config resolves them, built on dun's
// clients: the endpoint and key dun uses, the data policy, and every
// response reported into m and the spend ledger.
func configModels(m *spendmeter.Meter) (judge, actor func() (transcriptModel, error)) {
	fc := dunconfig.LoadConfig()
	main := fc.Resolve(dunconfig.FacetMain, modelFlags, os.Getenv)
	if main.Model == "" {
		effort, ok := harness.SavedEffort()
		if !ok {
			effort = harness.EffortDefault
		}
		if r, ok := mainTierModel(fc, main, effort); ok {
			main = r
		}
	}
	m.SetLedger(spendmeter.NewLedger(harness.DefaultLedgerDir()), spendmeter.KeyFingerprint(main.Key))
	usageFor := func(u, k, model string) func(llm.Usage) {
		return m.NoteAs(spendmeter.Source{Provider: providerLabel(fc, u), Key: spendmeter.KeyFingerprint(k), Model: model, Role: spendmeter.RoleModel})
	}
	clients := clientCachePolicy(fc, main.URL, main.Key, func(c *llm.Client, u string) { tuneClient(fc, c, u) }, usageFor)
	prices := dunconfig.LoadPrices()
	build := func(provider, model string) (transcriptModel, error) {
		if model == "" {
			model = main.Model
		}
		url := main.URL
		if provider != "" {
			if p, ok := fc.Named(provider); ok {
				url = p.URL
			}
		}
		if err := dunconfig.ProviderMissing(url, model); err != nil {
			return transcriptModel{}, err
		}
		cc, err := clients(provider, model, datapolicy.Default)
		if err != nil {
			return transcriptModel{}, err
		}
		name := model
		if provider != "" {
			name = provider + "/" + model
		}
		price := transcheck.AssumedPrice
		if p, ok := shim.PriceOf(prices, model); ok {
			price = transcheck.Price{Input: p.Input, Output: p.Output, Known: true}
		}
		return transcriptModel{Runner: cc.Runner, Name: name, Price: price}, nil
	}
	judge = func() (transcriptModel, error) {
		ws, _ := os.Getwd()
		set := resolveTiers(fc, ws, false)
		sides, _ := fc.SideCallTiers()
		c := doctorRoles(fc, set, sides, io.Discard).Resolve("transcripts", harness.RoleArg{})
		if c.Note != "" {
			fmt.Fprintln(os.Stderr, "dun transcripts: "+c.Note)
		}
		return build(c.Provider, c.Model)
	}
	actor = func() (transcriptModel, error) { return build(main.Provider, main.Model) }
	return judge, actor
}
