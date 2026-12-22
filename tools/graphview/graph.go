package main

// The graphs of docs/graphs/ (docs/graphs/README.md has the schema): what
// one is, reading it, checking it against the repo, and the diff of two.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// Graph is one file of docs/graphs/.
type Graph struct {
	Name    string `yaml:"name" json:"name"`
	Kind    string `yaml:"kind" json:"kind"` // structure | flow
	Title   string `yaml:"title" json:"title"`
	Summary string `yaml:"summary" json:"summary"`
	// A flow's: the structure graph its nodes' structure ids are in, the
	// goal it walks (ux/goals/<name>.md), the view (old | asks), and the
	// trial run that walked it (its commands.jsonl and steps/).
	Structure string `yaml:"structure,omitempty" json:"structure,omitempty"`
	Goal      string `yaml:"goal,omitempty" json:"goal,omitempty"`
	View      string `yaml:"view,omitempty" json:"view,omitempty"`
	Trial     string `yaml:"trial,omitempty" json:"trial,omitempty"`
	// A flow is a feature's BDD specs composed (aw4 internal/feature): the
	// feature, and its specs, each Given a state, When an action, Then a
	// state: the specs' states are the nodes, their actions the edges.
	Feature *Feature `yaml:"feature,omitempty" json:"feature,omitempty"`
	Specs   []Spec   `yaml:"specs,omitempty" json:"specs,omitempty"`
	Nodes   []Node   `yaml:"nodes" json:"nodes"`
	Edges   []Edge   `yaml:"edges" json:"edges"`

	file string
}

// Feature is the aw4 feature a flow's specs belong to (its ref and title).
type Feature struct {
	Ref   string `yaml:"ref" json:"ref"`
	Title string `yaml:"title" json:"title"`
}

// Spec is one of a feature's specs, as aw4 keeps it: an id and its text, a
// titled Scenario with Given, When and Then lines (aw4 feature.IsBDD); and
// the nodes its Given and Then are.
type Spec struct {
	ID    string `yaml:"id" json:"id"`
	Text  string `yaml:"text" json:"text"`
	Given string `yaml:"given" json:"given"`
	Then  string `yaml:"then" json:"then"`
	// Phase is the proposal's increment that carries it ("" none).
	Phase string `yaml:"phase,omitempty" json:"phase,omitempty"`
}

// Node is a structure node (component, store, route, endpoint) or a flow's
// screen state.
type Node struct {
	ID        string     `yaml:"id" json:"id"`
	Kind      string     `yaml:"kind" json:"kind"`
	Title     string     `yaml:"title" json:"title"`
	Summary   string     `yaml:"summary" json:"summary"`
	Group     string     `yaml:"group,omitempty" json:"group,omitempty"`
	Source    []Cite     `yaml:"source,omitempty" json:"source,omitempty"`
	Status    string     `yaml:"status" json:"status"`                     // current | added | removed | changed
	Serves    []string   `yaml:"serves,omitempty" json:"serves,omitempty"` // a flow node's: the structure nodes that draw it
	Stuck     string     `yaml:"stuck,omitempty" json:"stuck,omitempty"`
	StuckAt   []Cite     `yaml:"stuck_at,omitempty" json:"stuck_at,omitempty"`
	Artifacts []Artifact `yaml:"artifacts,omitempty" json:"artifacts,omitempty"`
	// Phase is the proposal's increment that carries a change ("" none):
	// a proposal ships in phases, each a working system.
	Phase string `yaml:"phase,omitempty" json:"phase,omitempty"`
}

// Edge is a use, call or read between structure nodes, or a person's action
// between screen states (click, type, key), labelled with the visible text.
type Edge struct {
	From  string `yaml:"from" json:"from"`
	To    string `yaml:"to" json:"to"`
	Kind  string `yaml:"kind" json:"kind"`
	Label string `yaml:"label,omitempty" json:"label,omitempty"`
	// A flow edge's: the command number in the goal's script and the trial
	// (1 is the first look).
	Step   int    `yaml:"step,omitempty" json:"step,omitempty"`
	Status string `yaml:"status" json:"status"`
	// A flow edge's: the spec it is the When of, and the structure nodes
	// that carry the step (components, store calls, routes, dund services).
	Spec   string   `yaml:"spec,omitempty" json:"spec,omitempty"`
	Serves []string `yaml:"serves,omitempty" json:"serves,omitempty"`
	Phase  string   `yaml:"phase,omitempty" json:"phase,omitempty"`
}

