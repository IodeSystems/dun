// Package planfile is the session's plan file (docs/sessions.md), a thin layer
// over agentkit's taskgraph (v0.44.0: ParseMarkdown, Graph.Markdown,
// Validate). The file is the view and the edit surface; the store is the
// session's <session>.plan.json (harness plan.go), which stays
// authoritative: a text is parsed, validated against the stored graph and
// merged into it by id (Merge).
//
// What this layer adds to taskgraph's form:
//
//   - the header comment a new file starts with (taskgraph reads only "#
//     Plan:" outside a section): an HTML comment before the first step is
//     left out of the parse, and Markdown writes it back;
//   - a preamble: free Markdown between "# Plan: <goal>" and the first step,
//     kept beside the graph (taskgraph has no place for it) and written back
//     by MarkdownWith;
//   - the "rules: workspace" field line, kept in Node.Meta["rules"], and the
//     step contract's lines (risks, files, provides: docs/plan-format.md),
//     kept in Node.Meta under their names;
//   - the wording of problems ("step", the form expected) and of `dunctl plan
//     show`.
package planfile

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Header is the comment a plan file starts with: the format, for the model
// that edits the file by hand.
const Header = `<!-- One section per step:
## <id> [ ] <title>        box: [ ] todo [>] doing [x] done [!] blocked [-] dropped
effort: low|medium|high, or 1.0-3.9 (1.5, 2.5, 3.5) · time: 20m (your estimate: past it you check in) · needs: 1,2 (another plan's step: <session>#<step>) · files: what it touches
done when: <a command in backticks that fails until the step is done: ` + "`go test ./x`" + ` passes; test behaviour, not that a file exists>
account: <for done> / reason: <for block or drop> · for [!]: blocked by: you|<a person>|step N|child N (only "you" is waiting on you) · ready when: <what unblocks it>

priority: low (a side find or a "later": counted apart, not started on its own; with from: <the person's words>, why:, files:) · agent: main|sub (default main: the step is yours to work; sub hands it to a sub-agent) · isolation: shared|worktree (default shared) · skills: <name>, <name> (its sub-agent wears them; dunctl skill ls) · review: critic (a critic reads its change before it closes; critic: is dun's verdict)
<free body: context, links, notes>
agent: sub is the signal a step can go to a sub-agent: dunctl plan go gives the ready ones to agents, up to agents.max
(dunctl plan set-agent-max <n>), as many at once as needs: and files: allow; dunctl agent run --step N starts one.
agent: main is yours. This file is the plan: edit it to add, change, start [>], close [x] (with account:; its done-when check runs, a failing one reopens the step), block [!] or drop [-] (with reason:) steps, or reopen a done one [ ] (with reason:).
On the person: [!] · blocked by: you · ask: <question> (options: a, b · recommend: a · doc: <file> · picks: a.png, b.png · why: …). delegate: spawn (agent: · budget: · folder:) hands it to a new owner. track: <short title> lists it in the overview (a delegated step is tracked by its title). owner is dun's: never write it. Steps are dropped, never deleted. Watch: watch: <command> · every: 10m · on change: <what to do> (you are woken with it when the output changes). Artifact: artifact: <file here> · render: <command> · on: plan change|every 10m|watch (scripted: dun keeps the output) or no render (raw: you and the person edit it). The plan's own: one such line before the first step. Ambiguous? ask: … · kind: clarify · readings: a: what a does; b: what b does · recommend: a · decides: you|requester|<name>: <why>. -->
`

// Form is the form a plan's problems point to.
const Form = `The form: "## <id> [<box>] <title>", then field lines (effort, time, needs, done when, account, reason, blocked by, ready when, replaces, rules, agent, isolation, skills, risks, files, provides, ask, options, recommend, doc, picks, why, track, delegate, budget, folder, watch, every, on change, deadline, warn, on deadline, fallback, artifact, render, on, propose, use, in reply to, kind, readings, decides, tldr, see, priority, from), a blank line, the body.`

// Box is a status's box character.
func Box(s taskgraph.Status) string {
	switch s {
	case taskgraph.Doing:
		return ">"
	case taskgraph.Done:
		return "x"
	case taskgraph.Blocked:
		return "!"
	case taskgraph.Dropped:
		return "-"
	}
	return " "
}

// The rules field is this layer's own, kept in Node.Meta under its name:
// "rules: workspace" (a child reads the workspace's rules). report and
// result are taskgraph's Node.Report and Node.Result.
const MetaRules = "rules"

// The step contract (docs/plan-format.md), this layer's too, each one line
// kept in Node.Meta under its name: risks (what could go wrong), files (the
// paths and globs the step may touch, a comma list) and provides (what
// other steps rely on it for, a comma list; an item that is a path is
// checked to exist when a child's report is joined).
const (
	MetaRisks    = "risks"
	MetaFiles    = "files"
	MetaProvides = "provides"
)

// Who works the step and where: agent (main|sub, default main — the main
// agent works the step; sub hands it to a sub-agent) and isolation
// (shared|worktree; the step names none and the session's conduct
// isolation applies). Both live in Node.Meta like the others.
const (
	MetaAgent     = "agent"
	MetaIsolation = "isolation"
)

// The skills a sub-agent on the step starts wearing (docs/plan-format.md
// "skills"; docs/sessions.md "Skills"), a comma list: dunctl plan go and
// dunctl agent run --step N start the step's sub-agent wearing them, as
// agent run --skill does. The names are checked against the session's
// skills where dun knows them (agent run refuses an unknown or off
// one; a file edit gets a Plan check warning; a dispatch refuses).
const MetaSkills = "skills"

