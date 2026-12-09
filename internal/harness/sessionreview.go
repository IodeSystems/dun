package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/numfmt"
)

// /session-review [id] (Carl 2026-12-09, aw4 i_1m9e5hwka46hwq6s7rg3z9): the
// breakdown Carl wrote by hand after a session that thrashed: where, why,
// and what would prevent it. docs/lean.md "Session review".
//
//  1. Facts, from the log, no model (reviewFacts): repeated failing calls,
//     fail streaks (skill extraction's churn), loop cuts, edits undone or
//     redone, failing test and build runs, retries and timeouts, stretches
//     with no file change, and each turn's calls, tokens and wall time.
//  2. One side call (kind "review") over the facts and transcript excerpts
//     around them, bounded as /journal now bounds its record (boundLines).
//     The model writes Thrash and churn, What would prevent it, Keep.
//  3. Each [skill] item can go to skill extraction: /session-review extract
//     <n>|all, the person's act; never automatic.
//
// The review is shown and saved beside the session, <session>.reviewN.md.
// The log is the session file and its recap archives; a folded span is a
// summary there, so its calls are not in the facts (the count of folds is).
// Sub-agents' logs are not read.

// Detector thresholds.
const (
	reviewRepeatMin  = 3  // the same failure, same target: a repeated failing call
	reviewRunFailMin = 2  // failed test or build runs of one target
	reviewHotEdits   = 5  // edits to one file: redone
	reviewIdleCalls  = 20 // calls in a row with no file change
	reviewListMax    = 12 // episodes of one kind the facts list

	reviewEntryMax  = 600   // one entry in the excerpts, runes
	reviewUserMax   = 1200  // a user message in the excerpts
	reviewPromptMax = 60000 // the excerpts, runes: under half a small window
	reviewContext   = 1     // entries kept beside each episode's own
)

// reviewCall is one tool call and its result.
type reviewCall struct {
	N              int // 1-based, in log order
	Turn           int
	Tool, Target   string
	Args, Out      string
	Failed, Result bool // Result: a result was logged
	At             int64
	idx            []int // the call's and the result's entries
}

// ReviewEpisode is one thing the facts found.
type ReviewEpisode struct {
	Kind     string `json:"kind"`
	From, To int    `json:"-"` // turns
	Calls    []int  `json:"calls,omitempty"`
	Text     string `json:"text"`
	idx      []int
	calls    []reviewCall
}

// ReviewTurn is one turn's numbers: from a person's message to the next.
type ReviewTurn struct {
	N                         int
	Ask                       string
	Calls, Failed, Rounds     int
	Prompt, Cached, Generated int
	Wall                      time.Duration
}

// ReviewFacts is what the log says, with no model.
type ReviewFacts struct {
	Entries, Calls, Failed, Folds, Recaps int
	Wall                                  time.Duration
	Turns                                 []ReviewTurn
	Episodes                              []ReviewEpisode
}

// Episode kinds, in the order the facts list them.
const (
	epLoopCut   = "loop cut"
	epStreak    = "fail streak"
	epRepeat    = "repeated failure"
	epRunFail   = "failing runs"
	epUndone    = "edit undone"
	epRedone    = "file redone"
	epRetry     = "retry"
	epTimeout   = "timeout"
	epNoProgess = "no file change"
)

var reviewKindOrder = []string{epLoopCut, epStreak, epRepeat, epRunFail, epUndone, epRedone, epRetry, epTimeout, epNoProgess}

// loopCutHead starts dun's loop-guard refusal (loopRefusal).
const loopCutHead = "ERROR: this call was NOT run. You have now called"

var (
	buildCmdRe   = regexp.MustCompile(`(?i)^\s*(go\s+(build|vet)|make(\s|$)|npm\s+run\s+(build|lint|typecheck)|tsc\b|cargo\s+(build|check|clippy)|gradle|mvn|cmake|golangci-lint)`)
	undoCmdRe    = regexp.MustCompile(`\bgit\s+(checkout\s+--|checkout\s+\S+\s+--|restore|stash(\s|$)|reset\s+--hard)`)
	timeoutRe    = regexp.MustCompile(`(?i)timed out|timeout|deadline exceeded|\[exit: killed`)
	reviewDigits = regexp.MustCompile(`[0-9]+`)
)