// Cite is a place in the repo: a file and the symbol defined in it, or a
// literal text in it.
type Cite struct {
	File   string `yaml:"file" json:"file"`
	Symbol string `yaml:"symbol,omitempty" json:"symbol,omitempty"`
	Text   string `yaml:"text,omitempty" json:"text,omitempty"`
}

// Artifact hangs on a node: a render (a picture of the screen state), a
// doc, a decision (docs/decisions.md and its anchor), a ref, the code (a
// file and its symbol or text, checked as a source is), or a trial (its
// run directory). Relevance says how it bears on the node, implies what
// it means for the design (guidelines design-review.md); a proposal's
// artifacts carry both.
type Artifact struct {
	Type      string `yaml:"type" json:"type"` // render | doc | decision | ref | code | trial
	Path      string `yaml:"path,omitempty" json:"path,omitempty"`
	URL       string `yaml:"url,omitempty" json:"url,omitempty"`
	Anchor    string `yaml:"anchor,omitempty" json:"anchor,omitempty"`
	Symbol    string `yaml:"symbol,omitempty" json:"symbol,omitempty"` // code: the definition
	Text      string `yaml:"text,omitempty" json:"text,omitempty"`     // code: or a literal in the file
	Caption   string `yaml:"caption" json:"caption"`
	Relevance string `yaml:"relevance,omitempty" json:"relevance,omitempty"`
	Implies   string `yaml:"implies,omitempty" json:"implies,omitempty"`
}

var (
	structureKinds = map[string]bool{"component": true, "store": true, "route": true, "endpoint": true, "service": true}
	statuses       = map[string]bool{"current": true, "added": true, "removed": true, "changed": true}
	structureEdges = map[string]bool{"uses": true, "calls": true, "reads": true}
	flowEdges      = map[string]bool{"click": true, "type": true, "key": true}
	artifactTypes  = map[string]bool{"render": true, "doc": true, "decision": true, "ref": true, "code": true, "trial": true}
)

// load reads a graph file.
func load(path string) (*Graph, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var g Graph
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&g); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	g.file = path
	return &g, nil
}

// loadAll reads the graph files.
func loadAll(paths []string) ([]*Graph, error) {
	var gs []*Graph
	for _, p := range paths {
		g, err := load(p)
		if err != nil {
			return nil, err
		}
		gs = append(gs, g)
	}
	return gs, nil
}

// checker checks graphs against the repo at root.
type checker struct {
	root  string
	files map[string]string // repo path → contents
	errs  []string
}

func (c *checker) fail(g *Graph, format string, args ...any) {
	c.errs = append(c.errs, g.Name+": "+fmt.Sprintf(format, args...))
}

func (c *checker) read(p string) (string, bool) {
	if s, ok := c.files[p]; ok {
		return s, true
	}
	b, err := os.ReadFile(filepath.Join(c.root, p))
	if err != nil {
		return "", false
	}
	c.files[p] = string(b)
	return string(b), true
}

// defRe matches a definition of a name: a Go func, method, type, const or
// var, or a TS function, const, let, class, interface or type.
func defRe(sym string) *regexp.Regexp {
	q := regexp.QuoteMeta(sym)
	return regexp.MustCompile(`(?m)^\s*(export\s+)?(default\s+)?(async\s+)?(func|function|const|let|var|class|interface|type)\s+(\([^)]*\)\s*)?` + q + `\b`)
}

// defLine is the 1-based line where sym is defined in text, or where text t
// is, 0 when it is not.
func defLine(src string, c Cite) int {
	idx := -1
	if c.Symbol != "" {
		if m := defRe(c.Symbol).FindStringIndex(src); m != nil {
			idx = m[0]
		}
	} else if c.Text != "" {
		idx = strings.Index(src, c.Text)
	}
	if idx < 0 {
		return 0
	}
	return strings.Count(src[:idx], "\n") + 1 + leadingNewlines(src[idx:])
}

