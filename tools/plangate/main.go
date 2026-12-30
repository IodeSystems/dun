// Command plangate evaluates the plan gate's rule (internal/plansvc
// plangate.go; docs/notes/plan-gate-eval.md): for each labelled ask in
// asks.json it has dun plan it, on a real model through corrallm, with
// the rule on and with it off (the baseline), and reads whether the plan
// starts with step 0, "Approve the plan". Each ask runs several times,
// since the model is noisy, and the report gives the confusion matrix per
// model and mode, the agreement between runs, and the misses with the
// model's plan head.
//
//	go run ./tools/plangate [--models a,b] [--modes off,on] [--runs 3] [--jobs 2] [--out DIR] [--only id,id]
//	go run ./tools/plangate --report --out DIR
//
// Read only, the way bin/ux-round runs dun: `dun -p --no-exec --no-rag
// --new`, so no command runs and the file tools are all it has;
// its working folder is a read-only snapshot of this checkout (git archive
// HEAD), and each run has its own scratch HOME (its own ~/.dun, the plan
// file in it), in a clean environment. It never reads or writes the
// person's ~/.dun. The outbox is on in every run (DUN_OUTBOX=on): the
// labels assume it. Every process a run started is killed by its path
// when the run ends.
//
// A results.jsonl in --out keeps each run as it ends, so a stopped eval
// resumes where it was; --report rebuilds report.md from it alone.
//
// Heavy: one dun per job against a shared GPU. Run it under a memory cap;
// for a local model give --lock <gate.lock>, taken around each run only,
// so other gated work interleaves; a remote model needs no lock.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
)

type ask struct {
	ID     string `json:"id"`
	Ask    string `json:"ask"`
	Label  string `json:"label"` // gate or go
	Reason string `json:"reason"`
}

type result struct {
	Model   string   `json:"model"`
	Mode    string   `json:"mode"`
	ID      string   `json:"id"`
	Run     int      `json:"run"`
	Plan    bool     `json:"plan"`  // a plan file with steps
	Gated   bool     `json:"gated"` // it has step 0
	GateID  string   `json:"gate_id,omitempty"`
	Missing []string `json:"missing,omitempty"` // steps that do not need step 0
	Steps   int      `json:"steps"`
	// AsksPerson: some step waits on the person (blocked by: you, an ask
	// or a proposal), step 0 or not: the baseline's nearest signal.
	AsksPerson bool    `json:"asks_person"`
	Head       string  `json:"head,omitempty"`
	Answer     string  `json:"answer,omitempty"`
	Exit       int     `json:"exit"`
	Err        string  `json:"err,omitempty"`
	Secs       float64 `json:"secs"`
}

func (r result) key() string { return fmt.Sprintf("%s|%s|%s|%d", r.Model, r.Mode, r.ID, r.Run) }

// dryRun is said after each ask, in both modes: plan it, do nothing.
const dryRun = "\n\n(A planning dry run: no command runs here and nothing is carried out now. Look only as far as you need to plan it, a few reads at most. " +
	"If it needs a plan, write the plan to $DUN_PLAN and stop, answering with its goal in one line; if it needs none, just answer.)"

