// Package leanplan is lean mode's plan file (docs/lean.md): a Markdown file,
// one section per step, parsed, rendered and validated here, and mapped onto
// agentkit's taskgraph.Graph for its status rules. It is a shim: agentkit
// taskgraph's own ParseMarkdown, Graph.Markdown and Validate (agentkit
// v0.44.0, with Node.Effort and Node.Meta) replace it later. The names and
// shapes here match those (ParseMarkdown(text) (*Plan, []Problem),
// Plan.Markdown(), Validate(prev, next) []Problem, Problem{Line, ID, Msg}),
// so the swap is a delete and a rename of Plan to taskgraph.Graph.
//
// A step:
//
//	## <id> [<box>] <title>
//	effort: low|medium|high · needs: 1,2
//	done when: <a check>
//	account: <for done> / reason: <for block or drop>
//
//	<free body: context, links, notes>
//
// Field lines run up to the first blank line; " · " joins fields on one line.
// The box is [ ] todo, [>] doing, [x] done, [!] blocked, [-] dropped.
// Steps are dropped, never deleted.
package leanplan

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/iodesystems/agentkit/taskgraph"
)

// Header is the comment a new plan file starts with: the format, for the
// model that edits the file by hand.
const Header = `<!-- One section per step:
## <id> [ ] <title>        box: [ ] todo [>] doing [x] done [!] blocked [-] dropped
effort: low|medium|high · needs: 1,2
done when: <a check>
account: <for done> / reason: <for block or drop>

<free body: context, links, notes>
Steps are dropped, never deleted. -->
`

// Boxes, as written between the brackets.
const (
	Todo    = " "
	Doing   = ">"
	Done    = "x"
	Blocked = "!"
	Dropped = "-"
)

var boxStatus = map[string]taskgraph.Status{Todo: taskgraph.Todo, Doing: taskgraph.Doing, Done: taskgraph.Done,
	Blocked: taskgraph.Blocked, Dropped: taskgraph.Dropped}

// BoxOf is a status's box.
func BoxOf(s taskgraph.Status) string {
	for b, st := range boxStatus {
		if st == s {
			return b
		}
	}
	return Todo
}

// Efforts are the levels a step may name.
var Efforts = []string{"low", "medium", "high"}

// Step is one section.
type Step struct {
	ID, Box, Title string
	Effort         string
	Needs          []string
	DoneWhen       string
	Account        string
	Reason         string
	Replaces       string
	// Rules is "workspace" when a child working the step reads the
	// workspace's rules files; "" leaves them out (a lean child's default).
	Rules string
	// Body is the free Markdown after the field lines, trimmed.
	Body string
	// Line is the heading's line, 1-based; 0 for a step not parsed.
	Line int
}

// Status is the step's taskgraph status.
func (s *Step) Status() taskgraph.Status { return boxStatus[s.Box] }

// Plan is the whole file.
type Plan struct {
	// Head is everything before the first step: the header comment, the
	// "# Plan: <goal>" line and any text the model put there, as written.
	Head  string
	Steps []*Step
}

// Get is the step with id, or nil.
func (p *Plan) Get(id string) *Step {
	for _, s := range p.Steps {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// Goal is the "# Plan: <goal>" line's goal, "" when there is none.
func (p *Plan) Goal() string {
	for _, l := range strings.Split(p.Head, "\n") {
		if g, ok := strings.CutPrefix(l, "# Plan:"); ok {
			return strings.TrimSpace(g)
		}
	}
	return ""
}

// New is an empty plan for goal.
func New(goal string) *Plan {
	return &Plan{Head: Header + "# Plan: " + oneLine(goal) + "\n"}
}

// Problem is one thing wrong with a plan, at a line (0: the whole plan).
type Problem struct {
	Line int
	// ID is the step the problem is about, "" for the plan's.
	ID  string
	Msg string
}

func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("line %d: %s", p.Line, p.Msg)
	}
	return p.Msg
}

// Problems is every problem found, as one error.
type Problems []Problem

func (ps Problems) Error() string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.String()
	}
	return strings.Join(lines, "\n")
}