// reviewExec: the call ran a command (lean's bash, exec).
func reviewExec(tool string) bool { return tool == leanBash || tool == "exec" }

// reviewFailed reads a result as the ledger does (ToolFailed), lean's bash
// as exec.
func reviewFailed(tool, out string) bool {
	if reviewExec(tool) {
		tool = "exec"
	}
	return ToolFailed(tool, out) || strings.HasPrefix(strings.TrimSpace(out), "ERROR")
}

// reviewCommand is a call's command, "" for none.
func reviewCommand(args string) string {
	var a struct {
		Command string `json:"command"`
		Cmd     string `json:"cmd"`
	}
	_ = json.Unmarshal([]byte(args), &a)
	return strings.TrimSpace(a.Command + a.Cmd)
}

// errLine is what a failure says, for grouping: its first line naming an
// error, else its first line; numbers are N, so line numbers do not split it.
func errLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	pick := ""
	for _, l := range lines {
		ll := strings.ToLower(l)
		if strings.Contains(ll, "error") || strings.Contains(ll, "fail") || strings.Contains(ll, "panic") || strings.Contains(ll, "not found") {
			pick = l
			break
		}
	}
	if pick == "" && len(lines) > 0 {
		pick = lines[0]
	}
	return reviewDigits.ReplaceAllString(workClip(pick, 160), "N")
}

// reviewCalls pairs the log's calls with their results and numbers the
// turns: a person's message (not one typed mid-turn) starts one.
func reviewCalls(entries []agent.Entry) (calls []reviewCall, turnOf []int) {
	turnOf = make([]int, len(entries))
	byID := map[string]int{}
	turn := 0
	for i, e := range entries {
		if e.Kind == agent.KindUser && !midTurnUser(e) {
			turn++
		}
		turnOf[i] = max(turn, 1)
		switch e.Kind {
		case agent.KindToolCall:
			c := reviewCall{N: len(calls) + 1, Turn: turnOf[i], Tool: e.ToolName, Target: skillTarget(e.ToolName, e.Content),
				Args: e.Content, At: e.CreatedAt, idx: []int{i}}
			if e.ToolCallID != "" {
				byID[e.ToolCallID] = len(calls)
			}
			calls = append(calls, c)
		case agent.KindToolResult:
			k, ok := byID[e.ToolCallID]
			if !ok {
				continue
			}
			c := &calls[k]
			c.Out, c.Result, c.idx = e.Content, true, append(c.idx, i)
			c.Failed = reviewFailed(c.Tool, e.Content)
		}
	}
	return calls, turnOf
}