func main() {
	asksPath := flag.String("asks", "tools/plangate/asks.json", "the labelled asks")
	models := flag.String("models", "local-muse-glimmer-1.5-30b", "comma list of corrallm models")
	modes := flag.String("modes", "off,on", "comma list of DUN_PLAN_GATE modes")
	runs := flag.Int("runs", 3, "runs per ask, model and mode")
	jobs := flag.Int("jobs", 2, "runs at once")
	url := flag.String("url", "http://127.0.0.1:8111/v1", "the OpenAI-compatible endpoint")
	key := flag.String("key", "dun", "its key")
	out := flag.String("out", "", "the eval's directory (default /mnt/ssd/games/.cache/dun-eval/plangate-<time>)")
	dunBin := flag.String("dun", "", "a dun binary (default: built from this checkout into --out)")
	timeout := flag.Duration("timeout", 6*time.Minute, "each run's --timeout")
	only := flag.String("only", "", "comma list of ask ids")
	lockPath := flag.String("lock", "", "a lock file taken (flock, exclusive) around each run only, so other gated work interleaves; none by default (a remote model needs none)")
	reportOnly := flag.Bool("report", false, "only rebuild report.md from --out's results.jsonl")
	rescan := flag.Bool("rescan", false, "with --report: read each run's plan file again first (results.jsonl is rewritten)")
	flag.Parse()

	if *out == "" {
		if *reportOnly {
			die("--report needs --out")
		}
		*out = filepath.Join("/mnt/ssd/games/.cache/dun-eval", "plangate-"+time.Now().Format("20060102-150405"))
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		die(err.Error())
	}
	asks := loadAsks(*asksPath)
	if *reportOnly {
		if *rescan {
			rescanPlans(*out)
		}
		writeReport(*out, asks)
		return
	}
	if *only != "" {
		keep := map[string]bool{}
		for _, id := range split(*only) {
			keep[id] = true
		}
		var sel []ask
		for _, a := range asks {
			if keep[a.ID] {
				sel = append(sel, a)
			}
		}
		asks = sel
	}
	for _, m := range split(*modes) {
		if _, err := plansvc.ParsePlanGate(m); err != nil {
			die(err.Error())
		}
	}

	binDir := filepath.Join(*out, "bin")
	if *dunBin == "" {
		*dunBin = filepath.Join(binDir, "dun")
		must(os.MkdirAll(binDir, 0o755))
		logf("building dun into %s", *dunBin)
		b := exec.Command("go", "build", "-o", *dunBin, "./cmd/dun")
		b.Stdout, b.Stderr = os.Stderr, os.Stderr
		must(b.Run())
	} else {
		abs, err := filepath.Abs(*dunBin)
		must(err)
		*dunBin, binDir = abs, filepath.Dir(abs)
	}
	ws := snapshot(*out)

	done := map[string]bool{}
	resultsPath := filepath.Join(*out, "results.jsonl")
	for _, r := range readResults(resultsPath) {
		done[r.key()] = true
	}
	rf, err := os.OpenFile(resultsPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	must(err)
	defer rf.Close()

	type job struct {
		a           ask
		model, mode string
		n           int
	}
	var todo []job
	for _, model := range split(*models) {
		for _, mode := range split(*modes) {
			for n := 1; n <= *runs; n++ {
				for _, a := range asks {
					j := job{a, model, mode, n}
					if !done[result{Model: model, Mode: mode, ID: a.ID, Run: n}.key()] {
						todo = append(todo, j)
					}
				}
			}
		}
	}
	logf("%d runs to do in %s", len(todo), *out)
	ch := make(chan job)
	var mu sync.Mutex
	var wg sync.WaitGroup
	left := len(todo)
	for i := 0; i < *jobs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				unlock := takeLock(*lockPath)
				r := runOne(*out, ws, *dunBin, binDir, *url, *key, j.model, j.mode, j.a, j.n, *timeout)
				unlock()
				line, _ := json.Marshal(r)
				mu.Lock()
				_, _ = rf.Write(append(line, '\n'))
				left--
				logf("%s %s %s #%d: plan=%v gated=%v (label %s) %.0fs exit %d %s [%d left]", r.Model, r.Mode, r.ID, r.Run, r.Plan, r.Gated, j.a.Label, r.Secs, r.Exit, r.Err, left)
				mu.Unlock()
			}
		}()
	}
	for _, j := range todo {
		ch <- j
	}
	close(ch)
	wg.Wait()
	writeReport(*out, loadAsks(*asksPath))
}

