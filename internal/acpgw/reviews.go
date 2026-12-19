package acpgw

// The session reviews in the background (docs/dun-acp.md "The session
// review"; docs/decisions.md "Session reviews: instant close, two
// background reviews, approve to submit"). Close… with review ticked
// archives the session and answers at once; the review starts after, on
// its own goroutine: the transcript is written, then the review runs as an
// engine no desk sees (reviewrun.go), listed in Background while it runs.
// What it found is kept beside the transcript.

import (
	"context"
	_ "embed"
	"regexp"

	"encoding/json"
	"fmt"
	"github.com/iodesystems/dun/internal/dunconfig"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// reviewRun is a review running now, as Background lists it.
type reviewRun struct {
	Key       string
	Kind      string
	Agent     string
	SessionID string
	Title     string
	Cwd       string
	Started   time.Time
	Pid       int
}

// reviewHub runs the reviews and keeps what runs.
type reviewHub struct {
	s      *Server
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	props *propStore // the proposals (reviewprops.go)

	mu   sync.Mutex
	runs map[string]*reviewRun
	// hook is told each run's phases ("start" before its engine starts,
	// "done" after it is gone): tests hold a run there.
	hook func(phase string, r reviewRun)
}

// reviewConfig is dun's config as the reviews read it (tests replace it).
func (s *Server) reviewConfig() dunconfig.DunConfig {
	if s.reviewConf != nil {
		return s.reviewConf()
	}
	return dunconfig.LoadConfigFile(dunconfig.ConfigPath())
}

func newReviewHub(s *Server) *reviewHub {
	ctx, cancel := context.WithCancel(context.Background())
	return &reviewHub{s: s, ctx: ctx, cancel: cancel, runs: map[string]*reviewRun{}, props: &propStore{home: func() string { return s.Home }}}
}

// close stops the runs and waits for their engines to be gone.
func (h *reviewHub) close() {
	h.cancel()
	h.wg.Wait()
}

func (h *reviewHub) phase(p string, r *reviewRun) {
	h.mu.Lock()
	f, c := h.hook, *r
	h.mu.Unlock()
	if f != nil {
		f(p, c)
	}
}

// running is the runs now, oldest first.
func (h *reviewHub) running() []reviewRun {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]reviewRun, 0, len(h.runs))
	for _, r := range h.runs {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.Before(out[j].Started) })
	return out
}

// background is the runs as Background's rows.
func (h *reviewHub) background() []bgItem {
	var out []bgItem
	for _, r := range h.running() {
		out = append(out, bgItem{Kind: "review", Key: r.Key, Agent: r.Agent, SessionID: r.SessionID, Cwd: r.Cwd,
			Title: reviewKindName(r.Kind) + ": " + r.Title, Owner: r.Title, Started: r.Started})
	}
	return out
}

func reviewKindName(kind string) string {
	switch kind {
	case reviewHarness:
		return "Harness review"
	case reviewProject:
		return "Project review"
	}
	return "Review"
}

// start reviews session sid of a (named title, in cwd) in the background.
// It returns at once, its runs listed (Background shows them from the
// close's answer on) and nothing started.
func (h *reviewHub) start(a *Agent, sid, title, cwd string) {
	if h.ctx.Err() != nil {
		return
	}
	runs := []*reviewRun{}
	for _, k := range reviewKinds {
		r := &reviewRun{Key: "review:" + a.Name + ":" + sid + ":" + k, Kind: k, Agent: a.Name, SessionID: sid, Title: title, Cwd: cwd, Started: time.Now()}
		h.mu.Lock()
		h.runs[r.Key] = r
		h.mu.Unlock()
		runs = append(runs, r)
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		h.review(a, sid, runs)
	}()
}

// review runs the reviews of one closed session, the harness's and the
// project's at once.
func (h *reviewHub) review(a *Agent, sid string, runs []*reviewRun) {
	s := h.s
	for _, r := range runs {
		h.phase("start", r)
	}
	tp, tsize, tlines, terr := s.writeReviewTranscript(a, sid)
	var wg sync.WaitGroup
	for _, r := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				h.mu.Lock()
				delete(h.runs, r.Key)
				h.mu.Unlock()
				h.phase("done", r)
			}()
			text, err := h.runOne(a, r, tp, tsize, tlines, terr)
			if err != nil {
				s.Logf("dun-acp: %s: %s review of %s failed: %v", a.Name, r.Kind, sid, err)
				h.appendLog(r.Kind, r.Cwd, fmt.Sprintf("%s | unknown | failed | %s", time.Now().UTC().Format("2006-01-02"), oneLine(err.Error(), 300)))
				return
			}
			h.found(a, r, text, tp)
		}()
	}
	wg.Wait()
}

// The review kinds, in the order they are listed.
const (
	reviewHarness = "harness"
	reviewProject = "project"
)

var reviewKinds = []string{reviewHarness, reviewProject}

//go:embed review_harness.md
var harnessReview string

// kindInstructions is review kind's instructions for a session in cwd and
// the file they came from ("" dun's own or the default).
func kindInstructions(kind, cwd string) (string, string) {
	if kind == reviewHarness {
		return strings.TrimSpace(harnessReview), ""
	}
	return reviewInstructions(cwd)
}