// A blocked step's blocker, as fields rather than words in its reason
// (Carl 2026-12-15, i_1m9y3x3xp65t1qjcac5hfs): blocked by is who or what it
// waits on ("you", the person; a name; "step N"; "child N"), and ready when
// is what unblocks it. Only "you" makes it the person's to act on
// (acp/convert.go onPerson); the reason stays free text. Written
// blocked_by and ready_when too, as a model reaching for a key writes them.
const (
	MetaBlockedBy = "blocked by"
	MetaReadyWhen = "ready when"
)

// The worker that closed the step ("worked by: child <id>", in the form
// its owner line had it). Dun records it when a step closes or drops and
// clears it on a new dispatch; a text edit that drops the line keeps it
// (Keep). Written worked_by too, as blocked_by is.
const MetaWorkedBy = "worked by"

// AskNodeWhy is a main agent's ask node's reason (plansvc AskNodeStep):
// its entry in an editor's plan reads as its question alone, not the
// reason too (acp/convert.go blockedText).
const AskNodeWhy = "waiting on the person's answer"

// An ask on a step, as fields (docs/plan-format.md "Asks"; Carl
// 2026-12-17, the file is the interface): a [!] step blocked by you holds
// its question in ask, and an answer ask its options (a comma list), the
// one recommended, and why it matters; an approve ask names a doc, a
// choose ask its picks (image paths, a comma list). The host keeps the ask
// for the person (plansvc) and writes the answer into the body.
const (
	MetaAsk       = "ask"
	MetaOptions   = "options"
	MetaRecommend = "recommend"
	MetaDoc       = "doc"
	MetaPicks     = "picks"
	MetaWhy       = "why"
)

// Delegation, as fields: "delegate: spawn" makes the host spawn a new
// owner for the step (a plan of its title, done when and body, whose root
// is the step) and make the step need that root; agent, budget and folder
// say who owns it, its spend budget and where it works. Once made, the
// host writes the owner's id in delegate ("delegate: owner-3"), and the
// need is on the needs line. A delegated step is tracked (track:) under
// its title unless its track line says otherwise.
const (
	MetaDelegate = "delegate"
	MetaBudget   = "budget"
	MetaFolder   = "folder"
)

// Tracking (Carl 2026-12-17, docs/notes/modes-plan-response.md): "track:
// <title>" lifts a step out as its own item in the overview, under that
// short title (TrackMax runes at most, one line), by whose move it is. A
// delegated step is tracked under its title by default; its track: line
// names it otherwise. Agent work is orthogonal: delegate: still gives the
// step an owner, and track: only lists it.
const MetaTrack = "track"

// TrackMax is the most runes a track title has.
const TrackMax = 40

// Track is the step's track field ("" none).
func Track(n *taskgraph.Node) string { return meta(n, MetaTrack) }

// TrackTitle is the title step n is tracked under ("" not tracked): its
// track:, else a delegated step's title (cut to TrackMax).
func TrackTitle(n *taskgraph.Node) string {
	if t := Track(n); t != "" {
		return t
	}
	if n == nil || Delegate(n) == "" {
		return ""
	}
	t := strings.Join(strings.Fields(n.Title), " ")
	if r := []rune(t); len(r) > TrackMax {
		t = strings.TrimSpace(string(r[:TrackMax-1])) + "…"
	}
	return t
}

// DelegateSpawn is the delegate field's value that asks for a new owner.
// "task", its word before tasks went (Carl 2026-12-17), reads the same.
const DelegateSpawn = "spawn"

// DelegateRequest reports whether a delegate field's value asks for a new
// owner (DelegateSpawn), rather than naming the one made.
func DelegateRequest(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case DelegateSpawn, "task":
		return true
	}
	return false
}

// Delegated reports whether n asks for a new owner (DelegateRequest).
func Delegated(n *taskgraph.Node) bool { return DelegateRequest(Delegate(n)) }

// AskFields are an ask's fields, in the order the file writes them.
var AskFields = []string{MetaAsk, MetaOptions, MetaRecommend, MetaDoc, MetaPicks, MetaWhy}

// dunFields are the fields this layer reads and writes beside taskgraph's.
// MetaXNeeds is among them: the text holds it, on the needs line
// (xneeds.go).
var dunFields = append([]string{MetaBlockedBy, MetaReadyWhen, MetaWorkedBy, MetaRules, MetaAgent, MetaIsolation, MetaSkills, MetaRisks, MetaFiles, MetaProvides,
	MetaAsk, MetaOptions, MetaRecommend, MetaDoc, MetaPicks, MetaWhy, MetaTrack, MetaDelegate, MetaBudget, MetaFolder, MetaXNeeds, MetaPriority, MetaFrom}, MoreAskFields...)

// Ask is the step's ask: its question ("" none).
func Ask(n *taskgraph.Node) string { return meta(n, MetaAsk) }

// Delegate is the step's delegate field ("" none; "spawn" asks for an
// owner, DelegateRequest; else the owner's id).
func Delegate(n *taskgraph.Node) string { return meta(n, MetaDelegate) }

// Meta is one of the dun fields of n ("" none).
func Meta(n *taskgraph.Node, k string) string { return meta(n, k) }

// BlockedBy is who or what the node waits on ("" none given).
func BlockedBy(n *taskgraph.Node) string { return meta(n, MetaBlockedBy) }