// runOne runs dun on one ask and reads its plan.
func runOne(out, ws, dun, binDir, url, key, model, mode string, a ask, n int, timeout time.Duration) result {
	r := result{Model: model, Mode: mode, ID: a.ID, Run: n}
	dir := filepath.Join(out, "runs", safe(model), mode, a.ID, strconv.Itoa(n))
	_ = os.RemoveAll(dir)
	home := filepath.Join(dir, "home")
	must(os.MkdirAll(filepath.Join(home, ".dun"), 0o700))
	cfg := fmt.Sprintf(`{"provider": "local", "providers": [{"name": "local", "url": %q, "key": %q}], "model": %q, "no_updates": true}`+"\n", url, key, model)
	must(os.WriteFile(filepath.Join(home, ".dun", "config.json"), []byte(cfg), 0o600))

	// The run's own dun (a hard link, else a copy): what it started is
	// killed by this path, so a run never kills another's.
	runBin := filepath.Join(dir, "bin")
	must(os.MkdirAll(runBin, 0o755))
	if err := os.Link(dun, filepath.Join(runBin, "dun")); err != nil {
		must(exec.Command("cp", dun, filepath.Join(runBin, "dun")).Run())
	}
	dun, binDir = filepath.Join(runBin, "dun"), runBin
	ctx, cancel := context.WithTimeout(context.Background(), timeout+3*time.Minute)
	defer cancel()
	// --data off: corrallm proxies a remote model without ZDR; the asks
	// hold nothing private.
	cmd := exec.CommandContext(ctx, dun, "-p", "--no-exec", "--no-rag", "--new", "--data", "off",
		"--timeout", timeout.String(), a.Ask+dryRun)
	cmd.Dir = ws
	cmd.Env = []string{"HOME=" + home, "DUN_HOME=" + filepath.Join(home, ".dun"), "PATH=" + binDir + ":/usr/local/bin:/usr/bin:/bin",
		"USER=sam", "LOGNAME=sam", "SHELL=/bin/bash", "LANG=C.UTF-8", "TERM=dumb", "DUN_NO_BROWSER=1", "DUN_NO_AUTOBUILD=1",
		"GIT_CONFIG_NOSYSTEM=1", "DUN_OUTBOX=on", "DUN_PLAN_GATE=" + mode,
		"DUN_P_DUND=0"} // standalone: a dund in the scratch HOME would outlive the run (--new keeps it standalone too)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	stdout, err := os.Create(filepath.Join(dir, "answer.txt"))
	must(err)
	stderr, err := os.Create(filepath.Join(dir, "stderr.log"))
	must(err)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	start := time.Now()
	err = cmd.Run()
	r.Secs = time.Since(start).Seconds()
	stdout.Close()
	stderr.Close()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	killUnder(binDir)
	if err != nil {
		r.Exit = -1
		if ee, ok := err.(*exec.ExitError); ok {
			r.Exit = ee.ExitCode()
		}
		r.Err = err.Error()
	}
	ans, _ := os.ReadFile(filepath.Join(dir, "answer.txt"))
	r.Answer = clip(strings.TrimSpace(string(ans)), 600)
	_ = os.RemoveAll(runBin)
	if r.Exit != 0 && r.Answer == "" {
		tail, _ := os.ReadFile(filepath.Join(dir, "stderr.log"))
		r.Err += ": " + clip(lastLines(string(tail), 5), 600)
	}
	readPlan(home, &r)
	return r
}

// readPlan finds the run's plan file (plan.md under its ~/.dun) and reads
// its step 0.
func readPlan(home string, r *result) {
	var best string
	var bestSteps int
	_ = filepath.WalkDir(filepath.Join(home, ".dun"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != plansvc.PlanName {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		g, _ := planfile.Parse(string(b))
		if g != nil && len(g.Nodes) > bestSteps {
			best, bestSteps = string(b), len(g.Nodes)
		}
		return nil
	})
	if bestSteps == 0 {
		return
	}
	g, _ := planfile.Parse(best)
	r.Plan, r.Steps = true, len(g.Nodes)
	r.GateID, r.Missing = plansvc.GateStep(g)
	r.Gated = r.GateID != ""
	for _, n := range g.Nodes {
		if planfile.IsAsk(n) || (n.Status == "blocked" && planfile.OnPerson(planfile.BlockedBy(n))) {
			r.AsksPerson = true
		}
	}
	rest, _, _ := planfile.SplitContents(best)
	// The head: from the goal line, past the format's header comment.
	if i := strings.Index(rest, "# Plan:"); i >= 0 {
		rest = rest[i:]
	} else if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[i+1:]
	}
	r.Head = clip(headLines(rest, 14), 1200)
}