// logPath is review kind's log: dun's own under the gateway's home for the
// harness (friction that recurs across projects), the project's
// .dun/reviews.log for the project.
func (h *reviewHub) logPath(kind, cwd string) string {
	if kind == reviewHarness {
		if h.s.Home == "" {
			return ""
		}
		return filepath.Join(h.s.Home, "reviews", "harness.log")
	}
	return reviewLogPath(cwd)
}

// appendLog adds line to review kind's log.
func (h *reviewHub) appendLog(kind, cwd, line string) {
	p := h.logPath(kind, cwd)
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		h.s.Logf("dun-acp: review log %s: %v", p, err)
		return
	}
	defer f.Close()
	_, _ = f.WriteString(strings.ReplaceAll(line, "\n", " ") + "\n")
}

// runOne runs one review; the text the review said.
func (h *reviewHub) runOne(a *Agent, r *reviewRun, tp string, tsize, tlines int, terr error) (string, error) {
	s := h.s
	instr, from := kindInstructions(r.Kind, r.Cwd)
	var b strings.Builder
	fmt.Fprintf(&b, "The closed session: %q (%s, id %s), in %s.\n", r.Title, a.Name, r.SessionID, r.Cwd)
	switch {
	case terr != nil:
		fmt.Fprintf(&b, "Its transcript could not be written: %v.\n", terr)
	case tp == "":
		b.WriteString("The gateway has no transcript of it.\n")
	default:
		fmt.Fprintf(&b, "Its transcript (the person's and the agent's messages and the tool calls; no thoughts or tool output; %s, %d lines): %s\n", sizeText(int64(tsize)), tlines, tp)
		b.WriteString("Read it from the file; it is not pasted here.\n")
	}
	name := "The project's review log"
	if r.Kind == reviewHarness {
		name = "dun's harness review log (every project's)"
	}
	if tail := fileTail(h.logPath(r.Kind, r.Cwd), reviewLogTail); tail != "" {
		fmt.Fprintf(&b, "\n%s, its last lines:\n\n%s\n", name, tail)
	} else {
		fmt.Fprintf(&b, "\n%s is empty: this is its first review.\n", name)
	}
	src := "dun's harness review"
	if r.Kind == reviewProject {
		src = cmpOr(from, "the default project review")
	}
	head := fmt.Sprintf("[Session review instructions (%s), from dun-acp: the %s review of the closed session %q, in the background.]", src, r.Kind, r.Title)
	blocks := []json.RawMessage{
		instrPromptBlock("review", r.Title, from, head, instr+"\n\n"+reviewContract),
		textBlock(b.String()),
	}
	ctx, cancel := context.WithTimeout(h.ctx, reviewTimeout)
	defer cancel()
	e := &reviewEngine{agent: a, kind: r.Kind, cwd: r.Cwd, transcript: tp, sandbox: s.reviewSandboxRef(), logf: s.Logf}
	return e.run(ctx, [][]json.RawMessage{blocks}, func(pid int) {
		h.mu.Lock()
		r.Pid = pid
		h.mu.Unlock()
	})
}

// defaultProjectReview is the project review's instructions when the
// project has none of its own. docs/dun-acp.md "The session review"
// quotes it.
const defaultProjectReview = `Review the closed session below for friction in this project and its configuration for dun. Read its transcript first.

Identify:
1. Churn: repeated failures, re-discovery, wrong turns, and what caused each.
2. Hard-won research worth keeping.
3. Whether the project's rules, docs, helpers and tooling (AGENTS.md, CLAUDE.md, .dun, scripts, make targets) made this task easy and obvious for its complexity.

Read the review log first, and call out a task kind that recurs in it.

Propose changes to the project: rules (AGENTS.md or CLAUDE.md), docs, a helper script or make target, its dun configuration (.dun), or a fix in the project. Prefer a generic helper for the task kind over a one-off note: if the session had to work out how to do a kind of task, make that kind easy and obvious next time. Friction in dun itself (its tools, dunctl, its prompts, the plan and ask machinery) is not this review's: another review covers it, so do not propose a project workaround for a dun bug.`

// reviewContract is what every review is told of how it runs and what to
// answer, after its instructions.
const reviewContract = `How this review runs: in the background, on its own. You may read the closed session's folder and its transcript, nothing else. You cannot edit anything, run anything that changes a file, or ask anyone: every such request is refused, and no one sees it. Do not try.

Answer in this form. First a line "Task kind: " and the session's task in a few generic words (for example "add a DB migration", "fix a flaky test"). Then your proposals as a numbered list, one concrete change per item: the number, a one-line title, then a few lines saying what to change and why, citing what in the transcript showed it. For example:

Task kind: add a DB migration

1. A make target for DB migrations
   The session worked out the migration steps by trial (three failed runs); a "make migration NAME=…" target would make it one step.

If nothing is worth changing, put "No items." after the task kind line instead of the list.`