// ReadyWhen is what unblocks the node ("" none given).
func ReadyWhen(n *taskgraph.Node) string { return meta(n, MetaReadyWhen) }

// WorkedBy is the worker that closed the node ("child <id>"), or "".
func WorkedBy(n *taskgraph.Node) string { return meta(n, MetaWorkedBy) }

// OnPerson: a blocker that names the person ("you"; "person", "user" and
// "me" as a model may write it).
func OnPerson(blockedBy string) bool {
	switch strings.ToLower(strings.TrimSpace(blockedBy)) {
	case "you", "person", "the person", "user", "the user", "me":
		return true
	}
	return false
}

func meta(n *taskgraph.Node, k string) string {
	if n == nil || n.Meta == nil {
		return ""
	}
	return n.Meta[k]
}

// SetMeta sets (v "" clears) one of the dun fields on n.
func SetMeta(n *taskgraph.Node, k, v string) {
	if v == "" {
		delete(n.Meta, k)
		if len(n.Meta) == 0 {
			n.Meta = nil
		}
		return
	}
	if n.Meta == nil {
		n.Meta = map[string]string{}
	}
	n.Meta[k] = v
}

// Rules is the node's rules field ("workspace" or "").
func Rules(n *taskgraph.Node) string { return meta(n, MetaRules) }

// Risks is the node's risks field ("" none).
func Risks(n *taskgraph.Node) string { return meta(n, MetaRisks) }

// Files is the node's files field: the scope it may touch (nil: none given).
func Files(n *taskgraph.Node) []string { return List(meta(n, MetaFiles)) }

// Provides is the node's provides field (nil: none given).
func Provides(n *taskgraph.Node) []string { return List(meta(n, MetaProvides)) }

// Agent is who works the node: "sub" when the step says agent: sub, else
// "main" — the main agent works it, the default. On a delegated step
// (delegate) the field is the task owner's agent instead (DelegateAgent).
func Agent(n *taskgraph.Node) string {
	if meta(n, MetaAgent) == "sub" {
		return "sub"
	}
	return "main"
}

// Skills is the node's skills field: the skills its sub-agent wears (nil:
// none given).
func Skills(n *taskgraph.Node) []string { return List(meta(n, MetaSkills)) }

// Isolation is the node's isolation field ("" the step names none: the
// session's conduct isolation applies).
func Isolation(n *taskgraph.Node) string { return meta(n, MetaIsolation) }

