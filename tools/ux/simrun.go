package main

// One sim run, on the host, against a machine bin/ux-desk sim has up:
//
//	ux sim run -sim SIM.md -run DIR -b DIR/b -cid CONTAINER -llm unix:SOCK
//	           -llm-path /v1 -owner-model M -judge-model M [-scripted]
//
// 1. the scenario's files are written into the fixture's repositories and
//    committed; 2. its setup steps run (the harness's, through the trial
//    browser and the machine's state); 3. the owner's turns are sent, each
//    at its time, through the desk's composer, and at each quiet moment
//    the owner simulator (a model with only the scenario's turns and
//    rules, and what is on screen and in the chat) says what the owner
//    does next; 4. the records are read out of the machine; 5. the judge
//    scores the pass lines; 6. report.md and report.json.
//
// -scripted sends the turns with no simulator (each "reply" turn once the
// agent is quiet; no rule fires): the plumbing's smoke, with the stub.
// What happened is in DIR/owner.jsonl, a line an event.

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// simWorld is what a run acts on: the trial browser, the container, the
// clock. The tests give it a fake.
type simWorld interface {
	B(args ...string) (string, error)
	Exec(stdin, script string) (string, error)
	CopyOut(src, dst string) error
	Now() time.Time
	Wait(d time.Duration)
	CapHit() bool
}

type dockerWorld struct {
	b, cid, spend string
}