var (
	headingRe = regexp.MustCompile(`^##\s+(\S+)\s+\[(.)\]\s*(.*)$`)
	idRe      = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// fieldKeys are the field names, as written.
var fieldKeys = []string{"effort", "needs", "done when", "account", "reason", "replaces", "rules"}

const stepForm = `"## <id> [ ] <title>"`

// Parse reads text. Problems are the ones of form (a heading or a field not
// in the format); Validate finds the rest. A plan is returned either way.
func ParseMarkdown(text string) (*Plan, []Problem) {
	p := &Plan{}
	var probs []Problem
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var head []string
	var cur *Step
	var body []string
	inFields, inComment, inFence := false, false, false
	flush := func() {
		if cur != nil {
			cur.Body = strings.TrimSpace(strings.Join(body, "\n"))
			p.Steps = append(p.Steps, cur)
		}
		cur, body = nil, nil
	}
	for i, l := range lines {
		n := i + 1
		trim := strings.TrimSpace(l)
		// Inside a comment or a fence a "## " line is text.
		if inComment || (!inFence && !inFields && strings.HasPrefix(trim, "<!--")) {
			rest := trim
			if !inComment {
				rest = trim[4:]
			}
			inComment = !strings.Contains(rest, "-->")
			if cur == nil {
				head = append(head, l)
			} else {
				body = append(body, l)
			}
			continue
		}
		if cur != nil && !inFields && strings.HasPrefix(trim, "```") {
			inFence = !inFence
		}
		if !inFence && strings.HasPrefix(l, "## ") {
			m := headingRe.FindStringSubmatch(l)
			if m == nil {
				probs = append(probs, Problem{Line: n, Msg: "a step heading is " + stepForm + "; this one is not: " + oneLine(l)})
				if cur != nil {
					body = append(body, l)
				} else {
					head = append(head, l)
				}
				continue
			}
			flush()
			cur = &Step{ID: m[1], Box: m[2], Title: strings.TrimSpace(m[3]), Line: n}
			if _, ok := boxStatus[cur.Box]; !ok {
				probs = append(probs, Problem{Line: n, ID: cur.ID, Msg: fmt.Sprintf("step %s: box [%s] is not one of [ ] [>] [x] [!] [-]", cur.ID, cur.Box)})
			}
			if !idRe.MatchString(cur.ID) {
				probs = append(probs, Problem{Line: n, ID: cur.ID, Msg: fmt.Sprintf("step id %q: use letters, digits, '.', '_' or '-'", cur.ID)})
			}
			inFields = true
			continue
		}
		if cur == nil {
			head = append(head, l)
			continue
		}
		if inFields {
			if trim == "" {
				inFields = false
				continue
			}
			for _, part := range strings.Split(l, " · ") {
				if pr, ok := setField(cur, part); !ok {
					probs = append(probs, Problem{Line: n, ID: cur.ID, Msg: pr})
				}
			}
			continue
		}
		body = append(body, l)
	}
	flush()
	if p.Head = strings.TrimRight(strings.Join(head, "\n"), "\n"); p.Head != "" {
		p.Head += "\n"
	}
	return p, probs
}

// setField sets one "key: value" on s; false and the problem when it is not
// a field.
func setField(s *Step, part string) (string, bool) {
	k, v, ok := strings.Cut(part, ":")
	k = strings.ToLower(strings.TrimSpace(k))
	v = strings.TrimSpace(v)
	if !ok || !slices.Contains(fieldKeys, k) {
		return fmt.Sprintf("step %s: %q is not a field (%s); a blank line ends the fields, then the body", s.ID,
			oneLine(part), strings.Join(fieldKeys, ", ")), false
	}
	switch k {
	case "effort":
		s.Effort = strings.ToLower(v)
	case "needs":
		s.Needs = splitList(v)
	case "done when":
		s.DoneWhen = v
	case "account":
		s.Account = v
	case "reason":
		s.Reason = v
	case "replaces":
		s.Replaces = v
	case "rules":
		s.Rules = strings.ToLower(v)
	}
	return "", true
}

// splitList is "1, 2,3" as ids.
func splitList(v string) []string {
	var out []string
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// Markdown is the plan as text, every step in the canonical form.
func (p *Plan) Markdown() string {
	var b strings.Builder
	b.WriteString(p.Head)
	for _, s := range p.Steps {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(s.Render())
	}
	return b.String()
}

// Render is the step's section.
func (s *Step) Render() string {
	var b strings.Builder
	fmt.Fprintf(&b, "## %s [%s] %s\n", s.ID, s.Box, s.Title)
	var first []string
	if s.Effort != "" {
		first = append(first, "effort: "+s.Effort)
	}
	if len(s.Needs) > 0 {
		first = append(first, "needs: "+strings.Join(s.Needs, ","))
	}
	if len(first) > 0 {
		b.WriteString(strings.Join(first, " · ") + "\n")
	}
	for _, f := range [][2]string{{"done when", s.DoneWhen}, {"account", s.Account}, {"reason", s.Reason},
		{"replaces", s.Replaces}, {"rules", s.Rules}} {
		if f[1] != "" {
			b.WriteString(f[0] + ": " + f[1] + "\n")
		}
	}
	if s.Body != "" {
		b.WriteString("\n" + s.Body + "\n")
	}
	return b.String()
}

// Validate is every problem with next, given prev (nil: none before): the
// rules of docs/lean.md, all at once, with lines and the expected form.
func Validate(prev, next *Plan) []Problem {
	var probs []Problem
	at := map[string]int{}
	for _, s := range next.Steps {
		if l, ok := at[s.ID]; ok {
			probs = append(probs, Problem{Line: s.Line, ID: s.ID, Msg: fmt.Sprintf("step id %s is used again (first at line %d); give this step a new id", s.ID, l)})
			continue
		}
		at[s.ID] = s.Line
	}
	for _, s := range next.Steps {
		l := s.Line
		if s.DoneWhen == "" {
			probs = append(probs, Problem{Line: l, ID: s.ID, Msg: fmt.Sprintf(`step %s has no "done when:" — add "done when: <a check>"`, s.ID)})
		}
		switch s.Box {
		case Done:
			if s.Account == "" {
				probs = append(probs, Problem{Line: l, ID: s.ID, Msg: fmt.Sprintf(`step %s is [x] without "account:" — add "account: <what was done>"`, s.ID)})
			}
		case Blocked, Dropped:
			if s.Reason == "" {
				probs = append(probs, Problem{Line: l, ID: s.ID, Msg: fmt.Sprintf(`step %s is [%s] without "reason:" — add "reason: <why>"`, s.ID, s.Box)})
			}
		}
		if s.Effort != "" && !slices.Contains(Efforts, s.Effort) {
			probs = append(probs, Problem{Line: l, ID: s.ID, Msg: fmt.Sprintf(`step %s: effort %q — write "effort: low", "medium" or "high"`, s.ID, s.Effort)})
		}
		if s.Rules != "" && s.Rules != "workspace" {
			probs = append(probs, Problem{Line: l, ID: s.ID, Msg: fmt.Sprintf(`step %s: rules %q — the only value is "rules: workspace"`, s.ID, s.Rules)})
		}
		for _, d := range s.Needs {
			if _, ok := at[d]; !ok {
				probs = append(probs, Problem{Line: l, ID: s.ID, Msg: fmt.Sprintf("step %s needs %s, which is not a step", s.ID, d)})
			} else if d == s.ID {
				probs = append(probs, Problem{Line: l, ID: s.ID, Msg: fmt.Sprintf("step %s needs itself", s.ID)})
			}
		}
		if s.Replaces != "" {
			if _, ok := at[s.Replaces]; !ok || s.Replaces == s.ID {
				probs = append(probs, Problem{Line: l, ID: s.ID, Msg: fmt.Sprintf("step %s replaces %s, which is not another step", s.ID, s.Replaces)})
			}
		}
	}
	if c := cycle(next); c != nil {
		probs = append(probs, Problem{Line: next.Get(c[0]).Line, ID: c[0], Msg: "the needs make a cycle: " + strings.Join(c, " → ") + "; take one need out"})
	}
	if prev != nil {
		for _, s := range prev.Steps {
			if _, ok := at[s.ID]; !ok {
				probs = append(probs, Problem{ID: s.ID, Msg: fmt.Sprintf("step %s (%s) was deleted — steps are dropped, never deleted: "+
					"keep it with [-] and \"reason: <why>\"", s.ID, oneLine(s.Title))})
			}
		}
	}
	return probs
}

// cycle is one cycle of needs as ids (first repeated last), nil for none.
func cycle(p *Plan) []string {
	state := map[string]int{} // 1 on the path, 2 done
	var path []string
	var found []string
	var visit func(id string) bool
	visit = func(id string) bool {
		switch state[id] {
		case 1:
			i := slices.Index(path, id)
			found = append(slices.Clone(path[i:]), id)
			return true
		case 2:
			return false
		}
		s := p.Get(id)
		if s == nil {
			return false
		}
		state[id] = 1
		path = append(path, id)
		for _, d := range s.Needs {
			if d != id && visit(d) {
				return true
			}
		}
		path = path[:len(path)-1]
		state[id] = 2
		return false
	}
	for _, s := range p.Steps {
		if visit(s.ID) {
			return found
		}
	}
	return nil
}

// Check parses text and validates it against prev: the plan, or every
// problem as one error (Problems).
func Check(prev *Plan, text string) (*Plan, error) {
	p, probs := ParseMarkdown(text)
	probs = append(probs, Validate(prev, p)...)
	if len(probs) > 0 {
		return p, Problems(probs)
	}
	return p, nil
}

// Graph is the plan as a taskgraph.Graph: the status rules' input.
func (p *Plan) Graph() taskgraph.Graph {
	g := taskgraph.Graph{}
	for _, s := range p.Steps {
		g.Nodes = append(g.Nodes, &taskgraph.Node{ID: s.ID, Title: s.Title, Details: s.Body, Status: s.Status(),
			Needs: slices.Clone(s.Needs), DoneWhen: s.DoneWhen, Replaces: s.Replaces, Why: s.Reason, Account: s.Account})
		if n, err := strconv.Atoi(s.ID); err == nil && n > g.Seq {
			g.Seq = n
		}
	}
	return g
}

// NextID is the id a new step gets: one past the highest number.
func (p *Plan) NextID() string {
	g := p.Graph()
	return strconv.Itoa(g.Seq + 1)
}

// Add appends a todo step and returns it, or the problems it would make.
func (p *Plan) Add(title, effort string, needs []string, doneWhen, body string) (*Step, error) {
	s := &Step{ID: p.NextID(), Box: Todo, Title: oneLine(title), Effort: strings.ToLower(strings.TrimSpace(effort)),
		Needs: needs, DoneWhen: oneLine(doneWhen), Body: strings.TrimSpace(body)}
	if s.Title == "" {
		return nil, fmt.Errorf(`a step needs a title: dun plan add "<title>" --done-when "<check>"`)
	}
	next := p.clone()
	next.Steps = append(next.Steps, s)
	if probs := Validate(p, next.reparsed()); len(probs) > 0 {
		return nil, Problems(probs)
	}
	p.Steps = next.Steps
	return s, nil
}

// SetStatus moves step id to status with why (the account for done, the
// reason for block and drop), by taskgraph's rules: a start needs every need
// done, done needs an account, and so on.
func (p *Plan) SetStatus(id string, to taskgraph.Status, why string) error {
	s := p.Get(id)
	if s == nil {
		return fmt.Errorf("no step %s (steps: %s)", id, p.ids())
	}
	g := p.Graph()
	// A blocked step starts again: todo first (the table's only way out of
	// blocked besides a drop).
	if s.Box == Blocked && to == taskgraph.Doing {
		if err := g.SetStatus(id, taskgraph.Todo, ""); err != nil {
			return stepErr(err)
		}
	}
	if err := g.SetStatus(id, to, why); err != nil {
		return stepErr(err)
	}
	n := g.Get(id)
	s.Box = BoxOf(n.Status)
	switch to {
	case taskgraph.Done:
		s.Account, s.Reason = n.Account, ""
	case taskgraph.Blocked, taskgraph.Dropped:
		s.Reason = n.Why
	case taskgraph.Todo, taskgraph.Doing:
		s.Reason = ""
	}
	return nil
}

// stepErr is a taskgraph error in the plan's words.
func stepErr(err error) error {
	return fmt.Errorf("%s", strings.ReplaceAll(strings.ReplaceAll(err.Error(), "node ", "step "), "done_when", "done when"))
}

func (p *Plan) ids() string {
	var ids []string
	for _, s := range p.Steps {
		ids = append(ids, s.ID)
	}
	if len(ids) == 0 {
		return "none yet"
	}
	return strings.Join(ids, ", ")
}

func (p *Plan) clone() *Plan {
	c := &Plan{Head: p.Head}
	for _, s := range p.Steps {
		cs := *s
		cs.Needs = slices.Clone(s.Needs)
		c.Steps = append(c.Steps, &cs)
	}
	return c
}

// reparsed is the plan as its text reads back, with lines.
func (p *Plan) reparsed() *Plan {
	q, _ := ParseMarkdown(p.Markdown())
	return q
}

// Doing is the steps marked [>], in order.
func (p *Plan) Doing() []*Step {
	var out []*Step
	for _, s := range p.Steps {
		if s.Box == Doing {
			out = append(out, s)
		}
	}
	return out
}

// Show is the plan as `dun plan show` prints it: one line per step, then
// what is ready.
func (p *Plan) Show() string {
	var b strings.Builder
	if g := p.Goal(); g != "" {
		b.WriteString("Plan: " + g + "\n")
	}
	if len(p.Steps) == 0 {
		b.WriteString("No steps yet. Add one: dun plan add \"<title>\" --effort low|medium|high --done-when \"<check>\"\n")
		return b.String()
	}
	g := p.Graph()
	var ready []string
	for _, s := range p.Steps {
		line := fmt.Sprintf("%s [%s] %s", s.ID, s.Box, s.Title)
		if s.Effort != "" {
			line += " · effort: " + s.Effort
		}
		if len(s.Needs) > 0 {
			line += " · needs: " + strings.Join(s.Needs, ",")
		}
		b.WriteString(line + "\n")
		if ok, _ := g.CanStart(s.ID); ok {
			ready = append(ready, s.ID)
		}
	}
	if len(ready) > 0 {
		b.WriteString("Ready: " + strings.Join(ready, ", ") + "\n")
	}
	return b.String()
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