// List is a field's comma list, each item trimmed, empty ones left out.
func List(v string) []string {
	var out []string
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// CheckCommand is the command a done when names: its first `backticked`
// span (docs/plan-format.md, "done when"); "" when it names none. Only a
// command dun can run is a check dun runs itself; prose stays the
// checker's to judge.
func CheckCommand(doneWhen string) string {
	_, rest, ok := strings.Cut(doneWhen, "`")
	if !ok {
		return ""
	}
	cmd, _, ok := strings.Cut(rest, "`")
	if !ok {
		return ""
	}
	return strings.TrimSpace(cmd)
}

// Problems is a plan's problems as one error, in the plan's words.
type Problems []taskgraph.Problem

func (ps Problems) Error() string {
	lines := make([]string, 0, len(ps)+1)
	for _, p := range ps {
		lines = append(lines, Problem(p))
	}
	lines = append(lines, Form)
	return strings.Join(lines, "\n")
}

// Problem is one problem in the plan's words: "line 9: step 3 is done and
// needs an account: …".
func Problem(p taskgraph.Problem) string {
	var b strings.Builder
	if p.Line > 0 {
		fmt.Fprintf(&b, "line %d: ", p.Line)
	}
	if p.ID != "" {
		fmt.Fprintf(&b, "step %s ", p.ID)
	}
	b.WriteString(stepWords.Replace(p.Msg))
	return b.String()
}

// strip is text without what taskgraph does not read: comments and the
// preamble before the first step (blanked, so lines keep their numbers) and
// the dun fields' parts (taken out; a line left empty is removed, and lines
// maps the text's lines back). extra is each step's dun fields; pre is the
// preamble: every line before the first step but comments, the first "#
// Plan:" line and a broken step heading (taskgraph reports it).
func strip(text string) (out string, lines []int, extra map[string]map[string]string, pre string, probs []taskgraph.Problem) {
	in := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	extra = map[string]map[string]string{}
	var kept, preamble []string
	comment, section, fields, fenced, goal, contents := false, false, false, false, false, false
	id := ""
	agentAt := map[string]int{}
	for i, l := range in {
		no := i + 1
		t := strings.TrimSpace(l)
		if section && !fields && strings.HasPrefix(t, "```") {
			fenced = !fenced
		}
		// The contents block is the host's (contents.go): edits in it are
		// ignored, and its lines keep their numbers.
		if !section && (contents || strings.HasPrefix(t, ContentsOpen)) {
			contents = !strings.Contains(t, ContentsClose)
			kept, lines = append(kept, ""), append(lines, no)
			continue
		}
		if !section && (comment || strings.HasPrefix(t, "<!--")) {
			rest := t
			if !comment {
				rest = t[4:]
			}
			comment = !strings.Contains(rest, "-->")
			kept, lines = append(kept, ""), append(lines, no)
			continue
		}
		if !fenced && stepHead.MatchString(l) {
			section, fields = true, true
			id, _, _ = strings.Cut(strings.TrimSpace(l[3:]), " ")
			kept, lines = append(kept, l), append(lines, no)
			continue
		}
		if !section {
			switch {
			case !goal && strings.HasPrefix(l, "# Plan:"):
				goal = true
			case brokenHead.MatchString(l):
			default:
				if t != "" {
					preamble = append(preamble, l)
				} else if len(preamble) > 0 {
					preamble = append(preamble, "")
				}
				kept, lines = append(kept, ""), append(lines, no)
				continue
			}
		}
		if fields && t == "" {
			fields = false
		}
		if fields {
			var rest []string
			for _, part := range strings.Split(l, " · ") {
				k, v, ok := strings.Cut(part, ":")
				k = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(k)), "_", " ")
				if ok && k == "needs" {
					// Another plan's steps are this layer's (xneeds.go):
					// taskgraph reads the plan's own.
					own, refs := SplitNeeds([]string{v})
					if len(refs) > 0 {
						for _, r := range refs {
							if p := checkRef(r); p != "" {
								probs = append(probs, taskgraph.Problem{Line: no, ID: id, Msg: p})
							}
						}
						if extra[id] == nil {
							extra[id] = map[string]string{}
						}
						_, all := SplitNeeds(append(List(extra[id][MetaXNeeds]), refs...))
						extra[id][MetaXNeeds] = strings.Join(all, ", ")
						if len(own) == 0 {
							continue
						}
						part = "needs: " + strings.Join(own, ", ")
					}
				}
				if ok && slices.Contains(dunFields, k) {
					v = strings.TrimSpace(v)
					if k == MetaRules {
						if v = strings.ToLower(v); v != "workspace" {
							probs = append(probs, taskgraph.Problem{Line: no, ID: id, Msg: fmt.Sprintf(`rules %q: the only value is "rules: workspace"`, v)})
						}
					}
					if k == MetaAgent || k == MetaIsolation || k == MetaReview {
						v = strings.ToLower(v)
					}
					if k == MetaReview && v != ReviewCritic {
						probs = append(probs, taskgraph.Problem{Line: no, ID: id, Msg: fmt.Sprintf(`review %q: the only value is "review: critic" (a critic reads the step's change before it closes)`, v)})
					}
					if k == MetaAgent {
						agentAt[id] = no // checked once the step's delegate is known
					}
					if k == MetaDelegate || k == MetaKind {
						v = strings.ToLower(v)
					}
					if k == MetaTrack {
						v = strings.Join(strings.Fields(v), " ")
						switch n := len([]rune(v)); {
						case n == 0:
							probs = append(probs, taskgraph.Problem{Line: no, ID: id, Msg: "track: a short title, one line, as the overview lists the step (track: Fix login)"})
						case n > TrackMax:
							probs = append(probs, taskgraph.Problem{Line: no, ID: id, Msg: fmt.Sprintf("track %q: %d characters; a track title is short, %d at most", v, n, TrackMax)})
						}
					}
					if k == MetaIsolation && v != "shared" && v != "worktree" {
						probs = append(probs, taskgraph.Problem{Line: no, ID: id, Msg: fmt.Sprintf("isolation %q: the values are \"isolation: shared\" or \"isolation: worktree\" (copy is not built yet)", v)})
					}
					if k == MetaTime {
						if _, err := ParseBox(v); err != nil {
							probs = append(probs, taskgraph.Problem{Line: no, ID: id, Msg: err.Error()})
						}
					}
					if extra[id] == nil {
						extra[id] = map[string]string{}
					}
					extra[id][k] = v
					continue
				}
				rest = append(rest, part)
			}
			if len(rest) == 0 {
				continue // the line was only dun fields
			}
			l = strings.Join(rest, " · ")
		}
		kept, lines = append(kept, l), append(lines, no)
	}
	for sid, no := range agentAt {
		if v := extra[sid][MetaAgent]; extra[sid][MetaDelegate] == "" && v != "main" && v != "sub" {
			probs = append(probs, taskgraph.Problem{Line: no, ID: sid, Msg: fmt.Sprintf("agent %q: the values are \"agent: main\" or \"agent: sub\" (on a delegated step, its owner's agent)", v)})
		}
	}
	slices.SortStableFunc(probs, func(a, b taskgraph.Problem) int { return a.Line - b.Line })
	return strings.Join(kept, "\n"), lines, extra, strings.TrimSpace(strings.Join(preamble, "\n")), probs
}

// Parse reads a plan file: the graph, and every problem of its form and
// rules (taskgraph's, with the file's line numbers).
func Parse(text string) (*taskgraph.Graph, []taskgraph.Problem) {
	g, _, probs := ParsePreamble(text)
	return g, probs
}

// ParsePreamble is Parse, and the text's preamble ("" none).
func ParsePreamble(text string) (*taskgraph.Graph, string, []taskgraph.Problem) {
	clean, lines, extra, pre, probs := strip(text)
	probs = append(probs, livingProblems(text)...) // living.go
	g, tp := taskgraph.ParseMarkdown(clean)
	for _, p := range tp {
		if p.Line > 0 && p.Line <= len(lines) {
			p.Line = lines[p.Line-1]
		}
		probs = append(probs, p)
	}
	for _, n := range g.Nodes {
		for _, k := range dunFields {
			if v := extra[n.ID][k]; v != "" {
				SetMeta(n, k, v)
			}
		}
	}
	probs = append(probs, moreAskProblems(g, text)...)
	return g, pre, probs
}