func leadingNewlines(s string) int {
	n := 0
	for _, r := range s {
		if r == '\n' {
			n++
		} else if !unicode.IsSpace(r) {
			break
		}
	}
	return n
}

func (c *checker) cite(g *Graph, where string, ct Cite) {
	if ct.File == "" || (ct.Symbol == "") == (ct.Text == "") {
		c.fail(g, "%s: a citation is a file and one of symbol or text: %+v", where, ct)
		return
	}
	src, ok := c.read(ct.File)
	if !ok {
		c.fail(g, "%s: %s does not exist", where, ct.File)
		return
	}
	if defLine(src, ct) == 0 {
		if ct.Symbol != "" {
			c.fail(g, "%s: %s defines no %s", where, ct.File, ct.Symbol)
		} else {
			c.fail(g, "%s: %s does not contain %q", where, ct.File, ct.Text)
		}
	}
}

// slug is GitHub's anchor for a heading.
func slug(h string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(h)) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// sections are a Markdown file's headings by anchor, each with its text up
// to the next heading of its level or above.
func sections(md string) map[string]string {
	out := map[string]string{}
	lines := strings.Split(md, "\n")
	type open struct {
		anchor string
		level  int
		from   int
	}
	var stack []open
	closeTo := func(level, at int) {
		for len(stack) > 0 && stack[len(stack)-1].level >= level {
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			out[o.anchor] = strings.TrimSpace(strings.Join(lines[o.from:at], "\n"))
		}
	}
	fence := false
	for i, l := range lines {
		if strings.HasPrefix(l, "```") {
			fence = !fence
		}
		if fence || !strings.HasPrefix(l, "#") {
			continue
		}
		lv := len(l) - len(strings.TrimLeft(l, "#"))
		if lv > 6 || len(l) <= lv || l[lv] != ' ' {
			continue
		}
		closeTo(lv, i)
		a := slug(l[lv+1:])
		if _, dup := out[a]; dup {
			a = a + "-1"
		}
		stack = append(stack, open{a, lv, i})
	}
	closeTo(1, len(lines))
	return out
}