// reviewFacts gathers the facts from entries, oldest first.
func reviewFacts(entries []agent.Entry) ReviewFacts {
	f := ReviewFacts{Entries: len(entries)}
	calls, turnOf := reviewCalls(entries)
	f.Calls = len(calls)
	if len(entries) > 1 {
		f.Wall = time.Duration(entries[len(entries)-1].CreatedAt - entries[0].CreatedAt)
	}
	f.Turns = reviewTurns(entries, turnOf, calls)
	add := func(ep ReviewEpisode) {
		for _, c := range ep.calls {
			ep.Calls = append(ep.Calls, c.N)
			ep.idx = append(ep.idx, c.idx...)
			if ep.From == 0 || c.Turn < ep.From {
				ep.From = c.Turn
			}
			ep.To = max(ep.To, c.Turn)
		}
		for _, i := range ep.idx {
			if ep.From == 0 || turnOf[i] < ep.From {
				ep.From = turnOf[i]
			}
			ep.To = max(ep.To, turnOf[i])
		}
		f.Episodes = append(f.Episodes, ep)
	}
	for _, c := range calls {
		if c.Failed {
			f.Failed++
		}
	}

	// The log's own marks: folds, recap citations, loop cuts, repairs,
	// turn errors.
	for i, e := range entries {
		switch {
		case e.Kind == agent.KindCompaction:
			f.Folds++
		case e.Kind == kindRecap:
			f.Recaps++
		case e.Kind == agent.KindNotification && (e.Tag == "tool_loop" || e.Tag == "repetition"):
			add(ReviewEpisode{Kind: epLoopCut, Text: "agentkit cut a " + strings.ReplaceAll(e.Tag, "_", " ") + ": " + headLine(e.Content, 140), idx: []int{i}})
		case e.Kind == agent.KindNotification && repairNoticeTags[e.Tag]:
			add(ReviewEpisode{Kind: epRetry, Text: "repair " + e.Tag + ": " + headLine(e.Content, 140), idx: []int{i}})
		case e.Kind == kindTurnError:
			kind := epRetry
			if timeoutRe.MatchString(e.Content) {
				kind = epTimeout
			}
			add(ReviewEpisode{Kind: kind, Text: "the turn failed: " + headLine(e.Content, 160), idx: []int{i}})
		}
	}

	var streak []reviewCall
	endStreak := func(fix *reviewCall) {
		if len(streak) >= skillChurnMin {
			ep := ReviewEpisode{Kind: epStreak, calls: slices.Clone(streak)}
			targets := map[string]bool{}
			var names []string
			for _, c := range streak {
				if !targets[c.Target] {
					targets[c.Target] = true
					names = append(names, c.Target)
				}
			}
			ep.Text = fmt.Sprintf("%d failed calls in a row (%s)", len(streak), strings.Join(names, ", "))
			if fix != nil && targets[fix.Target] {
				ep.Text += fmt.Sprintf("; resolved by #%d %s", fix.N, fix.Target)
				ep.calls = append(ep.calls, *fix)
			} else {
				ep.Text += "; not resolved on the same target"
			}
			add(ep)
		}
		streak = nil
	}
	repeats := map[string][]reviewCall{}
	var repeatKeys []string
	runs := map[string][]reviewCall{}
	var runKeys []string
	edits := map[string][]reviewCall{}
	var editKeys []string
	var idle []reviewCall
	endIdle := func() {
		if len(idle) >= reviewIdleCalls {
			ep := ReviewEpisode{Kind: epNoProgess, calls: []reviewCall{idle[0], idle[len(idle)-1]}}
			ep.Text = fmt.Sprintf("%d calls (#%d-#%d) changed no file", len(idle), idle[0].N, idle[len(idle)-1].N)
			if d := time.Duration(idle[len(idle)-1].At - idle[0].At); d > 0 {
				ep.Text += " over " + workDuration(d)
			}
			add(ep)
		}
		idle = nil
	}
	for _, c := range calls {
		if loop := strings.HasPrefix(strings.TrimSpace(c.Out), loopCutHead); loop {
			add(ReviewEpisode{Kind: epLoopCut, Text: "dun refused #" + strconv.Itoa(c.N) + " " + c.Target + ": the same call again, back to back", calls: []reviewCall{c}})
		}
		if c.Failed {
			streak = append(streak, c)
		} else if c.Result {
			fix := c
			endStreak(&fix)
		}
		cmd := ""
		if reviewExec(c.Tool) {
			cmd = reviewCommand(c.Args)
		}
		isRun := cmd != "" && (testCmdRe.MatchString(cmd) || buildCmdRe.MatchString(cmd))
		switch {
		case isRun:
			runs[c.Target] = append(runs[c.Target], c)
			if len(runs[c.Target]) == 1 {
				runKeys = append(runKeys, c.Target)
			}
		case c.Failed:
			k := c.Target + "\x00" + errLine(c.Out)
			repeats[k] = append(repeats[k], c)
			if len(repeats[k]) == 1 {
				repeatKeys = append(repeatKeys, k)
			}
		}
		if c.Failed && timeoutRe.MatchString(c.Out) {
			add(ReviewEpisode{Kind: epTimeout, Text: "#" + strconv.Itoa(c.N) + " " + c.Target + ": " + headLine(lastLines(c.Out, 2), 140), calls: []reviewCall{c}})
		}
		path := editedPath(strings.TrimPrefix(c.Tool, "file_"), c.Args)
		if c.Tool == leanWrite {
			path = editedPath("write", c.Args)
		}
		if path != "" && !c.Failed {
			if len(edits[path]) == 0 {
				editKeys = append(editKeys, path)
			}
			edits[path] = append(edits[path], c)
		}
		if cmd != "" && !c.Failed && undoCmdRe.MatchString(cmd) {
			add(ReviewEpisode{Kind: epUndone, Text: "#" + strconv.Itoa(c.N) + " put files back: " + workClip(cmd, 120), calls: []reviewCall{c}})
		}
		if path != "" && !c.Failed || cmd != "" && !c.Failed && strings.Contains(cmd, "git commit") {
			endIdle()
		} else {
			idle = append(idle, c)
		}
	}
	endStreak(nil)
	endIdle()

	for _, k := range repeatKeys {
		cs := repeats[k]
		if len(cs) < reviewRepeatMin {
			continue
		}
		_, line, _ := strings.Cut(k, "\x00")
		add(ReviewEpisode{Kind: epRepeat, Text: fmt.Sprintf("%s failed %d times the same way: %s", cs[0].Target, len(cs), line), calls: cs})
	}
	for _, k := range runKeys {
		cs := runs[k]
		var failed []reviewCall
		for _, c := range cs {
			if c.Failed {
				failed = append(failed, c)
			}
		}
		if len(failed) < reviewRunFailMin {
			continue
		}
		text := fmt.Sprintf("%s failed %d of %d runs", k, len(failed), len(cs))
		if last := cs[len(cs)-1]; last.Failed {
			text += "; the last run failed too"
		}
		add(ReviewEpisode{Kind: epRunFail, Text: text + "; last error: " + errLine(failed[len(failed)-1].Out), calls: failed})
	}
	for _, p := range editKeys {
		for _, ep := range editEpisodes(p, edits[p]) {
			add(ep)
		}
	}
	sort.SliceStable(f.Episodes, func(i, j int) bool {
		a, b := slices.Index(reviewKindOrder, f.Episodes[i].Kind), slices.Index(reviewKindOrder, f.Episodes[j].Kind)
		if a != b {
			return a < b
		}
		return f.Episodes[i].From < f.Episodes[j].From
	})
	return f
}