// moreAskProblems are the proposal and clarify fields' problems
// (askmore.go), each at its step's heading.
func moreAskProblems(g *taskgraph.Graph, text string) []taskgraph.Problem {
	var out []taskgraph.Problem
	var heads map[string]int
	for _, n := range g.Nodes {
		ps := MoreAskProblems(n)
		if len(ps) == 0 {
			continue
		}
		if heads == nil {
			heads = map[string]int{}
			for _, s := range Spans(text) {
				if _, ok := heads[s.ID]; !ok {
					heads[s.ID] = s.Start
				}
			}
		}
		for _, p := range ps {
			out = append(out, taskgraph.Problem{Line: heads[n.ID], ID: n.ID, Msg: p})
		}
	}
	return out
}

// Check parses text, validates it against the stored graph (nil: none) and
// merges it into a copy of stored: the plan to keep, or every problem as one
// error (Problems).
func Check(stored *taskgraph.Graph, text string) (*taskgraph.Graph, error) {
	g, _, err := CheckPreamble(stored, text)
	return g, err
}

// CheckPreamble is Check, and the text's preamble.
func CheckPreamble(stored *taskgraph.Graph, text string) (*taskgraph.Graph, string, error) {
	g, pre, probs := ParsePreamble(text)
	if stored != nil && Keep(stored, g) {
		// A done step's account put back: the parse's "needs an account" is moot.
		probs = slices.DeleteFunc(probs, func(p taskgraph.Problem) bool {
			n := g.Get(p.ID)
			return n != nil && n.Account != "" && strings.Contains(p.Msg, "needs an account")
		})
	}
	if stored != nil {
		seen := map[string]bool{}
		for _, p := range probs {
			seen[p.String()] = true
		}
		for _, p := range taskgraph.Validate(stored, g) {
			if !seen[p.String()] {
				probs = append(probs, p)
			}
		}
		if len(probs) == 0 { // the moves of a plan whose shape holds
			probs = append(probs, Transitions(stored, g)...)
		}
	}
	if len(probs) > 0 {
		return nil, "", Problems(probs)
	}
	return Merge(stored, g), pre, nil
}

// NotePrefix starts a note dun puts in a step's body (a join's deviations,
// "Note from step 2 (child 1): …"): one paragraph, kept by Keep.
const NotePrefix = "Note from step "

// AnswerPrefix starts the paragraph dun puts in a step's body when the
// person answers an ask on it (an ask: line; harness/planask.go): "Answer
// from you (…): you chose B". Kept by Keep as a note is.
const AnswerPrefix = "Answer from you "

// answerFrom starts every answer's paragraph: the person's (AnswerPrefix),
// or the session the ask waited on (owner first): "Answer from dun:main
// (asked …): dun:main approved account.md." Display only: whether a step
// waits, or was approved, is the ask store's record (plansvc.Asks.Record).
const answerFrom = "Answer from "

// AnswerFrom is the paragraph prefix for an answer by by ("" the person).
func AnswerFrom(by string) string {
	if by == "" {
		return AnswerPrefix
	}
	return answerFrom + by + " "
}

// IsAnswer: paragraph p is dun's record of an answer, anyone's.
func IsAnswer(p string) bool { return strings.HasPrefix(p, answerFrom) }

// dunNote: paragraph p is one of dun's in a step's body.
func dunNote(p string) bool {
	return strings.HasPrefix(p, NotePrefix) || IsAnswer(p)
}

// Keep puts back into next, by id, the dun-owned values a text left out
// (docs/sessions.md "Dun's fields"): the result (the report's path), the
// account of a step done in both, the owner line of a step a child owns
// ("child N"), the closing worker (worked by) of a closed step, and each dun note in the body (a paragraph starting
// NotePrefix) that the body no longer holds word for word, appended. A
// value the text changes is left as written: the file guard refuses it (a
// note is never refused: the text may add to the body, and a note it
// removed or reworded comes back). Whether it put anything back.
func Keep(stored, next *taskgraph.Graph) bool {
	if stored == nil || next == nil {
		return false
	}
	kept := false
	for _, n := range next.Nodes {
		s := stored.Get(n.ID)
		if s == nil {
			continue
		}
		if n.Result == "" && s.Result != "" {
			n.Result, kept = s.Result, true
		}
		if n.Account == "" && s.Account != "" && s.Status == taskgraph.Done && n.Status == taskgraph.Done {
			n.Account, kept = s.Account, true
		}
		if n.Owner == "" && strings.HasPrefix(s.Owner, "child ") {
			n.Owner, kept = s.Owner, true
		}
		if meta(n, MetaWorkedBy) == "" && meta(s, MetaWorkedBy) != "" {
			SetMeta(n, MetaWorkedBy, meta(s, MetaWorkedBy))
			kept = true
		}
		for _, p := range strings.Split(s.Details, "\n\n") {
			if p = strings.TrimSpace(p); dunNote(p) && !strings.Contains(n.Details, p) {
				n.Details, kept = strings.TrimSpace(n.Details+"\n\n"+p), true
			}
		}
	}
	return kept
}

// Kept: Keep puts something of stored's back into text's plan (the text as
// written would not show the plan as kept).
func Kept(stored *taskgraph.Graph, text string) bool {
	g, _, _ := ParsePreamble(text)
	return Keep(stored, g)
}