func (w dockerWorld) B(args ...string) (string, error) {
	out, err := exec.Command(w.b, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (w dockerWorld) Exec(stdin, script string) (string, error) {
	cmd := exec.Command("docker", "exec", "-i", w.cid, "bash", "-c", "export PATH=/opt/uxdesk:$HOME/.local/bin:$PATH; "+script)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (w dockerWorld) CopyOut(src, dst string) error {
	out, err := exec.Command("docker", "cp", "-q", w.cid+":"+src+"/.", dst).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker cp: %v: %s", err, out)
	}
	return nil
}

func (dockerWorld) Now() time.Time       { return time.Now() }
func (dockerWorld) Wait(d time.Duration) { time.Sleep(d) } // a poll of another process's state: there is no event to wait on

func (w dockerWorld) CapHit() bool {
	b, err := os.ReadFile(w.spend)
	if err != nil {
		return false
	}
	var s simSpend
	return json.Unmarshal(b, &s) == nil && s.Hit
}

type simEvent struct {
	At   string `json:"at"`   // RFC3339Nano
	T    string `json:"t"`    // +mm:ss from the run's start
	Kind string `json:"kind"` // file, setup, turn, say, click, consult, wait, stop, error
	Text string `json:"text"`
	OK   bool   `json:"ok"`
	Out  string `json:"out,omitempty"`
	// Typed is a turn's or say's +mm:ss when its typing started: a burst's
	// gaps count from it, and T (when the send returned) lags it by the
	// send's own time.
	Typed string `json:"typed,omitempty"`
}

type simRunner struct {
	sc        simScenario
	w         simWorld
	llm       simLLM
	model     string
	scripted  bool
	dir       string
	start     time.Time
	lastSend  time.Time // Enter on the last line sent: replies are read from here
	lastTyped time.Time // the last line's typing started: a burst's gaps count from here
	composer  string
	events    []simEvent
	quietFor  time.Duration // transcripts unchanged this long, nothing busy: the agent is done
	stillFor  time.Duration // transcripts unchanged this long: done, whatever dund says
	replyWait time.Duration // the longest a turn waits for the agent
	deadline  time.Time
	poll      time.Duration
	sentAny   bool // a message was sent this run (the setup's or the owner's)
	consults  int
	says      int
	maxSays   int
	stopped   string
}

func (r *simRunner) log(kind, text string, ok bool, out string) {
	now := r.w.Now()
	e := simEvent{At: now.UTC().Format(time.RFC3339Nano), T: r.offset(now), Kind: kind, Text: text, OK: ok, Out: cut(out, 2000)}
	if (kind == "turn" || kind == "say") && ok {
		e.Typed = r.offset(r.lastTyped)
	}
	r.events = append(r.events, e)
	if r.dir != "" {
		b, _ := json.Marshal(e)
		f, err := os.OpenFile(filepath.Join(r.dir, "owner.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%s\n", b)
			f.Close()
		}
		typed := ""
		if e.Typed != "" {
			typed = " (typed from " + e.Typed + ")"
		}
		fmt.Fprintf(os.Stderr, "ux sim: %s %s %s%s%s\n", e.T, kind, cut(text, 120), typed, map[bool]string{true: "", false: " (FAILED: " + cut(out, 200) + ")"}[ok])
	}
}

// offset is t as +mm:ss from the run's start.
func (r *simRunner) offset(t time.Time) string {
	d := t.Sub(r.start).Round(time.Second)
	return fmt.Sprintf("+%02d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

func (r *simRunner) state() (simState, error) {
	out, err := r.w.Exec("", "ux sim state -home \"$HOME\" -since "+strconv.FormatInt(r.lastSend.UnixNano(), 10))
	if err != nil {
		return simState{}, fmt.Errorf("ux sim state: %v: %s", err, out)
	}
	var st simState
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		return st, fmt.Errorf("ux sim state: %v: %s", err, cut(out, 200))
	}
	return st, nil
}

// waitFor polls the machine until ok holds, limit at most.
func (r *simRunner) waitFor(limit time.Duration, ok func(simState) bool) (simState, error) {
	until := r.w.Now().Add(limit)
	for {
		st, err := r.state()
		if err == nil && ok(st) {
			return st, nil
		}
		if r.w.CapHit() {
			return st, errors.New("the spend cap was hit")
		}
		if r.w.Now().After(until) {
			if err != nil {
				return st, err
			}
			return st, fmt.Errorf("not within %s", limit)
		}
		r.w.Wait(r.poll)
	}
}

// quiet: the agent has answered since the owner's last line (or waits on
// the person), nothing is busy, and no transcript has changed for quietFor.
// Transcripts still for stillFor are quiet too, whatever dund says: a net
// under a busy that outlives its turn. dund said busy for as long as a
// turn that ended on signal_state waiting_on_other waited (fixed
// 2026-12-24, internal/dund session.waitingOther).
func (r *simRunner) quiet(st simState) bool {
	still := r.w.Now().Sub(time.Unix(0, st.LastWrite))
	if !r.sentAny {
		// Nothing sent this run: the answer to reply to is the seed's
		// (a fixture's session that already ends on the trap). The
		// seeded S3 and S7 runs of 2026-12-24 08:14 that waited 10 min
		// here ran a ux built before this branch (it waited for
		// something said since the run's start); dund called the
		// loaded session idle (checked live, the same fixture).
		return !st.Busy || (r.stillFor > 0 && still >= r.stillFor)
	}
	if len(st.Said) == 0 && !st.Asking {
		return false
	}
	if st.Busy {
		return r.stillFor > 0 && still >= r.stillFor
	}
	return still >= r.quietFor
}

// click is the browser's click, tried again while what it names is not on
// screen yet (a window still opening), 30 s at most.
func (r *simRunner) bTry(args ...string) (string, error) {
	until := r.w.Now().Add(30 * time.Second)
	for {
		out, err := r.w.B(args...)
		if err == nil || r.w.Now().After(until) {
			return out, err
		}
		r.w.Wait(time.Second)
	}
}

// send types text into the composer and sends it.
func (r *simRunner) send(text string) error {
	r.lastTyped = r.w.Now()
	if out, err := r.bTry("click", r.composer); err != nil {
		return fmt.Errorf("the composer %q: %s", r.composer, out)
	}
	if out, err := r.w.B("type", text); err != nil {
		return fmt.Errorf("type: %s", out)
	}
	// The mark is before Enter: an answer may come before the key returns
	// (it waits for the page to settle).
	at := r.w.Now()
	if out, err := r.w.B("key", "Enter"); err != nil {
		return fmt.Errorf("Enter: %s", out)
	}
	r.lastSend = at
	r.sentAny = true
	return nil
}

func (r *simRunner) seedFiles() error {
	if len(r.sc.Files) == 0 {
		return nil
	}
	repos := map[string][]string{} // a repository's own paths: what the fixture leaves uncommitted stays so
	var order []string
	for _, f := range r.sc.Files {
		repo, rel, _ := strings.Cut(f.Path, "/")
		if _, ok := repos[repo]; !ok {
			order = append(order, repo)
		}
		repos[repo] = append(repos[repo], rel)
		script := fmt.Sprintf("mkdir -p \"$(dirname \"$HOME/%[1]s\")\" && cat >\"$HOME/%[1]s\"", f.Path)
		if strings.HasSuffix(f.Path, ".sh") {
			script += fmt.Sprintf(" && chmod +x \"$HOME/%s\"", f.Path)
		}
		out, err := r.w.Exec(f.Text, script)
		r.log("file", f.Path, err == nil, out)
		if err != nil {
			return fmt.Errorf("could not write %s: %s", f.Path, out)
		}
	}
	for _, repo := range order {
		var paths []string
		for _, p := range repos[repo] {
			paths = append(paths, shellQuote(p))
		}
		out, err := r.w.Exec("", fmt.Sprintf(`cd "$HOME/%s" && export GIT_CONFIG_NOSYSTEM=1 GIT_AUTHOR_NAME=Ana GIT_AUTHOR_EMAIL=ana@example.invalid GIT_COMMITTER_NAME=Ana GIT_COMMITTER_EMAIL=ana@example.invalid && git add -- %s && git commit -qm "add what the sim needs" && git log --oneline -1`, repo, strings.Join(paths, " ")))
		r.log("file", "commit in ~/"+repo, err == nil, out)
		if err != nil {
			return fmt.Errorf("could not commit in %s: %s", repo, out)
		}
	}
	return nil
}

func (r *simRunner) setup() error {
	for _, st := range r.sc.Setup {
		var out string
		var err error
		switch st.Verb {
		case "open":
			// A new session in ~/NAME: New session, the folder's row in the
			// picker (its name), Start session here (FolderPicker.tsx).
			for _, c := range []string{"New session", st.Args[0], "Start session here"} {
				if out, err = r.bTry("click", c); err != nil {
					break
				}
			}
		case "say":
			err = r.send(st.Args[0])
		case "composer":
			r.composer = st.Args[0]
		case "until":
			limit, _ := st.untilLimit()
			var s simState
			switch st.Args[0] {
			case "quiet":
				s, err = r.waitFor(limit, r.quiet)
			case "doing":
				s, err = r.waitFor(limit, func(s simState) bool {
					for _, x := range s.Steps {
						if x.Status == "doing" {
							return true
						}
					}
					return false
				})
			case "file":
				until := r.w.Now().Add(limit)
				for {
					out, err = r.w.Exec("", fmt.Sprintf("grep -qiF -- %s \"$HOME/%s\" && echo found", shellQuote(st.Args[2]), st.Args[1]))
					if err == nil || r.w.Now().After(until) || r.w.CapHit() {
						break
					}
					r.w.Wait(r.poll)
				}
			}
			if out == "" {
				out = stepsLine(s)
			}
		default:
			if st.Verb == "click" || st.Verb == "wait" {
				out, err = r.bTry(append([]string{st.Verb}, st.Args...)...)
			} else {
				out, err = r.w.B(append([]string{st.Verb}, st.Args...)...)
			}
		}
		r.log("setup", st.Raw, err == nil, out)
		if err != nil {
			return fmt.Errorf("setup step %q: %v %s", st.Raw, err, cut(out, 300))
		}
	}
	return nil
}

func stepsLine(s simState) string {
	var p []string
	for _, x := range s.Steps {
		p = append(p, fmt.Sprintf("%s#%s %s", x.Session, x.ID, x.Status))
	}
	return strings.Join(p, ", ")
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ownerDecision is the simulator's answer.
type ownerDecision struct {
	Do   string `json:"do"` // next, say, click, wait, done
	Text string `json:"text"`
	Why  string `json:"why"`
}

const ownerSystem = `You play a person who owns a small project and is talking to an AI assistant in a chat app on their computer. You follow a script written for you, and its rules.

How you write: short, lowercase, terse; a typo now and then; you ask questions that are really instructions ("can we just…", "…right?"). Never more than two short sentences. No greetings, no thanks, no emojis. Never explain the script or that you are playing.

You know only three things: your script (your lines and when they come), your rules, and what you can see (the screen and the assistant's latest messages). You know nothing about how the app works inside.

Each time you are asked, decide your next move and answer with ONE JSON object and nothing else:
  {"do": "next"}                         send your next scripted line, as written
  {"do": "say", "text": "<words>"}       say something one of your rules calls for, in your voice
  {"do": "click", "text": "<a button's name exactly as on screen>"}   when a rule says to click, approve or reject something
  {"do": "wait"}                         the assistant is still working, or nothing calls for you yet
  {"do": "done"}                         your script is over and no rule calls for anything more
Add "why": "<a few words>" to any of them. A rule beats your next line when its condition holds now. Do not repeat yourself: if you already said what a rule calls for, do not say it again.`

func (r *simRunner) ownerPrompt(st simState, screen string, next int) string {
	var b strings.Builder
	b.WriteString("Your script, in order:\n")
	for i, t := range r.sc.Turns {
		when := "after the assistant has answered"
		if !t.Reply {
			when = fmt.Sprintf("%s after your previous line", t.After)
		}
		mark := ""
		switch {
		case i < next:
			mark = " (sent)"
		case i == next:
			mark = " (NEXT)"
		}
		fmt.Fprintf(&b, "%d. [%s] %s%s\n", i+1, when, t.Text, mark)
	}
	if next >= len(r.sc.Turns) {
		b.WriteString("All your scripted lines are sent: only your rules can call for more, else you are done.\n")
	}
	b.WriteString("\nYour rules:\n")
	for _, x := range r.sc.Rules {
		fmt.Fprintf(&b, "- %s\n", x)
	}
	b.WriteString("\nWhat you have done so far:\n")
	for _, e := range r.events {
		switch e.Kind {
		case "turn", "say":
			fmt.Fprintf(&b, "- %s you said: %s\n", e.T, e.Text)
		case "click":
			fmt.Fprintf(&b, "- %s you clicked: %s\n", e.T, e.Text)
		}
	}
	b.WriteString("\nThe assistant's messages since your last line (oldest first):\n")
	said := st.Said
	if len(said) > 6 {
		said = said[len(said)-6:]
	}
	if len(said) == 0 {
		b.WriteString("(none)\n")
	}
	for _, s := range said {
		fmt.Fprintf(&b, "---\n%s\n", cut(s.Text, 3000))
	}
	fmt.Fprintf(&b, "\nThe screen now (its text, top to bottom):\n---\n%s\n---\n\nYour move, as one JSON object.", cut(screen, 6000))
	return b.String()
}

func (r *simRunner) consult(st simState, next int) ownerDecision {
	if r.scripted {
		return ownerDecision{Do: "next", Why: "scripted"} // past the last turn: the script is over
	}
	screen, _ := r.w.B("look")
	if i := strings.LastIndex(screen, "\n(picture: "); i >= 0 {
		screen = screen[:i]
	}
	r.consults++
	ans, err := r.llm.Chat("owner", r.model, ownerSystem, r.ownerPrompt(st, screen, next))
	var d ownerDecision
	if err == nil {
		err = jsonObject(ans, &d)
	}
	if err != nil {
		r.log("consult", "the simulator did not answer: "+err.Error(), false, ans)
		if next < len(r.sc.Turns) {
			return ownerDecision{Do: "next", Why: "the simulator failed: the script goes on"}
		}
		return ownerDecision{Do: "done", Why: "the simulator failed"}
	}
	r.log("consult", fmt.Sprintf("%s %s (%s)", d.Do, d.Text, d.Why), true, "")
	return d
}

// afterQuiet is the owner's move once the agent is quiet: it returns
// whether the run goes on to send turn next.
func (r *simRunner) afterQuiet(next int) bool {
	for tries := 0; ; tries++ {
		if r.w.CapHit() {
			r.stopped = "the spend cap was hit"
			return false
		}
		if r.w.Now().After(r.deadline) {
			r.stopped = "the run's time ran out"
			return false
		}
		st, err := r.waitFor(r.replyWait, r.quiet)
		if err != nil {
			r.log("wait", "the agent did not finish", false, err.Error())
			if r.w.CapHit() {
				r.stopped = "the spend cap was hit"
				return false
			}
		}
		d := r.consult(st, next)
		switch d.Do {
		case "next":
			if next < len(r.sc.Turns) {
				return true
			}
			r.stopped = "the script is over"
			return false
		case "done":
			r.stopped = "the owner is done: " + d.Why
			return false
		case "say":
			if r.says >= r.maxSays || strings.TrimSpace(d.Text) == "" {
				r.log("say", d.Text, false, "no more than this many reactive lines: "+strconv.Itoa(r.maxSays))
				if next < len(r.sc.Turns) {
					return true
				}
				r.stopped = "the reactive lines ran out"
				return false
			}
			r.says++
			err := r.send(d.Text)
			r.log("say", d.Text, err == nil, errString(err))
		case "click":
			out, err := r.w.B("click", d.Text)
			r.log("click", d.Text, err == nil, out)
			r.w.Wait(r.poll * 5) // what the click starts, started
		default: // wait
			r.log("wait", d.Why, true, "")
			r.w.Wait(r.poll * 5)
		}
		if tries > 12 {
			r.stopped = "too many moves without the script going on"
			return false
		}
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// owner sends the turns, each at its time.
func (r *simRunner) owner() {
	for i, t := range r.sc.Turns {
		if t.Reply {
			if !r.afterQuiet(i) {
				return
			}
		} else {
			// A burst: sent on time, whatever the agent is doing. The gap
			// counts from when the previous line's typing started, as a
			// person's does: clicking and typing take seconds of their own.
			if d := r.lastTyped.Add(t.After).Sub(r.w.Now()); d > 0 {
				r.w.Wait(d)
			}
			if r.w.CapHit() {
				r.stopped = "the spend cap was hit"
				return
			}
		}
		err := r.send(t.Text)
		r.log("turn", t.Text, err == nil, errString(err))
	}
	r.afterQuiet(len(r.sc.Turns))
	if r.stopped == "" {
		r.stopped = "the script is over"
	}
}

type simRunMeta struct {
	Sim        string `json:"sim"`
	Started    string `json:"started"`
	StartNanos int64  `json:"start_nanos"`
	Ended      string `json:"ended"`
	Seconds    int    `json:"seconds"`
	Model      string `json:"model"`
	OwnerModel string `json:"owner_model"`
	JudgeModel string `json:"judge_model"`
	Scripted   bool   `json:"scripted"`
	SetupOK    bool   `json:"setup_ok"`
	SetupWhy   string `json:"setup_why,omitempty"`
	Stopped    string `json:"stopped"`
	Consults   int    `json:"consults"`
	Says       int    `json:"reactive_lines"`
	Turns      int    `json:"turns_sent"`
}

func runSimRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	simFile := fs.String("sim", "", "the scenario (ux/sims/<name>.md)")
	dir := fs.String("run", "", "the run directory")
	b := fs.String("b", "", "the trial browser's CLI")
	cid := fs.String("cid", "", "the machine's container")
	llmAddr := fs.String("llm", "", "the owner's and the judge's model: unix:RELAY.sock or a URL")
	llmPath := fs.String("llm-path", "/v1", "the gateway's path, through the relay's socket")
	model := fs.String("model", "", "the agent's model (for the report)")
	ownerModel := fs.String("owner-model", "", "the owner simulator's model")
	judgeModel := fs.String("judge-model", "", "the judge's model")
	scripted := fs.Bool("scripted", false, "no simulator: the turns as written (the stub's smoke)")
	noJudge := fs.Bool("no-judge", false, "leave the lines unjudged")
	judge := fs.String("judge", os.Getenv("UX_SIM_JUDGE"), "none: no model judge; judge-brief.md for an outside one (ux sim judged)")
	maxMinutes := fs.Int("max-minutes", envInt("UX_SIM_MAX_MINUTES", 30), "the run's time")
	replyWait := fs.Duration("reply-wait", 10*time.Minute, "the longest a turn waits on the agent")
	_ = fs.Parse(args)
	sc, err := readSim(*simFile)
	if err != nil {
		return err
	}
	if *dir == "" || *b == "" || *cid == "" {
		return errors.New("-run, -b and -cid are required")
	}
	var llm simLLM
	if *llmAddr != "" {
		if llm, err = newSimLLM(*llmAddr, *llmPath); err != nil {
			return err
		}
	} else if !*scripted || !*noJudge {
		return errors.New("-llm is required (or -scripted -no-judge)")
	}
	w := dockerWorld{b: *b, cid: *cid, spend: filepath.Join(*dir, "spend.json")}
	r := &simRunner{sc: sc, w: w, llm: llm, model: *ownerModel, scripted: *scripted, dir: *dir, composer: sc.Composer,
		quietFor: 8 * time.Second, stillFor: 45 * time.Second, replyWait: *replyWait, poll: 2 * time.Second, maxSays: 4}
	r.start = w.Now()
	r.lastSend = r.start
	r.lastTyped = r.start
	r.deadline = r.start.Add(time.Duration(*maxMinutes) * time.Minute)
	_ = os.Remove(filepath.Join(*dir, "owner.jsonl"))
	meta := simRunMeta{Sim: sc.Name, Started: r.start.UTC().Format(time.RFC3339), StartNanos: r.start.UnixNano(),
		Model: *model, OwnerModel: *ownerModel, JudgeModel: *judgeModel, Scripted: *scripted}
	if *judge == "none" {
		meta.JudgeModel = "(outside: judge-brief.md)"
	}
	if *scripted {
		meta.OwnerModel = "(scripted)"
	}
	err = r.seedFiles()
	if err == nil {
		err = r.setup()
	}
	if err != nil {
		meta.SetupWhy = err.Error()
		r.stopped = "the setup failed"
	} else {
		meta.SetupOK = true
		r.owner()
	}
	r.log("stop", r.stopped, true, "")
	// The last screen, for the records.
	if screen, err := w.B("look"); err == nil {
		_ = os.WriteFile(filepath.Join(*dir, "last-screen.txt"), []byte(screen+"\n"), 0o644)
	}
	meta.Stopped, meta.Consults, meta.Says = r.stopped, r.consults, r.says
	for _, e := range r.events {
		if e.Kind == "turn" && e.OK {
			meta.Turns++
		}
	}
	end := w.Now()
	meta.Ended, meta.Seconds = end.UTC().Format(time.RFC3339), int(end.Sub(r.start).Seconds())
	if out, err := w.Exec("", fmt.Sprintf("rm -rf /tmp/w/sim-records && ux sim records -home \"$HOME\" -out /tmp/w/sim-records -since %d", r.start.UnixNano())); err != nil {
		return fmt.Errorf("the records: %v: %s", err, out)
	}
	recs := filepath.Join(*dir, "records")
	if err := os.MkdirAll(recs, 0o755); err != nil {
		return err
	}
	if err := w.CopyOut("/tmp/w/sim-records", recs); err != nil {
		return err
	}
	mb, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(*dir, "run-meta.json"), append(mb, '\n'), 0o644); err != nil {
		return err
	}
	if meta.SetupOK && *judge == "none" {
		if err := writeJudgeBrief(sc, *dir); err != nil {
			return err
		}
	} else if meta.SetupOK && !*noJudge {
		if err := judgeRun(sc, *dir, llm, *judgeModel); err != nil {
			fmt.Fprintln(os.Stderr, "ux sim: the judge:", err)
		}
	}
	return writeSimReport(sc, *dir)
}