// reviewItem is one numbered proposal of a review.
type reviewItem struct {
	N     int    `json:"n"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	// Approved: the person approved it; Outcome what came of it (an
	// issue's id or link, a branch), Error why it failed.
	Approved bool   `json:"approved,omitempty"`
	Outcome  string `json:"outcome,omitempty"`
	Error    string `json:"error,omitempty"`
}

// reviewItemsMax is the most items a review delivers.
const reviewItemsMax = 16

var itemLine = regexp.MustCompile(`^ {0,3}(\d{1,2})[.)]\s+(.+)$`)

// parseReview reads a review's answer: its task kind, the text before its
// list, and its numbered items, in order from 1 (a number out of that
// order is part of the item before it: a list inside an item).
func parseReview(text string) (kind, summary string, items []reviewItem) {
	var pre []string
	var body []string
	flush := func() {
		if len(items) > 0 {
			items[len(items)-1].Body = strings.TrimSpace(dedent(body))
		}
		body = nil
	}
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if kind == "" && len(items) == 0 {
			if k, ok := strings.CutPrefix(strings.TrimSpace(l), "Task kind:"); ok {
				kind = strings.TrimSpace(k)
				continue
			}
		}
		if m := itemLine.FindStringSubmatch(l); m != nil && m[1] == fmt.Sprint(len(items)+1) && len(items) < reviewItemsMax {
			flush()
			items = append(items, reviewItem{N: len(items) + 1, Title: strings.TrimSpace(strings.Trim(strings.TrimSpace(m[2]), "*_"))})
			continue
		}
		if len(items) == 0 {
			pre = append(pre, l)
		} else {
			body = append(body, l)
		}
	}
	flush()
	summary = strings.TrimSpace(strings.Join(pre, "\n"))
	if strings.EqualFold(strings.TrimSuffix(summary, "."), "no items") {
		summary = ""
	}
	return kind, summary, items
}

// dedent takes the indent all of ls's non-blank lines share off them.
func dedent(ls []string) string {
	ind := -1
	for _, l := range ls {
		if strings.TrimSpace(l) == "" {
			continue
		}
		n := len(l) - len(strings.TrimLeft(l, " \t"))
		if ind < 0 || n < ind {
			ind = n
		}
	}
	out := make([]string, len(ls))
	for i, l := range ls {
		if len(l) >= ind && ind > 0 {
			l = l[ind:]
		}
		out[i] = strings.TrimRight(l, " \t")
	}
	return strings.Join(out, "\n")
}

// scrubProject takes the project's details out of a harness review's text:
// the project's folder (and its checkout's top) is "<project>", the home
// folder "~", and the checkout's name, as a word, "<project>" too (but
// dun's own).
func scrubProject(text, cwd string) string {
	var roots []string
	add := func(p string) {
		if p == "" || p == string(filepath.Separator) {
			return
		}
		roots = append(roots, filepath.Clean(p))
		if r, err := filepath.EvalSymlinks(p); err == nil && r != filepath.Clean(p) {
			roots = append(roots, r)
		}
	}
	top := filepath.Dir(filepath.Dir(reviewLogPath(cwd))) // the checkout's top, else the folder
	add(cwd)
	add(top)
	sort.Slice(roots, func(i, j int) bool { return len(roots[i]) > len(roots[j]) })
	for _, r := range roots {
		text = strings.ReplaceAll(text, r, "<project>")
	}
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		text = strings.ReplaceAll(text, home, "~")
	}
	for _, n := range []string{filepath.Base(top), filepath.Base(cwd)} {
		if len(n) < 3 || strings.EqualFold(n, "dun") || n == "." {
			continue
		}
		text = regexp.MustCompile(`\b`+regexp.QuoteMeta(n)+`\b`).ReplaceAllString(text, "<project>")
	}
	return text
}

// found keeps what review r found, beside its transcript, logs it and
// delivers it.
func (h *reviewHub) found(a *Agent, r *reviewRun, text, transcript string) {
	s := h.s
	if r.Kind == reviewHarness {
		text = scrubProject(text, r.Cwd)
	}
	kind, summary, items := parseReview(text)
	if s.Home != "" {
		p := filepath.Join(s.Home, "reviews", a.Name, strings.TrimSuffix(logFileName(r.SessionID), ".jsonl")+"."+r.Kind+".md")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err == nil {
			_ = os.WriteFile(p, []byte(text+"\n"), 0o600)
		}
	}
	h.appendLog(r.Kind, r.Cwd, logLine(kind, items))
	h.deliver(r, transcript, kind, summary, items) // reviewprops.go: to Waiting on you, or nothing
	s.Logf("dun-acp: %s: %s review of %s done: %d items", a.Name, r.Kind, r.SessionID, len(items))
}

// logLine is a review's line in its log: the date, the task kind, and its
// items' titles, or none.
func logLine(kind string, items []reviewItem) string {
	var ts []string
	for _, it := range items {
		ts = append(ts, fmt.Sprintf("%d. %s", it.N, it.Title))
	}
	found := "none"
	if len(ts) > 0 {
		found = strings.Join(ts, "; ")
	}
	return fmt.Sprintf("%s | %s | proposed | %s", time.Now().UTC().Format("2006-01-02"), cmpOr(kind, "unknown"), found)
}