// Merge is next with what the text does not hold kept from stored, by id:
// ClosedAt, ClosedBy and Meta (but the dun fields, which the text holds;
// owner is a field line since agentkit v0.44.1), and the dun-owned values
// the text left out (Keep). A step the text closes gets a ClosedAt; one it
// reopens loses it. Seq stays at least stored's, so an id is never reused.
func Merge(stored, next *taskgraph.Graph) *taskgraph.Graph {
	out := next.Clone()
	if stored == nil {
		return &out
	}
	Keep(stored, &out)
	out.Seq = max(out.Seq, stored.Seq)
	for _, n := range out.Nodes {
		kept := map[string]string{}
		text := map[string]string{}
		for _, k := range dunFields {
			text[k] = meta(n, k)
		}
		if s := stored.Get(n.ID); s != nil {
			maps.Copy(kept, s.Meta)
			closed := n.Status == taskgraph.Done || n.Status == taskgraph.Dropped
			switch {
			case closed && s.Status == n.Status:
				n.ClosedAt, n.ClosedBy = s.ClosedAt, s.ClosedBy
			case closed:
				n.ClosedAt = time.Now().UTC()
			}
		} else if n.Status == taskgraph.Done || n.Status == taskgraph.Dropped {
			n.ClosedAt = time.Now().UTC()
		}
		for _, k := range dunFields { // the text holds these
			delete(kept, k)
			if text[k] != "" {
				kept[k] = text[k]
			}
		}
		n.Meta = nil
		if len(kept) > 0 {
			n.Meta = kept
		}
		if _, ok := n.Meta[MetaXState]; ok {
			SetXNeeds(n, XNeeds(n)) // a need the text took out takes its state with it
		}
	}
	return &out
}

// Markdown is the plan file for g: the header, then taskgraph's canonical
// text with each step's dun fields (rules, report, result) after its other
// fields.
func Markdown(g *taskgraph.Graph) string { return MarkdownWith(g, "") }

// MarkdownWith is Markdown with a preamble after the "# Plan:" line. The
// header is followed by the plan's rev line (RevLine) once a step has a rev.
func MarkdownWith(g *taskgraph.Graph, preamble string) string {
	text := g.Markdown()
	switch {
	case g.Goal != "":
	case len(g.Nodes) > 0:
		text = "# Plan:\n\n" + text
	default:
		text = "# Plan:\n"
	}
	if pre := strings.TrimSpace(preamble); pre != "" {
		head, rest, _ := strings.Cut(text, "\n")
		text = head + "\n\n" + pre + "\n" + rest
		if !strings.HasPrefix(rest, "\n") && rest != "" {
			text = head + "\n\n" + pre + "\n\n" + rest
		}
	}
	lines := strings.Split(text, "\n")
	var out []string
	id, fields, fenced, needsLine := "", false, false, false
	flush := func() {
		if fields {
			for _, k := range dunFields {
				v := meta(g.Get(id), k)
				if k == MetaXNeeds { // on the needs line (xneeds.go)
					if v != "" && !needsLine {
						out = append(out, "needs: "+v)
					}
					continue
				}
				if v != "" {
					out = append(out, k+": "+v)
				}
			}
		}
		fields, needsLine = false, false
	}
	for _, l := range lines {
		if !fields && strings.HasPrefix(strings.TrimSpace(l), "```") {
			fenced = !fenced
		}
		if !fenced && stepHead.MatchString(l) {
			flush()
			id, _, _ = strings.Cut(strings.TrimSpace(l[3:]), " ")
			fields = true
			out = append(out, l)
			continue
		}
		if fields && strings.TrimSpace(l) == "" {
			flush()
		}
		if fields && strings.HasPrefix(l, "needs: ") {
			needsLine = true
			if v := meta(g.Get(id), MetaXNeeds); v != "" {
				l += ", " + v
			}
		}
		out = append(out, l)
	}
	flush()
	rev := ""
	if r := Rev(g); r > 0 {
		rev = RevLine(r) + "\n"
	}
	return Header + rev + strings.Join(out, "\n")
}

// Section is step id's section, as the file has it.
func Section(g *taskgraph.Graph, id string) string {
	n := g.Get(id)
	if n == nil {
		return ""
	}
	one := taskgraph.Graph{Goal: "x", Nodes: []*taskgraph.Node{n}}
	md := Markdown(&one)
	_, sec, _ := strings.Cut(md, "# Plan: x\n")
	return strings.TrimSpace(sec) + "\n"
}

// Doing is the steps marked [>], in order.
func Doing(g *taskgraph.Graph) []*taskgraph.Node {
	var out []*taskgraph.Node
	for _, n := range g.Nodes {
		if n.Status == taskgraph.Doing {
			out = append(out, n)
		}
	}
	return out
}

// Ready is the ids dun may start now: a low-priority step is left out
// (priority.go), started only by the person, a need or an explicit start.
func Ready(g *taskgraph.Graph) []string {
	var out []string
	for _, n := range g.Nodes {
		if IsLow(n) {
			continue // not started by dun on its own (priority.go)
		}
		if ok, _ := CanStart(g, n.ID); ok {
			out = append(out, n.ID)
		}
	}
	return out
}