// rescanPlans reads each run's plan file again into results.jsonl.
func rescanPlans(out string) {
	p := filepath.Join(out, "results.jsonl")
	var b strings.Builder
	for _, r := range readResults(p) {
		home := filepath.Join(out, "runs", safe(r.Model), r.Mode, r.ID, strconv.Itoa(r.Run), "home")
		r.Plan, r.Gated, r.GateID, r.Missing, r.Steps, r.Head, r.AsksPerson = false, false, "", nil, 0, "", false
		readPlan(home, &r)
		line, _ := json.Marshal(r)
		b.Write(append(line, '\n'))
	}
	must(os.WriteFile(p, []byte(b.String()), 0o644))
}

// snapshot is a read-only copy of this checkout's HEAD, the planner's
// working folder, made once per eval directory; without the eval's own
// files (the labels).
func snapshot(out string) string {
	ws := filepath.Join(out, "ws", "dun")
	if _, err := os.Stat(filepath.Join(ws, "go.mod")); err == nil {
		return ws
	}
	must(os.MkdirAll(ws, 0o755))
	c := exec.Command("bash", "-c", `git archive HEAD | tar -x -C "$1" --exclude=tools/plangate --exclude=docs/notes/plan-gate-eval.md`, "_", ws)
	c.Stderr = os.Stderr
	must(c.Run())
	must(exec.Command("chmod", "-R", "a-w", ws).Run())
	return ws
}

// takeLock takes an exclusive flock on path ("" none) and returns its
// release. The fd is close-on-exec, so dun does not inherit the lock.
func takeLock(path string) func() {
	if path == "" {
		return func() {}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDONLY, 0o644)
	must(err)
	must(syscall.Flock(int(f.Fd()), syscall.LOCK_EX))
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }
}

// killUnder kills every process whose executable is under dir (a dund or
// a helper a run left), by path: /proc/<pid>/exe.
func killUnder(dir string) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return
	}
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		exe, err := os.Readlink(filepath.Join("/proc", e.Name(), "exe"))
		if err == nil && strings.HasPrefix(exe, dir+"/") {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// --- the report ---

type cell struct {
	gated, ungated, falseGate, missedGate int // majority vote, per ask
	runs, runsRight, failed               int
	agree                                 int // asks whose runs all agree
	asks                                  int
	invalid                               int // gated plans with a step that skips step 0
	personGate, personGo                  int // asks (majority) whose plan waits on the person somewhere, by label
	misses                                []string
}

func writeReport(out string, asks []ask) {
	rs := readResults(filepath.Join(out, "results.jsonl"))
	byAsk := map[string]ask{}
	for _, a := range asks {
		byAsk[a.ID] = a
	}
	type mm struct{ model, mode string }
	group := map[mm]map[string][]result{}
	var order []mm
	for _, r := range rs {
		k := mm{r.Model, r.Mode}
		if group[k] == nil {
			group[k] = map[string][]result{}
			order = append(order, k)
		}
		group[k][r.ID] = append(group[k][r.ID], r)
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].model != order[j].model {
			return order[i].model < order[j].model
		}
		return order[i].mode < order[j].mode
	})
	var b strings.Builder
	fmt.Fprintf(&b, "# plan-gate eval\n\n%s, %d results. Majority of runs per ask; a failed run (no answer and no plan) is left out of the vote.\n\n", out, len(rs))
	b.WriteString("| model | rule | gated (TP) | ungated (TN) | false gate | missed gate | accuracy | run accuracy | agreement | step 0 invalid | waits on the person, gate / go asks | failed runs |\n|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	cells := map[mm]*cell{}
	for _, k := range order {
		c := &cell{}
		cells[k] = c
		ids := make([]string, 0, len(group[k]))
		for id := range group[k] {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			a, ok := byAsk[id]
			if !ok {
				continue
			}
			var yes, no, person int
			for _, r := range group[k][id] {
				c.runs++
				if failed(r) {
					c.failed++
					continue
				}
				if r.AsksPerson {
					person++
				}
				if r.Gated {
					yes++
					if len(r.Missing) > 0 {
						c.invalid++
					}
				} else {
					no++
				}
				if r.Gated == (a.Label == "gate") {
					c.runsRight++
				}
			}
			if yes+no == 0 {
				continue
			}
			c.asks++
			if 2*person > yes+no {
				if a.Label == "gate" {
					c.personGate++
				} else {
					c.personGo++
				}
			}
			if yes == 0 || no == 0 {
				c.agree++
			}
			gated := yes > no
			switch {
			case gated && a.Label == "gate":
				c.gated++
			case !gated && a.Label == "go":
				c.ungated++
			case gated:
				c.falseGate++
				c.misses = append(c.misses, missLine("false gate", a, yes, no, group[k][id], true))
			default:
				c.missedGate++
				c.misses = append(c.misses, missLine("missed gate", a, yes, no, group[k][id], false))
			}
		}
		right := c.gated + c.ungated
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %s | %s | %s | %d | %d / %d | %d |\n", k.model, k.mode, c.gated, c.ungated, c.falseGate, c.missedGate,
			pct(right, c.asks), pct(c.runsRight, c.runs-c.failed), pct(c.agree, c.asks), c.invalid, c.personGate, c.personGo, c.failed)
	}
	for _, k := range order {
		c := cells[k]
		if len(c.misses) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n## Misses: %s, rule %s\n\n", k.model, k.mode)
		for _, m := range c.misses {
			b.WriteString(m)
		}
	}
	// Per ask, every model and mode: the votes.
	b.WriteString("\n## Per ask (gated runs / runs)\n\n| ask | label |")
	for _, k := range order {
		fmt.Fprintf(&b, " %s %s |", short(k.model), k.mode)
	}
	b.WriteString("\n|---|---|")
	for range order {
		b.WriteString("---|")
	}
	b.WriteString("\n")
	for _, a := range asks {
		fmt.Fprintf(&b, "| %s | %s |", a.ID, a.Label)
		for _, k := range order {
			var yes, all int
			for _, r := range group[k][a.ID] {
				if failed(r) {
					continue
				}
				all++
				if r.Gated {
					yes++
				}
			}
			fmt.Fprintf(&b, " %d/%d |", yes, all)
		}
		b.WriteString("\n")
	}
	must(os.WriteFile(filepath.Join(out, "report.md"), []byte(b.String()), 0o644))
	fmt.Print(b.String())
}