// editEpisodes are one file's: an edit that put back an earlier one (its
// old and new swapped, or a write of a content it had before), and a file
// edited reviewHotEdits times or more.
func editEpisodes(path string, cs []reviewCall) []ReviewEpisode {
	type edit struct{ Old, New, Content string }
	var out []ReviewEpisode
	var seen []edit
	contents := map[string]int{} // content written → call number
	for _, c := range cs {
		var e edit
		_ = json.Unmarshal([]byte(c.Args), &e)
		for i, p := range seen {
			if e.Old != "" && e.Old == p.New && e.New == p.Old {
				out = append(out, ReviewEpisode{Kind: epUndone, Text: fmt.Sprintf("#%d reverted #%d on %s", c.N, cs[i].N, path), calls: []reviewCall{cs[i], c}})
				break
			}
		}
		if e.Content != "" {
			if n, ok := contents[e.Content]; ok {
				out = append(out, ReviewEpisode{Kind: epUndone, Text: fmt.Sprintf("#%d wrote %s back as #%d had it", c.N, path, n), calls: []reviewCall{c}})
			}
			contents[e.Content] = c.N
		}
		seen = append(seen, e)
	}
	if len(cs) >= reviewHotEdits {
		out = append(out, ReviewEpisode{Kind: epRedone, Text: fmt.Sprintf("%s changed %d times", path, len(cs)), calls: cs})
	}
	return out
}

// lastLines is s's last n non-blank lines, joined.
func lastLines(s string, n int) string {
	var keep []string
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0 && len(keep) < n; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			keep = append([]string{strings.TrimSpace(lines[i])}, keep...)
		}
	}
	return strings.Join(keep, " ")
}

// reviewTurns is each turn's numbers.
func reviewTurns(entries []agent.Entry, turnOf []int, calls []reviewCall) []ReviewTurn {
	var out []ReviewTurn
	first := map[int]int64{}
	last := map[int]int64{}
	at := func(n int) *ReviewTurn {
		for len(out) < n {
			out = append(out, ReviewTurn{N: len(out) + 1})
		}
		return &out[n-1]
	}
	for i, e := range entries {
		t := at(turnOf[i])
		if e.Kind == agent.KindUser && !midTurnUser(e) && t.Ask == "" {
			t.Ask = workClip(e.Content, 80)
		}
		if u := e.Usage; u != nil {
			t.Rounds++
			t.Prompt += u.Processed + u.Cached
			t.Cached += u.Cached
			t.Generated += u.Generated
		}
		if e.CreatedAt > 0 {
			if _, ok := first[t.N]; !ok {
				first[t.N] = e.CreatedAt
			}
			last[t.N] = e.CreatedAt
		}
	}
	for _, c := range calls {
		t := at(c.Turn)
		t.Calls++
		if c.Failed {
			t.Failed++
		}
	}
	for i := range out {
		out[i].Wall = time.Duration(last[out[i].N] - first[out[i].N])
	}
	return out
}