// SetStatus moves step id to status with why (the account for done, the
// reason for block and drop) by taskgraph's rules; a blocked step starts
// or closes again through todo, so a close resolves the block in the
// same act. Errors in the plan's words.
func SetStatus(g *taskgraph.Graph, id string, to taskgraph.Status, why string) error {
	n := g.Get(id)
	if n == nil {
		return fmt.Errorf("no step %s (steps: %s)", id, ids(g))
	}
	// Blocked goes only to todo (taskgraph's table): start and close
	// both pass through it, and a failed move puts the block back, so
	// a refused close does not unblock the step.
	viaTodo := n.Status == taskgraph.Blocked && (to == taskgraph.Doing || to == taskgraph.Done)
	priorWhy := ""
	if viaTodo {
		priorWhy = n.Why
		if err := g.SetStatus(id, taskgraph.Todo, ""); err != nil {
			return stepErr(err)
		}
	}
	unblock := func() {
		if viaTodo {
			_ = g.SetStatus(id, taskgraph.Blocked, priorWhy)
		}
	}
	// Another plan's step it needs, not done yet: it cannot start, nor be
	// closed (taskgraph knows only this plan's).
	if w := xWaiting(n); len(w) > 0 && n.Status == taskgraph.Todo && (to == taskgraph.Doing || to == taskgraph.Done) {
		unblock()
		return fmt.Errorf("step %s cannot start: %s", id, strings.Join(w, "; "))
	}
	if err := g.SetStatus(id, to, why); err != nil {
		unblock()
		return stepErr(err)
	}
	return nil
}

// Add adds a todo step, in the plan's words on an error. report is what
// its report must contain ("" the default).
//
// A need with a "#" is another plan's step (xneeds.go): kept beside the
// plan's own, unresolved until the host resolves it.
func Add(g *taskgraph.Graph, title, effort string, needs []string, doneWhen, report, body string) (*taskgraph.Node, error) {
	own, refs := SplitNeeds(needs)
	for _, r := range refs {
		if p := checkRef(r); p != "" {
			return nil, errors.New(p)
		}
	}
	n, err := g.Add(taskgraph.Node{Title: title, Effort: strings.ToLower(strings.TrimSpace(effort)), Needs: own,
		DoneWhen: doneWhen, Report: strings.Join(strings.Fields(report), " "), Details: body})
	if err == nil && len(refs) > 0 {
		SetXNeeds(n, refs)
	}
	return n, stepErr(err)
}

// SetNeeds replaces step id's needs (empty: none), in the plan's words on
// an error (a missing step, itself, a cycle).
//
// A need with a "#" is another plan's step: needs replaces both kinds.
func SetNeeds(g *taskgraph.Graph, id string, needs []string) error {
	n := g.Get(id)
	if n == nil {
		return fmt.Errorf("no step %s (steps: %s)", id, ids(g))
	}
	own, refs := SplitNeeds(needs)
	for _, r := range refs {
		if p := checkRef(r); p != "" {
			return errors.New(p)
		}
	}
	if own == nil {
		own = []string{}
	}
	if err := g.Update(id, taskgraph.Patch{Needs: &own}); err != nil {
		return stepErr(err)
	}
	SetXNeeds(n, refs)
	return nil
}

// AddXNeeds adds other plans' steps to step id's needs (its own stay).
func AddXNeeds(g *taskgraph.Graph, id string, refs []string) error {
	n := g.Get(id)
	if n == nil {
		return fmt.Errorf("no step %s (steps: %s)", id, ids(g))
	}
	own, refs := SplitNeeds(refs)
	if len(own) > 0 {
		return fmt.Errorf("--on %s: another plan's step is written <session>#<step>; a step of this plan goes in --set", strings.Join(own, ","))
	}
	if len(refs) == 0 {
		return errors.New("--on: another plan's step, <session>#<step>")
	}
	for _, r := range refs {
		if p := checkRef(r); p != "" {
			return errors.New(p)
		}
	}
	SetXNeeds(n, append(XNeeds(n), refs...))
	return nil
}

func stepErr(err error) error {
	if err == nil {
		return nil
	}
	s := stepWords.Replace(err.Error())
	return fmt.Errorf("%s", s)
}

func ids(g *taskgraph.Graph) string {
	var out []string
	for _, n := range g.Nodes {
		out = append(out, n.ID)
	}
	if len(out) == 0 {
		return "none yet"
	}
	return strings.Join(out, ", ")
}

// Show is the plan as `dunctl plan show` prints it: one line per step, then
// what is ready.
func Show(g *taskgraph.Graph) string {
	var b strings.Builder
	if g.Goal != "" {
		b.WriteString("Plan: " + g.Goal + "\n")
	}
	if len(g.Nodes) == 0 {
		b.WriteString("No steps yet. Add one: a \"## 1 [ ] <title>\" section with done when: <check> in the plan file\n")
		return b.String()
	}
	for _, n := range g.Nodes {
		line := fmt.Sprintf("%s [%s] %s", n.ID, Box(n.Status), n.Title)
		if n.Effort != "" {
			line += " · effort: " + n.Effort
		}
		if len(n.Needs) > 0 || len(XNeeds(n)) > 0 {
			line += " · needs: " + showNeeds(n)
		}
		if n.Status == taskgraph.Blocked {
			if v := BlockedBy(n); v != "" {
				line += " · blocked by: " + v
			}
			if v := ReadyWhen(n); v != "" {
				line += " · ready when: " + v
			}
			if n.Why != "" {
				line += " · reason: " + n.Why
			}
		}
		b.WriteString(line + "\n")
	}
	if r := Ready(g); len(r) > 0 {
		b.WriteString("Ready: " + strings.Join(r, ", ") + "\n")
	}
	return b.String()
}

// stepHead is a line that starts a step (taskgraph's sectionHeading, and a
// heading with a box it does not know, which it reports): "## <id> [<c>]"
// then a space or the end.
var stepHead = regexp.MustCompile(`^## \S+ \[.\]( |$)`)

// brokenHead is a line that tries to be a step heading ("## <id> [", as
// taskgraph's brokenHeading reads it): never preamble.
var brokenHead = regexp.MustCompile(`^## \S+ \[[^\]]*\]`)