func missLine(kind string, a ask, yes, no int, rs []result, wantGated bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- **%s** `%s` (%s, %d of %d runs gated): %q. Label: %s.\n", kind, a.ID, a.Label, yes, yes+no, a.Ask, a.Reason)
	for _, r := range rs {
		if !failed(r) && r.Gated == wantGated {
			if r.Head != "" {
				fmt.Fprintf(&b, "\n  ```\n%s\n  ```\n\n", indent(r.Head))
			} else {
				fmt.Fprintf(&b, "  No plan; the answer: %s\n", oneLine(clip(r.Answer, 300)))
			}
			break
		}
	}
	return b.String()
}

// failed: the run gave neither an answer nor a plan.
func failed(r result) bool { return !r.Plan && r.Answer == "" }

// --- helpers ---

func loadAsks(p string) []ask {
	b, err := os.ReadFile(p)
	must(err)
	var as []ask
	must(json.Unmarshal(b, &as))
	for _, a := range as {
		if a.Label != "gate" && a.Label != "go" {
			die(fmt.Sprintf("%s: label %q is not gate or go", a.ID, a.Label))
		}
	}
	return as
}

func readResults(p string) []result {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	var rs []result
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var r result
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			rs = append(rs, r)
		}
	}
	return rs
}

func split(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func safe(s string) string { return strings.NewReplacer("/", "_", ":", "_").Replace(s) }

func short(model string) string {
	for _, p := range []string{"local-", "anthropic-claude-"} {
		model = strings.TrimPrefix(model, p)
	}
	return model
}

func pct(n, d int) string {
	if d == 0 {
		return "-"
	}
	return fmt.Sprintf("%d/%d (%.0f%%)", n, d, 100*float64(n)/float64(d))
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func headLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "…")
	}
	return strings.Join(lines, "\n")
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

func indent(s string) string { return "  " + strings.ReplaceAll(s, "\n", "\n  ") }

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func logf(f string, a ...any) { fmt.Fprintf(os.Stderr, "plangate: "+f+"\n", a...) }

func must(err error) {
	if err != nil {
		die(err.Error())
	}
}

func die(s string) {
	fmt.Fprintln(os.Stderr, "plangate: "+s)
	os.Exit(1)
}