// Markdown is the facts as the review shows them.
func (f ReviewFacts) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d entries, %d turns, %d tool calls (%d failed)", f.Entries, len(f.Turns), f.Calls, f.Failed)
	if f.Wall > 0 {
		b.WriteString(", " + workDuration(f.Wall))
	}
	b.WriteString(".")
	if f.Folds > 0 || f.Recaps > 0 {
		fmt.Fprintf(&b, " %d folds and %d recaps: their spans are summaries in the log, so their calls are not counted here.", f.Folds, f.Recaps)
	}
	b.WriteString("\n\n### Episodes\n\n")
	if len(f.Episodes) == 0 {
		b.WriteString("None found.\n")
	}
	shown := map[string]int{}
	for _, ep := range f.Episodes {
		shown[ep.Kind]++
		if shown[ep.Kind] > reviewListMax {
			continue
		}
		where := turnRange(ep.From, ep.To)
		if len(ep.Calls) > 0 {
			where += " " + callRange(ep.Calls)
		}
		fmt.Fprintf(&b, "- **%s**, %s: %s\n", ep.Kind, where, ep.Text)
	}
	for _, k := range reviewKindOrder {
		if n := shown[k] - reviewListMax; n > 0 {
			fmt.Fprintf(&b, "- %d more %s episodes\n", n, k)
		}
	}
	b.WriteString("\n### Turns\n\n| turn | ask | calls | failed | rounds | prompt | out | wall |\n|---|---|---|---|---|---|---|---|\n")
	for _, t := range f.Turns {
		ask := strings.ReplaceAll(t.Ask, "|", "/")
		fmt.Fprintf(&b, "| t%d | %s | %d | %d | %d | %s | %s | %s |\n", t.N, ask, t.Calls, t.Failed, t.Rounds,
			numfmt.TokN(t.Prompt), numfmt.TokN(t.Generated), workDuration(t.Wall))
	}
	return b.String()
}

func turnRange(a, b int) string {
	if a == b {
		return "t" + strconv.Itoa(a)
	}
	return fmt.Sprintf("t%d-t%d", a, b)
}

// callRange is calls as #a or #a-#b.
func callRange(calls []int) string {
	lo, hi := slices.Min(calls), slices.Max(calls)
	if lo == hi {
		return "#" + strconv.Itoa(lo)
	}
	return fmt.Sprintf("#%d-#%d", lo, hi)
}

// reviewExcerpts is the transcript around the episodes, and every person's
// message, as the review's prompt reads it: one line an entry, a gap line
// between runs, bounded at max runes (boundLines: the start and the end).
func reviewExcerpts(entries []agent.Entry, f ReviewFacts, max int) []string {
	calls, turnOf := reviewCalls(entries)
	callOf := map[int]reviewCall{}
	for _, c := range calls {
		for _, i := range c.idx {
			callOf[i] = c
		}
	}
	keep := make([]bool, len(entries))
	for i, e := range entries {
		if e.Kind == agent.KindUser || e.Kind == kindTurnError {
			keep[i] = true
		}
	}
	for _, ep := range f.Episodes {
		for _, i := range ep.idx {
			for j := i - reviewContext; j <= i+reviewContext; j++ {
				if j >= 0 && j < len(entries) {
					keep[j] = true
				}
			}
		}
	}
	var out []string
	gap := 0
	for i, e := range entries {
		if !keep[i] {
			gap++
			continue
		}
		if gap > 0 {
			out = append(out, fmt.Sprintf("… %d entries", gap))
			gap = 0
		}
		per := reviewEntryMax
		if e.Kind == agent.KindUser {
			per = reviewUserMax
		}
		label := string(e.Kind)
		switch e.Kind {
		case agent.KindToolCall:
			label = fmt.Sprintf("#%d %s", callOf[i].N, e.ToolName)
		case agent.KindToolResult:
			label = fmt.Sprintf("#%d result", callOf[i].N)
			if callOf[i].Failed {
				label += ", failed"
			}
		case agent.KindNotification:
			label = "note " + e.Tag
		case kindTurnError:
			label = "turn error"
		}
		c := strings.TrimSpace(e.Content)
		if utf8.RuneCountInString(c) > per {
			c = string([]rune(c)[:per]) + " …[cut]"
		}
		out = append(out, fmt.Sprintf("t%d [%s] %s", turnOf[i], label, c))
	}
	if gap > 0 {
		out = append(out, fmt.Sprintf("… %d entries", gap))
	}
	return boundLines(out, max)
}

