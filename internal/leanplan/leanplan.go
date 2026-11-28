// Package leanplan is lean mode's plan file (docs/lean.md), a thin layer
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
//   - the "rules: workspace" field line, kept in Node.Meta["rules"];
//   - the wording of problems ("step", the form expected) and of `dunctl plan
//     show`.
package leanplan

import (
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
effort: low|medium|high · needs: 1,2
done when: <a check>
account: <for done> / reason: <for block or drop>

<free body: context, links, notes>
Steps are dropped, never deleted. -->
`

// Form is the form a plan's problems point to.
const Form = `The form: "## <id> [<box>] <title>", then field lines (effort, needs, done when, account, reason, replaces, rules), a blank line, the body.`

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

// dunFields are the fields this layer reads and writes beside taskgraph's.
var dunFields = []string{MetaRules}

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
	comment, section, fields, fenced, goal := false, false, false, false, false
	id := ""
	for i, l := range in {
		no := i + 1
		t := strings.TrimSpace(l)
		if section && !fields && strings.HasPrefix(t, "```") {
			fenced = !fenced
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
				k = strings.ToLower(strings.TrimSpace(k))
				if ok && slices.Contains(dunFields, k) {
					v = strings.TrimSpace(v)
					if k == MetaRules {
						if v = strings.ToLower(v); v != "workspace" {
							probs = append(probs, taskgraph.Problem{Line: no, ID: id, Msg: fmt.Sprintf(`rules %q: the only value is "rules: workspace"`, v)})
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
	return g, pre, probs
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
	}
	if len(probs) > 0 {
		return nil, "", Problems(probs)
	}
	return Merge(stored, g), pre, nil
}

// Merge is next with what the text does not hold kept from stored, by id:
// ClosedAt, ClosedBy and Meta (but the dun fields, which the text holds;
// owner is a field line since agentkit v0.44.1). A step the text closes gets a ClosedAt; one it reopens loses it.
// Seq stays at least stored's, so an id is never reused.
func Merge(stored, next *taskgraph.Graph) *taskgraph.Graph {
	out := next.Clone()
	if stored == nil {
		return &out
	}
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
	}
	return &out
}

// Markdown is the plan file for g: the header, then taskgraph's canonical
// text with each step's dun fields (rules, report, result) after its other
// fields.
func Markdown(g *taskgraph.Graph) string { return MarkdownWith(g, "") }

// MarkdownWith is Markdown with a preamble after the "# Plan:" line.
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
	id, fields, fenced := "", false, false
	flush := func() {
		if fields {
			for _, k := range dunFields {
				if v := meta(g.Get(id), k); v != "" {
					out = append(out, k+": "+v)
				}
			}
		}
		fields = false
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
		out = append(out, l)
	}
	flush()
	return Header + strings.Join(out, "\n")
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

// Ready is the ids that can start now.
func Ready(g *taskgraph.Graph) []string {
	var out []string
	for _, n := range g.Nodes {
		if ok, _ := g.CanStart(n.ID); ok {
			out = append(out, n.ID)
		}
	}
	return out
}

// SetStatus moves step id to status with why (the account for done, the
// reason for block and drop) by taskgraph's rules; a blocked step starts
// again through todo. Errors in the plan's words.
func SetStatus(g *taskgraph.Graph, id string, to taskgraph.Status, why string) error {
	n := g.Get(id)
	if n == nil {
		return fmt.Errorf("no step %s (steps: %s)", id, ids(g))
	}
	if n.Status == taskgraph.Blocked && to == taskgraph.Doing {
		if err := g.SetStatus(id, taskgraph.Todo, ""); err != nil {
			return stepErr(err)
		}
	}
	return stepErr(g.SetStatus(id, to, why))
}

// Add adds a todo step, in the plan's words on an error. report is what
// its report must contain ("" the default).
func Add(g *taskgraph.Graph, title, effort string, needs []string, doneWhen, report, body string) (*taskgraph.Node, error) {
	n, err := g.Add(taskgraph.Node{Title: title, Effort: strings.ToLower(strings.TrimSpace(effort)), Needs: needs,
		DoneWhen: doneWhen, Report: strings.Join(strings.Fields(report), " "), Details: body})
	return n, stepErr(err)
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
		b.WriteString("No steps yet. Add one: dunctl plan add \"<title>\" --effort low|medium|high --done-when \"<check>\"\n")
		return b.String()
	}
	for _, n := range g.Nodes {
		line := fmt.Sprintf("%s [%s] %s", n.ID, Box(n.Status), n.Title)
		if n.Effort != "" {
			line += " · effort: " + n.Effort
		}
		if len(n.Needs) > 0 {
			line += " · needs: " + strings.Join(n.Needs, ",")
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
	"done_when", "done when")

// Efforts are the levels a step may name (taskgraph's).
var Efforts = slices.Clone(taskgraph.Efforts)

// Next is the step auto-advance gives the parent: the first in plan order
// that can start (todo, its needs done) and that no child owns; nil none.
func Next(g *taskgraph.Graph) *taskgraph.Node {
	for _, n := range g.Nodes {
		if strings.HasPrefix(n.Owner, "child ") {
			continue
		}
		if ok, _ := g.CanStart(n.ID); ok {
			return n
		}
	}
	return nil
}