// check checks every graph: its schema, its references, and its citations
// against the repo. A render outside the repo is checked only with renders.
func check(root string, gs []*Graph, renders bool) []string {
	c := &checker{root: root, files: map[string]string{}}
	byName := map[string]*Graph{}
	for _, g := range gs {
		if g.Name == "" {
			c.errs = append(c.errs, g.file+": no name")
			continue
		}
		if byName[g.Name] != nil {
			c.fail(g, "two graphs have this name")
		}
		byName[g.Name] = g
	}
	for _, g := range gs {
		if g.Kind != "structure" && g.Kind != "flow" {
			c.fail(g, "kind is structure or flow, not %q", g.Kind)
			continue
		}
		ids := map[string]bool{}
		for _, n := range g.Nodes {
			where := "node " + n.ID
			if n.ID == "" || n.Title == "" || n.Summary == "" {
				c.fail(g, "%s: a node needs an id, a title and a summary", where)
			}
			if ids[n.ID] {
				c.fail(g, "%s: two nodes have this id", where)
			}
			ids[n.ID] = true
			if !statuses[n.Status] {
				c.fail(g, "%s: status is current, added, removed or changed, not %q", where, n.Status)
			}
			if g.Kind == "structure" {
				if !structureKinds[n.Kind] {
					c.fail(g, "%s: a structure node's kind is component, store, route, endpoint or service, not %q", where, n.Kind)
				}
				if len(n.Source) == 0 && n.Status != "added" {
					c.fail(g, "%s: a structure node cites its file and symbol", where)
				}
				if len(n.Serves) > 0 {
					c.fail(g, "%s: serves is a flow node's", where)
				}
			} else {
				if n.Kind != "screen-state" {
					c.fail(g, "%s: a flow node's kind is screen-state, not %q", where, n.Kind)
				}
				if len(n.Serves) == 0 {
					c.fail(g, "%s: a screen state names the structure nodes that draw it (serves)", where)
				}
				c.serves(g, byName, where, n.Serves)
			}
			for _, ct := range n.Source {
				c.cite(g, where, ct)
			}
			if n.Phase != "" && n.Status == "current" {
				c.fail(g, "%s: a phase is a change's: a current node has none", where)
			}
			if (n.Stuck == "") != (len(n.StuckAt) == 0) {
				c.fail(g, "%s: stuck says why and stuck_at cites where in the code", where)
			}
			for _, ct := range n.StuckAt {
				c.cite(g, where+" stuck_at", ct)
			}
			for _, a := range n.Artifacts {
				c.artifact(g, where, a, renders)
			}
		}
		for i, e := range g.Edges {
			where := fmt.Sprintf("edge %d (%s → %s)", i+1, e.From, e.To)
			if !ids[e.From] || !ids[e.To] {
				c.fail(g, "%s: both ends must be nodes", where)
			}
			if !statuses[e.Status] {
				c.fail(g, "%s: status is current, added, removed or changed, not %q", where, e.Status)
			}
			if e.Phase != "" && e.Status == "current" {
				c.fail(g, "%s: a phase is a change's: a current edge has none", where)
			}
			if g.Kind == "structure" && !structureEdges[e.Kind] {
				c.fail(g, "%s: a structure edge is uses, calls or reads, not %q", where, e.Kind)
			}
			if g.Kind == "flow" {
				if !flowEdges[e.Kind] {
					c.fail(g, "%s: a flow edge is click, type or key, not %q", where, e.Kind)
				}
				if e.Label == "" || (e.Step == 0 && e.Status == "current") {
					c.fail(g, "%s: a flow edge has the visible text as its label and its step in the script", where)
				}
				if len(e.Serves) == 0 {
					c.fail(g, "%s: a flow edge names the structure nodes that carry it (serves)", where)
				}
				c.serves(g, byName, where, e.Serves)
			}
		}
		if g.Kind == "flow" {
			c.specs(g)
			if g.current() {
				c.script(g) // a proposal's flow is no script yet
			}
		}
	}
	return c.errs
}

// current is whether every node and edge is as the code is today.
func (g *Graph) current() bool {
	for _, n := range g.Nodes {
		if n.Status != "current" {
			return false
		}
	}
	for _, e := range g.Edges {
		if e.Status != "current" {
			return false
		}
	}
	return true
}

func (c *checker) serves(g *Graph, byName map[string]*Graph, where string, ids []string) {
	s := byName[g.Structure]
	if s == nil {
		c.fail(g, "structure graph %q is not loaded", g.Structure)
		return
	}
	for _, r := range ids {
		if !s.has(r) {
			c.fail(g, "%s: %s has no node %s", where, g.Structure, r)
		}
	}
}

// bddLine is a spec's step line: its word and the rest.
var bddLine = regexp.MustCompile(`(?i)^(given|when|then|and|but)\s+(.*)$`)