// reviewInstruction is the review call's head. Model-facing.
const reviewInstruction = `Review a coding agent's session: where it thrashed or churned, why, and what would prevent it next time. Below are facts dun counted from the session log (no model wrote them), then excerpts of the transcript. Turns (t3) and tool calls (#41) are numbered the same in both.

Answer in markdown with exactly these three sections and nothing before them:

## Thrash and churn
One bullet per episode, the costliest first: **t<from>-t<to>** (calls #a-#b): what happened. Root cause: one of missing tool, wrong assumption, unclear instructions, harness bug, model habit, and why. If there was none, say so in one line.

## What would prevent it
One bullet per fix, each starting with its kind in brackets, then which episodes it addresses:
- [skill] <kebab-case-name>: the general procedure the skill would teach, in one sentence. Only what holds beyond this task.
- [rule] the line to add to AGENTS.md or the project's rules, quoted.
- [harness] the change to the harness: what it would detect or do.
- [prompt] the change to the system prompt or to how the task was asked.

## Keep
What worked and should not change, one bullet each.

Use only what the facts and excerpts show; write "unclear" rather than guess.
`

// SessionReview is one review.
type SessionReview struct {
	Session string // the session's id
	Path    string // where it was saved; "" not saved
	Text    string // the whole review, markdown
	Facts   ReviewFacts
	Skills  []ReviewSkill
	// prevent is the What would prevent it section, for extraction.
	prevent string
}

// ReviewSkill is a [skill] item of a review.
type ReviewSkill struct{ Name, Text string }

// reviewState is the root's: one review at a time, and the last one, whose
// skills /session-review extract takes.
type reviewState struct {
	mu   sync.Mutex
	busy bool
	last *SessionReview
}

// reviewSkills reads the [skill] items of the model's review.
func reviewSkills(text string) []ReviewSkill {
	_, sec, ok := strings.Cut(text, "## What would prevent it")
	if !ok {
		return nil
	}
	sec, _, _ = strings.Cut(sec, "\n## ")
	var out []ReviewSkill
	for _, l := range strings.Split(sec, "\n") {
		l = strings.TrimLeft(strings.TrimSpace(l), "-*• ")
		rest, ok := strings.CutPrefix(l, "[skill]")
		if !ok {
			continue
		}
		rest = strings.TrimSpace(rest)
		name, what, ok := strings.Cut(rest, ":")
		if !ok {
			name, what = rest, rest
		}
		name = skillSlug(strings.Trim(name, "`*"))
		if name == "" {
			continue
		}
		out = append(out, ReviewSkill{Name: name, Text: strings.TrimSpace(what)})
	}
	return out
}

// reviewSection is a "## name" section's body.
func reviewSection(text, name string) string {
	_, sec, ok := strings.Cut(text, "## "+name)
	if !ok {
		return ""
	}
	sec, _, _ = strings.Cut(sec, "\n## ")
	return strings.TrimSpace(sec)
}