// stepWords puts taskgraph's words in the plan's.
var stepWords = strings.NewReplacer("the node is gone", "is gone", "nodes", "steps", "a node", "a step", "node ", "step ",
	"done_when", "done when", "is not known (low, medium or high)", "is not known: want "+EffortScaleWords)

// Efforts are the values a step's effort may take (effort.go): taskgraph's
// list, widened to the scale.
var Efforts = scaleEfforts()

// Next is the step auto-advance gives the parent: the first in plan order
// that can start (todo, its needs done) and that no child owns; nil none.
func Next(g *taskgraph.Graph) *taskgraph.Node {
	for _, n := range g.Nodes {
		if strings.HasPrefix(n.Owner, "child ") {
			continue
		}
		if ok, _ := CanStart(g, n.ID); ok {
			return n
		}
	}
	return nil
}

// Transitions are the status changes from stored to next that taskgraph's
// rules refuse, as problems in the CLI's words. Validate checks a text's
// shape only, so without this a hand edit could put [>] or [x] on a step
// whose needs are open. Each changed step is replayed through SetStatus on
// a copy of next with the changed steps put back to their stored status,
// in passes until none moves (so the order of the steps in the file does
// not matter: 1 [x] and 2 [>] in one edit is fine when 2 needs 1). A todo
// step closed in the text starts first, as a close of a todo step does; a
// child's is refused, as there. A new step starts from todo.
func Transitions(stored, next *taskgraph.Graph) []taskgraph.Problem {
	if stored == nil || next == nil {
		return nil
	}
	sim := next.Clone()
	type change struct {
		id   string
		to   taskgraph.Status
		why  string
		err  error
		done bool
	}
	var changes []*change
	for _, n := range sim.Nodes {
		from := taskgraph.Todo
		if s := stored.Get(n.ID); s != nil {
			from = s.Status
		}
		if n.Status == from {
			continue
		}
		why := n.Why
		if n.Status == taskgraph.Done {
			why = n.Account
		}
		changes = append(changes, &change{id: n.ID, to: n.Status, why: why})
		n.Status = from
	}
	for moved := true; moved; {
		moved = false
		for _, c := range changes {
			if c.done {
				continue
			}
			c.err = replay(&sim, c.id, c.to, c.why)
			if c.err == nil {
				c.done, moved = true, true
			}
		}
	}
	var probs []taskgraph.Problem
	for _, c := range changes {
		if !c.done {
			probs = append(probs, taskgraph.Problem{Msg: c.err.Error()})
		}
	}
	return probs
}

// replay is one status change the way the CLI makes it.
func replay(g *taskgraph.Graph, id string, to taskgraph.Status, why string) error {
	n := g.Get(id)
	started := false
	if to == taskgraph.Done && n.Status == taskgraph.Todo {
		if strings.HasPrefix(n.Owner, "child ") {
			return fmt.Errorf("step %s is %s's; its report arrives as a notice", id, n.Owner)
		}
		if err := SetStatus(g, id, taskgraph.Doing, ""); err != nil {
			return err
		}
		started = true
	}
	err := SetStatus(g, id, to, why)
	if err != nil && started {
		n.Status = taskgraph.Todo // put the start back: the next pass tries again
	}
	return err
}

// Stuck is an open step that cannot go on as the plan stands: a need is
// dropped or blocked (it can never be ready), or the step is [>] and a need
// is no longer done (reopened under it).
type Stuck struct {
	ID, Need string
	// NeedStatus is the need's status.
	NeedStatus taskgraph.Status
	// Doing: the step is [>] (its need was reopened); else it is todo.
	Doing bool
}

// StuckSteps is every Stuck in g, in plan order.
func StuckSteps(g *taskgraph.Graph) []Stuck {
	var out []Stuck
	for _, n := range g.Nodes {
		if n.Status != taskgraph.Todo && n.Status != taskgraph.Doing {
			continue
		}
		for _, d := range n.Needs {
			dn := g.Get(d)
			if dn == nil {
				continue
			}
			switch {
			case dn.Status == taskgraph.Dropped || dn.Status == taskgraph.Blocked:
				out = append(out, Stuck{ID: n.ID, Need: d, NeedStatus: dn.Status, Doing: n.Status == taskgraph.Doing})
			case n.Status == taskgraph.Doing && dn.Status != taskgraph.Done:
				out = append(out, Stuck{ID: n.ID, Need: d, NeedStatus: dn.Status, Doing: true})
			}
		}
	}
	return out
}

// Line is s in the plan's words. who names who works a [>] step ("child 2";
// "" for the parent).
func (s Stuck) Line(who string) string {
	if s.NeedStatus == taskgraph.Dropped || s.NeedStatus == taskgraph.Blocked {
		return fmt.Sprintf("[plan] step %s waits on %s step %s: change step %s's needs: or drop it.",
			s.ID, s.NeedStatus, s.Need, s.ID)
	}
	on := "step " + s.ID + " is [>]"
	if who != "" {
		on = who + " works step " + s.ID
	}
	return fmt.Sprintf("[plan] %s, but its need %s was reopened (%s): finish %s first, or change step %s's needs:.",
		on, s.Need, s.NeedStatus, s.Need, s.ID)
}

// DelegateAgent is a delegated step's task owner's agent ("" the host's
// default): its agent field.
func DelegateAgent(n *taskgraph.Node) string {
	if Delegate(n) == "" {
		return ""
	}
	return meta(n, MetaAgent)
}