// specs checks a flow's feature and specs: each spec a titled Scenario with
// Given, When and Then (aw4's shape), its Given and Then the nodes it names,
// its When an edge between them that names it, saying the edge's label.
func (c *checker) specs(g *Graph) {
	if g.Feature == nil || g.Feature.Ref == "" || g.Feature.Title == "" {
		c.fail(g, "a flow names its feature: ref and title")
	}
	byID := map[string]Spec{}
	for _, sp := range g.Specs {
		where := "spec " + sp.ID
		if sp.ID == "" || byID[sp.ID].ID != "" {
			c.fail(g, "%s: a spec has an id of its own", where)
		}
		byID[sp.ID] = sp
		lines := strings.Split(strings.TrimSpace(sp.Text), "\n")
		title := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[0]), "Scenario:"))
		var gw, ww, tw bool
		for _, l := range lines[1:] {
			m := bddLine.FindStringSubmatch(strings.TrimSpace(l))
			if m == nil {
				c.fail(g, "%s: %q is no Given, When, Then, And or But line", where, l)
				continue
			}
			switch strings.ToLower(m[1]) {
			case "given":
				gw = true
			case "when":
				ww = true
			case "then":
				tw = true
			}
		}
		if !strings.HasPrefix(strings.TrimSpace(lines[0]), "Scenario:") || title == "" || !gw || !ww || !tw {
			c.fail(g, "%s: a spec is \"Scenario: <title>\" then Given, When and Then lines", where)
		}
		if !g.has(sp.Given) || !g.has(sp.Then) {
			c.fail(g, "%s: its given and then are nodes", where)
		}
	}
	used := map[string]bool{}
	for i, e := range g.Edges {
		where := fmt.Sprintf("edge %d (%s)", i+1, e.Label)
		sp, ok := byID[e.Spec]
		if !ok {
			c.fail(g, "%s: names no spec of the flow (%q)", where, e.Spec)
			continue
		}
		if used[e.Spec] {
			c.fail(g, "%s: spec %s is another edge's When", where, e.Spec)
		}
		used[e.Spec] = true
		if sp.Given != e.From || sp.Then != e.To {
			c.fail(g, "%s: spec %s is given %s then %s, the edge %s → %s", where, sp.ID, sp.Given, sp.Then, e.From, e.To)
		}
		if !strings.Contains(sp.Text, e.Label) {
			c.fail(g, "%s: spec %s's text does not say %q", where, sp.ID, e.Label)
		}
	}
	for _, sp := range g.Specs {
		if !used[sp.ID] {
			c.fail(g, "spec %s: no edge is its When", sp.ID)
		}
	}
}

func (g *Graph) has(id string) bool {
	for _, n := range g.Nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}

func (g *Graph) node(id string) *Node {
	for i := range g.Nodes {
		if g.Nodes[i].ID == id {
			return &g.Nodes[i]
		}
	}
	return nil
}

func (c *checker) artifact(g *Graph, where string, a Artifact, renders bool) {
	if !artifactTypes[a.Type] {
		c.fail(g, "%s: an artifact is render, doc, decision, ref, code or trial, not %q", where, a.Type)
	}
	if (a.Relevance == "") != (a.Implies == "") {
		c.fail(g, "%s: an artifact's relevance and implies go together", where)
	}
	if !g.current() && a.Relevance == "" {
		c.fail(g, "%s: a proposal's artifact says its relevance and what it implies", where)
	}
	if a.Type == "code" {
		if a.Path == "" || filepath.IsAbs(a.Path) || (a.Symbol == "") == (a.Text == "") {
			c.fail(g, "%s: a code artifact is a file of the repo and its symbol or text", where)
			return
		}
		c.cite(g, where, Cite{File: a.Path, Symbol: a.Symbol, Text: a.Text})
		return
	}
	if (a.Path == "") == (a.URL == "") || a.Caption == "" {
		c.fail(g, "%s: an artifact has a path or a url, and a caption", where)
		return
	}
	if a.URL != "" {
		return
	}
	if filepath.IsAbs(a.Path) {
		if renders {
			if _, err := os.Stat(a.Path); err != nil {
				c.fail(g, "%s: %s is not there (bin/graph-view's README says how it is made)", where, a.Path)
			}
		}
		return
	}
	src, ok := c.read(a.Path)
	if !ok {
		c.fail(g, "%s: %s does not exist", where, a.Path)
		return
	}
	if a.Type == "decision" && a.Anchor == "" {
		c.fail(g, "%s: a decision names its anchor", where)
	}
	if a.Anchor != "" {
		if _, ok := sections(src)[a.Anchor]; !ok {
			c.fail(g, "%s: %s has no heading #%s", where, a.Path, a.Anchor)
		}
	}
}

// scriptOf is the commands of a goal file's ## Script: <view>.
func scriptOf(goal, view string) ([]string, error) {
	f, err := os.Open(goal)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	in := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "## ") {
			in = strings.EqualFold(strings.TrimSpace(l[3:]), "Script: "+view)
			continue
		}
		if fs := strings.Fields(l); in && len(fs) > 0 {
			switch fs[0] {
			case "look", "click", "type", "key", "back", "scroll", "done":
				out = append(out, strings.TrimSpace(l))
			}
		}
	}
	return out, sc.Err()
}