// reviewLog is a session's log: the session file and its recap archives,
// by time, each entry once. The current session's comes from its store,
// which holds what the file does.
func (h *Harness) reviewLog(id string) (entries []agent.Entry, file, name string, err error) {
	r := h.leanRoot()
	file = r.cfg.SessionFile
	if id == "" {
		if r.store != nil {
			entries = r.store.raw()
		}
		name = r.sessionName()
		if name == "" {
			name = "this session"
		}
	} else {
		file, err = r.reviewFind(id)
		if err != nil {
			return nil, "", "", err
		}
		name = strings.TrimSuffix(filepath.Base(file), ".jsonl")
		s, err := openSessionStore(file)
		if err != nil {
			return nil, "", "", err
		}
		entries = s.entries
	}
	if file != "" {
		archives, _ := filepath.Glob(strings.TrimSuffix(file, ".jsonl") + ".recap*.jsonl")
		for _, a := range archives {
			if s, err := openSessionStore(a); err == nil {
				entries = append(entries, s.entries...)
			}
		}
	}
	seen := map[string]bool{}
	out := entries[:0:0]
	for _, e := range entries {
		// The person's commands (a review among them) and the messages
		// delivered inside a result are not the session's work.
		if e.ID != "" && seen[e.ID] || e.Kind == kindCommand || e.Kind == kindDelivered {
			continue
		}
		seen[e.ID] = true
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out, file, name, nil
}

// reviewFind is session id's file beside this session's (or under the
// workspace's sessions dir): the id, or a prefix only one id has.
func (h *Harness) reviewFind(id string) (string, error) {
	dir := RootDir(h.Workspace())
	if h.cfg.SessionFile != "" {
		dir = filepath.Dir(h.cfg.SessionFile)
	}
	id = strings.TrimSuffix(strings.TrimSpace(id), ".jsonl")
	if strings.ContainsAny(id, `/\`) {
		return "", fmt.Errorf("a session id, not a path: %s", id)
	}
	if p := filepath.Join(dir, id+".jsonl"); fileExists(p) {
		return p, nil
	}
	var hits []string
	for _, s := range SessionIDsIn(dir) {
		if strings.HasPrefix(s, id) {
			hits = append(hits, s)
		}
	}
	switch len(hits) {
	case 1:
		return filepath.Join(dir, hits[0]+".jsonl"), nil
	case 0:
		return "", fmt.Errorf("no session %s in %s", id, dir)
	}
	sort.Strings(hits)
	return "", fmt.Errorf("%d sessions start with %s: %s", len(hits), id, strings.Join(hits, ", "))
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ReviewFile is the next free review file beside sessionFile:
// <session>.reviewN.md.
func ReviewFile(sessionFile string) string {
	stem := strings.TrimSuffix(sessionFile, ".jsonl")
	for n := 1; n < 1000; n++ {
		p := fmt.Sprintf("%s.review%d.md", stem, n)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
	}
	return ""
}

// reviewBudget is the excerpts' bound: half the window at the measured
// chars per token, at most reviewPromptMax.
func (h *Harness) reviewBudget() int {
	w := h.Window()
	if w.Window <= 0 {
		return reviewPromptMax
	}
	cpt := w.CharsPerToken
	if cpt <= 0 {
		cpt = 4
	}
	return max(4000, min(reviewPromptMax, int(float64(w.Window)*cpt/2)))
}

// ReviewSession is /session-review [id]: the facts, one side call, the
// review saved beside the session. id "" is this session.
func (h *Harness) ReviewSession(ctx context.Context, id string) (*SessionReview, error) {
	r := h.leanRoot()
	r.review.mu.Lock()
	if r.review.busy {
		r.review.mu.Unlock()
		return nil, fmt.Errorf("a review is being written already")
	}
	r.review.busy = true
	r.review.mu.Unlock()
	defer func() {
		r.review.mu.Lock()
		r.review.busy = false
		r.review.mu.Unlock()
	}()

	entries, file, name, err := r.reviewLog(id)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s has nothing logged", name)
	}
	facts := reviewFacts(entries)
	factsMD := facts.Markdown()
	var b strings.Builder
	b.WriteString(reviewInstruction)
	b.WriteString("\n# Facts\n\n" + factsMD + "\n# Excerpts\n\n")
	for _, l := range reviewExcerpts(entries, facts, r.reviewBudget()) {
		b.WriteString(l + "\n")
	}
	text, _, err := r.askOnce(ctx, "review", b.String())
	if err != nil {
		return nil, err
	}
	if text == "" {
		return nil, fmt.Errorf("the model wrote no review")
	}
	rv := &SessionReview{Session: name, Facts: facts, Skills: reviewSkills(text), prevent: reviewSection(text, "What would prevent it")}
	rv.Text = fmt.Sprintf("# Session review: %s\n\n%s\n\n## Facts\n\n%s", name, strings.TrimSpace(text), factsMD)
	if file != "" {
		if p := ReviewFile(file); p != "" {
			if err := fsutil.WriteAtomic(p, []byte(rv.Text+"\n"), 0o600); err == nil {
				rv.Path = p
			}
		}
	}
	r.review.mu.Lock()
	r.review.last = rv
	r.review.mu.Unlock()
	return rv, nil
}

// Message is the review as the conversation shows it: the text, where it
// was saved, and the skills /session-review extract takes.
func (rv *SessionReview) Message() string {
	var b strings.Builder
	b.WriteString(rv.Text)
	b.WriteString("\n\n")
	if rv.Path != "" {
		b.WriteString("Saved to " + rv.Path + ".")
	} else {
		b.WriteString("Not saved: the session has no file.")
	}
	if len(rv.Skills) > 0 {
		b.WriteString("\n\nSkills to extract (nothing is drafted until you ask; /skill drafts reviews a draft):\n")
		for i, s := range rv.Skills {
			fmt.Fprintf(&b, "  %d. %s: %s\n", i+1, s.Name, s.Text)
		}
		b.WriteString("/session-review extract <n>|all drafts one or all.")
	}
	return b.String()
}

// skillTriggerReview is a draft's trigger when a review asked for it.
const skillTriggerReview = "review"

// skillReviewInstruction is skillInstruction for a review's [skill] item.
// Model-facing.
var skillReviewInstruction = strings.Replace(skillInstruction,
	"made several tool calls in a row that failed, then a call that worked. Write a skill another agent could use on a DIFFERENT task in another project: a general procedure that would have avoided the failures, not this task's answer.",
	"thrashed in a session, and a review of the session proposed a skill that would have prevented it. Write that skill so another agent could use it on a DIFFERENT task in another project: the general procedure, not this task's answer.", 1)

// ReviewExtract is /session-review extract <n>|all: the last review's
// [skill] items, each one skill extraction call (skillExtract: its checks,
// drafts and stats). The person's act: extraction's setting and cap do
// not apply.
func (h *Harness) ReviewExtract(ctx context.Context, which string) (string, error) {
	r := h.leanRoot()
	r.review.mu.Lock()
	rv := r.review.last
	r.review.mu.Unlock()
	if rv == nil {
		return "", fmt.Errorf("no review yet: /session-review first")
	}
	if len(rv.Skills) == 0 {
		return "", fmt.Errorf("the last review proposed no skill")
	}
	var pick []int
	which = strings.TrimSpace(which)
	if which == "all" {
		for i := range rv.Skills {
			pick = append(pick, i)
		}
	} else {
		for _, w := range strings.FieldsFunc(which, func(r rune) bool { return r == ',' || r == ' ' }) {
			n, err := strconv.Atoi(strings.TrimPrefix(w, "#"))
			if err != nil || n < 1 || n > len(rv.Skills) {
				return "", fmt.Errorf("extract takes 1 to %d, or all: %q", len(rv.Skills), w)
			}
			pick = append(pick, n-1)
		}
	}
	if len(pick) == 0 {
		return "", fmt.Errorf("extract takes 1 to %d, or all", len(rv.Skills))
	}
	var tried []skillCall
	for _, ep := range rv.Facts.Episodes {
		for _, c := range ep.calls {
			if c.Failed {
				tried = append(tried, skillCall{Tool: c.Tool, Target: c.Target, Args: clipBytes(c.Args, skillArgsMax), Out: clipBytes(c.Out, skillOutMax), Failed: true})
			}
		}
	}
	if len(tried) > skillKeep {
		tried = tried[len(tried)-skillKeep:]
	}
	var outs []string
	for _, i := range pick {
		s := rv.Skills[i]
		ep := skillEpisode{Trigger: skillTriggerReview, Step: s.Name + ": " + s.Text, Account: clipBytes(rv.prevent, 1500), Tried: tried}
		r.skill.mu.Lock()
		r.skill.stats.Episodes++
		r.skill.stats.Fired++
		r.skill.mu.Unlock()
		outs = append(outs, fmt.Sprintf("%d. %s", i+1, r.skillExtract(ctx, ep)))
	}
	return strings.Join(outs, "\n"), nil
}