// command is an edge as the goal's script and the trial write it.
func (e Edge) command() string {
	if e.Kind == "key" {
		return "key " + e.Label
	}
	return e.Kind + " " + fmt.Sprintf("%q", e.Label)
}

// script checks that a flow's edges are its goal's script for its view,
// step for step: every action in the script is an edge.
func (c *checker) script(g *Graph) {
	if g.Goal == "" || (g.View != "old" && g.View != "asks") {
		c.fail(g, "a flow names its goal and its view (old or asks)")
		return
	}
	cmds, err := scriptOf(filepath.Join(c.root, g.Goal), g.View)
	if err != nil || len(cmds) == 0 {
		c.fail(g, "%s has no ## Script: %s (%v)", g.Goal, g.View, err)
		return
	}
	steps := map[int]bool{}
	for _, e := range g.Edges {
		steps[e.Step] = true
		if e.Step < 1 || e.Step > len(cmds) {
			c.fail(g, "edge %q: step %d is not in %s's script (%d commands)", e.Label, e.Step, g.Goal, len(cmds))
			continue
		}
		if got := cmds[e.Step-1]; got != e.command() {
			c.fail(g, "edge %q: step %d of %s is `%s`, not `%s`", e.Label, e.Step, g.Goal, got, e.command())
		}
	}
	for i, cmd := range cmds {
		if f := strings.Fields(cmd)[0]; flowEdges[f] && !steps[i+1] {
			c.fail(g, "step %d of %s (`%s`) is no edge", i+1, g.Goal, cmd)
		}
	}
}

// trialCommand is a line of a trial's commands.jsonl (tools/ux goal.go).
type trialCommand struct {
	N   int    `json:"n"`
	Cmd string `json:"cmd"`
	Arg string `json:"arg"`
	OK  bool   `json:"ok"`
	Out string `json:"out"`
	PNG string `json:"png"`
}

func readTrial(dir string) (map[int]trialCommand, error) {
	f, err := os.Open(filepath.Join(dir, "commands.jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[int]trialCommand{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var tc trialCommand
		if err := json.Unmarshal(sc.Bytes(), &tc); err != nil {
			return nil, err
		}
		out[tc.N] = tc
	}
	return out, sc.Err()
}

// clickedName is the name a trial's click output says it clicked:
// `clicked [button] "site 1 working" (…)` is "site 1 working".
var clickedName = regexp.MustCompile(`^clicked (?:\[[^\]]+\] )?"((?:[^"\\]|\\.)*)"`)

// checkTrials checks each flow's edges against the trial that walked it: at
// its step the trial did that command, it worked, and what a click pressed
// had the label as its visible name. Flows whose trial is not on this
// machine are listed in missing.
func checkTrials(gs []*Graph) (errs, missing []string) {
	for _, g := range gs {
		if g.Kind != "flow" {
			continue
		}
		if !g.current() {
			continue // a proposal: no trial walked it yet
		}
		if g.Trial == "" {
			errs = append(errs, g.Name+": no trial")
			continue
		}
		tr, err := readTrial(g.Trial)
		if os.IsNotExist(err) {
			missing = append(missing, g.Name+": "+g.Trial)
			continue
		}
		if err != nil {
			errs = append(errs, g.Name+": "+err.Error())
			continue
		}
		for _, e := range g.Edges {
			tc, ok := tr[e.Step]
			switch {
			case !ok:
				errs = append(errs, fmt.Sprintf("%s: the trial has no step %d (%s)", g.Name, e.Step, e.command()))
			case tc.Cmd != e.Kind || tc.Arg != e.Label:
				errs = append(errs, fmt.Sprintf("%s: step %d of the trial is %s %q, not %s", g.Name, e.Step, tc.Cmd, tc.Arg, e.command()))
			case !tc.OK:
				errs = append(errs, fmt.Sprintf("%s: step %d (%s) failed in the trial: %s", g.Name, e.Step, e.command(), tc.Out))
			case e.Kind == "click":
				m := clickedName.FindStringSubmatch(tc.Out)
				if m == nil || !strings.Contains(m[1], e.Label) {
					errs = append(errs, fmt.Sprintf("%s: step %d clicked %q, whose visible name is not %q", g.Name, e.Step, tc.Out, e.Label))
				}
			}
		}
	}
	return errs, missing
}

// ---- what a change touches, and the diff of two graphs

// Touch is a flow a change reaches, and through which of its changes.
type Touch struct {
	Flow string   `json:"flow"`
	Via  []string `json:"via"`
}

// moved are g's ids that are not current: a node, or an end of an edge.
func (g *Graph) moved() map[string]bool {
	m := map[string]bool{}
	for _, n := range g.Nodes {
		if n.Status != "current" {
			m[n.ID] = true
		}
	}
	for _, e := range g.Edges {
		if e.Status != "current" {
			m[e.From] = true
			m[e.To] = true
		}
	}
	return m
}

// touches are the flows g's changes reach: a flow its own, a structure
// graph's the flows whose states or steps it serves.
func touches(g *Graph, context []*Graph) []Touch {
	moved := g.moved()
	if len(moved) == 0 {
		return nil
	}
	if g.Kind == "flow" {
		var via []string
		for id := range moved {
			via = append(via, id)
		}
		sort.Strings(via)
		return []Touch{{Flow: g.Name, Via: via}}
	}
	var out []Touch
	for _, f := range context {
		if f.Kind != "flow" || f.Structure != g.Name {
			continue
		}
		var hit []string
		note := func(what string, ids []string) {
			for _, id := range ids {
				if moved[id] {
					hit = append(hit, what+" ← "+id)
				}
			}
		}
		for _, n := range f.Nodes {
			note(n.ID, n.Serves)
		}
		for _, e := range f.Edges {
			note(e.Kind+" \""+e.Label+"\"", e.Serves)
		}
		if len(hit) > 0 {
			out = append(out, Touch{Flow: f.Name, Via: hit})
		}
	}
	return out
}

// Diff is change against base, as one annotated graph: the union of their
// nodes and edges, each with its status, the same graph a proposal file is.
type Diff struct {
	Base    string  `json:"base"`
	Change  string  `json:"change"`
	Graph   *Graph  `json:"-"`
	Touched []Touch `json:"touched"`
}

func edgeKey(e Edge) string { return e.From + "\x00" + e.To + "\x00" + e.Kind }

func sameEdge(a, b Edge) bool {
	a.Status, b.Status = "", ""
	return reflect.DeepEqual(a, b)
}

func diff(base, change *Graph, context []*Graph) *Diff {
	g := *change
	g.Nodes = nil
	g.Edges = nil
	for _, n := range change.Nodes {
		b := base.node(n.ID)
		n0 := n
		switch {
		case b == nil:
			n.Status = "added"
		default:
			b0 := *b
			b0.Status, n0.Status = "", ""
			if reflect.DeepEqual(b0, n0) {
				n.Status = "current"
			} else {
				n.Status = "changed"
			}
		}
		g.Nodes = append(g.Nodes, n)
	}
	for _, n := range base.Nodes {
		if change.node(n.ID) == nil {
			n.Status = "removed"
			g.Nodes = append(g.Nodes, n)
		}
	}
	baseByKey := map[string]Edge{}
	for _, e := range base.Edges {
		baseByKey[edgeKey(e)] = e
	}
	chKey := map[string]bool{}
	for _, e := range change.Edges {
		chKey[edgeKey(e)] = true
		b, ok := baseByKey[edgeKey(e)]
		switch {
		case !ok:
			e.Status = "added"
		case sameEdge(b, e):
			e.Status = "current"
		default:
			e.Status = "changed"
		}
		g.Edges = append(g.Edges, e)
	}
	for _, e := range base.Edges {
		if !chKey[edgeKey(e)] {
			e.Status = "removed"
			g.Edges = append(g.Edges, e)
		}
	}
	return &Diff{Base: base.file, Change: change.file, Graph: &g, Touched: touches(&g, context)}
}
