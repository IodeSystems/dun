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
	Kind    string `yaml:"kind" json:"kind"` // structure | area | flow
	Title   string `yaml:"title" json:"title"`
	Summary string `yaml:"summary" json:"summary"`
	// An area's (guidelines/design-review.md "Scale: fractal areas with
	// responsibility seams"): its responsibility in one sentence, and its
	// seams, each the contract it crosses to reach a neighbouring area.
	Owns  string `yaml:"owns,omitempty" json:"owns,omitempty"`
	Seams []Seam `yaml:"seams,omitempty" json:"seams,omitempty"`
	// A flow's app: desk (the default: its states render from ux/fixtures)
	// or another, whose screen states carry their pictures as artifacts.
	App string `yaml:"app,omitempty" json:"app,omitempty"`
	// A flow's: the structure graph its nodes' structure ids are in, the
	// goal it walks (ux/goals/<name>.md), the view (old, the desk: the Asks
	// view went in docs/notes/desk-asks.md phase g), and the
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

// Seam is an area's crossing into a neighbouring area: the area, how it
// crosses (api: routes or methods; props: a component's props; events:
// what one emits and the other handles), and the contract, every operation
// it crosses cited where it is defined. A seam carries artifacts too, a
// sequence diagram of the crossing among them.
type Seam struct {
	To        string     `yaml:"to" json:"to"`
	Kind      string     `yaml:"kind" json:"kind"` // api | props | events
	Contract  []Contract `yaml:"contract" json:"contract"`
	Artifacts []Artifact `yaml:"artifacts,omitempty" json:"artifacts,omitempty"`
	Status    string     `yaml:"status,omitempty" json:"status,omitempty"`
}

// Contract is one operation, event or prop a seam crosses, and where it is.
type Contract struct {
	Op     string `yaml:"op" json:"op"`
	File   string `yaml:"file" json:"file"`
	Symbol string `yaml:"symbol,omitempty" json:"symbol,omitempty"`
	Text   string `yaml:"text,omitempty" json:"text,omitempty"`
}

func (c Contract) cite() Cite { return Cite{File: c.File, Symbol: c.Symbol, Text: c.Text} }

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
	ID      string   `yaml:"id" json:"id"`
	Kind    string   `yaml:"kind" json:"kind"`
	Title   string   `yaml:"title" json:"title"`
	Summary string   `yaml:"summary" json:"summary"`
	Group   string   `yaml:"group,omitempty" json:"group,omitempty"`
	Area    string   `yaml:"area,omitempty" json:"area,omitempty"` // kind area: the area graph it opens
	Source  []Cite   `yaml:"source,omitempty" json:"source,omitempty"`
	Status  string   `yaml:"status" json:"status"`                     // current | added | removed | changed
	Serves  []string `yaml:"serves,omitempty" json:"serves,omitempty"` // a flow node's: the structure nodes that draw it
	Stuck   string   `yaml:"stuck,omitempty" json:"stuck,omitempty"`
	StuckAt []Cite   `yaml:"stuck_at,omitempty" json:"stuck_at,omitempty"`
	// A screen state's: the desk put in it straight from a fixture, each a
	// variant (bin/graph-view --render draws them).
	States    []State    `yaml:"states,omitempty" json:"states,omitempty"`
	Artifacts []Artifact `yaml:"artifacts,omitempty" json:"artifacts,omitempty"`
	// Phase is the proposal's increment that carries a change ("" none):
	// a proposal ships in phases, each a working system.
	Phase string `yaml:"phase,omitempty" json:"phase,omitempty"`
}

// State is a screen state's render: a fixture (ux/fixtures/<name>), what is
// open and in focus (desk/src/uxstate.ts applies it on load, from the
// address), the variant it shows, and its sizes. Replay is the fallback, a
// trial's commands (click, type, key, until) after the selection, for a
// state no selection reaches; one that changes the data (a session started,
// a message sent, an approval) names its chain, and renders in its own
// machine, its states' shots taken along one replay.
type State struct {
	Fixture   string            `yaml:"fixture" json:"fixture"`
	Variant   string            `yaml:"variant" json:"variant"`
	Select    map[string]string `yaml:"select" json:"select"`
	Viewports []string          `yaml:"viewports,omitempty" json:"viewports,omitempty"`
	Replay    []string          `yaml:"replay,omitempty" json:"replay,omitempty"`
	Chain     string            `yaml:"chain,omitempty" json:"chain,omitempty"`
}

// sizes is the state's viewports, the laptop's and the phone's by default.
func (s State) sizes() []string {
	if len(s.Viewports) > 0 {
		return s.Viewports
	}
	return defaultViewports
}

var (
	defaultViewports = []string{"1440x900", "390x844"}
	variants         = map[string]bool{"typical": true, "empty": true, "long-names": true, "many": true, "pending": true, "done": true}
	selectKeys       = map[string]bool{"view": true, "context": true, "ask": true, "item": true, "panel": true, "text": true, "focus": true}
	viewportRe       = regexp.MustCompile(`^[1-9][0-9]{2,3}x[1-9][0-9]{2,3}$`)
	replayRe         = regexp.MustCompile(`^(phone )?(click|type|key|until) \S`) // "phone ": at the phone's size only
	issueRe          = regexp.MustCompile(`^i_[0-9a-z]{20,}$`)
)

// Edge is a use, call or read between structure nodes, or a person's action
// between screen states (click, type, key), labelled with the visible text.
type Edge struct {
	From  string `yaml:"from" json:"from"`
	To    string `yaml:"to" json:"to"`
	Kind  string `yaml:"kind" json:"kind"`
	Label string `yaml:"label,omitempty" json:"label,omitempty"`
	// An edge into an area node: the node in that area it reaches.
	At string `yaml:"at,omitempty" json:"at,omitempty"`
	// A structure edge across a process (a socket, a protocol): no call
	// or import carries it, so it cites the wire, the sender's place
	// first (a file of the from node's), then each hop to the handler.
	Wire []Cite `yaml:"wire,omitempty" json:"wire,omitempty"`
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

// Artifact hangs on a node, as many as apply: what it is, where, and the
// two things that make it more than a link: how it bears on the node
// (relevance) and what it means for the node: a constraint, a decision it
// forces, a risk, or what a change here must keep (implies).
//
// target is a repo path (a doc or decision with #anchor, code with
// #Symbol), a path outside the repo (~/… or /…: a guideline, a trial), a
// URL, or an aw4 issue id. A render is drawn from the node's states; one
// written here is a picture made otherwise.
type Artifact struct {
	Type      string `yaml:"type" json:"type"` // render | mockup | doc | decision | ref | link | code | trial | issue | sequence
	Target    string `yaml:"target" json:"target"`
	Title     string `yaml:"title" json:"title"`
	Relevance string `yaml:"relevance" json:"relevance"`
	Implies   string `yaml:"implies" json:"implies"`
	// a finding's (docs/graphs/intent/): missing (the intent says it, the
	// build does not) or extra (the build does it, the intent never asked);
	// its evidence; and, once settled, how.
	Finding  string  `yaml:"finding,omitempty" json:"finding,omitempty"`
	Evidence Sources `yaml:"evidence,omitempty" json:"evidence,omitempty"`
	Resolved string  `yaml:"resolved,omitempty" json:"resolved,omitempty"`
}

// split is the target's path and its #anchor.
func (a Artifact) split() (string, string) {
	if i := strings.LastIndex(a.Target, "#"); i >= 0 && !isURL(a.Target) {
		return a.Target[:i], a.Target[i+1:]
	}
	return a.Target, ""
}

func isURL(t string) bool { return strings.HasPrefix(t, "https://") || strings.HasPrefix(t, "http://") }

// outside is whether p is outside the repo: ~/… or absolute.
func outside(p string) bool { return strings.HasPrefix(p, "~/") || filepath.IsAbs(p) }

// expand is p with ~ as the home.
func expand(p string) string {
	if strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

var (
	structureKinds = map[string]bool{"component": true, "store": true, "route": true, "endpoint": true, "service": true, "area": true}
	seamKinds      = map[string]bool{"api": true, "props": true, "events": true}
	statuses       = map[string]bool{"current": true, "added": true, "removed": true, "changed": true}
	structureEdges = map[string]bool{"uses": true, "calls": true, "reads": true, "seam": true}
	flowEdges      = map[string]bool{"click": true, "type": true, "key": true}
	artifactTypes  = map[string]bool{"render": true, "mockup": true, "doc": true, "decision": true, "ref": true, "link": true, "code": true, "trial": true, "issue": true, "sequence": true, "finding": true}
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
		if !g.top() {
			continue
		}
		where := map[string]string{}
		for _, a := range tree(g.Name, byName) {
			for _, n := range a.Nodes {
				if n.Kind == "area" {
					continue
				}
				if w := where[n.ID]; w != "" && w != a.Name {
					c.fail(g, "node %s is in two of its areas: %s and %s", n.ID, w, a.Name)
				}
				where[n.ID] = a.Name
			}
		}
	}
	for _, g := range gs {
		if !g.structural() && g.Kind != "flow" {
			c.fail(g, "kind is structure, area or flow, not %q", g.Kind)
			continue
		}
		if g.Kind == "area" {
			c.area(g, byName)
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
			if g.structural() {
				if !structureKinds[n.Kind] {
					c.fail(g, "%s: a structure node's kind is component, store, route, endpoint, service or area, not %q", where, n.Kind)
				}
				if n.Kind == "area" {
					if a := byName[n.Area]; a == nil || a.Kind != "area" {
						c.fail(g, "%s: an area node opens an area graph (area: <its name>), and %q is none", where, n.Area)
					}
				} else if n.Area != "" {
					c.fail(g, "%s: area is an area node's", where)
				}
				if len(n.Source) == 0 && n.Status != "added" && n.Kind != "area" {
					c.fail(g, "%s: a structure node cites its file and symbol", where)
				}
				if len(n.Serves) > 0 {
					c.fail(g, "%s: serves is a flow node's", where)
				}
			} else {
				if n.Kind != "screen-state" {
					c.fail(g, "%s: a flow node's kind is screen-state, not %q", where, n.Kind)
				}
				if len(n.Serves) == 0 && g.desk() {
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
			if g.Kind == "flow" && g.desk() && len(n.States) == 0 {
				c.fail(g, "%s: a screen state names at least one state to render it from (states)", where)
			}
			if g.structural() && len(n.States) > 0 {
				c.fail(g, "%s: states are a screen state's", where)
			}
			seen := map[string]bool{}
			for _, st := range n.States {
				c.state(g, where, st, seen)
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
			if g.structural() {
				c.structureEdge(g, byName, where, e)
			}
			for _, ct := range e.Wire {
				c.cite(g, where+" wire", ct)
			}
			if g.Kind == "flow" {
				if !flowEdges[e.Kind] {
					c.fail(g, "%s: a flow edge is click, type or key, not %q", where, e.Kind)
				}
				if e.Label == "" || (e.Step == 0 && e.Status == "current") {
					c.fail(g, "%s: a flow edge has the visible text as its label and its step in the script", where)
				}
				if len(e.Serves) == 0 && g.desk() {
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

// structural is whether g is what the code is: a structure graph or an area.
func (g *Graph) structural() bool { return g.Kind == "structure" || g.Kind == "area" }

// desk is whether a flow is the desk's: its states render from ux/fixtures.
func (g *Graph) desk() bool { return g.App == "" || g.App == "desk" }

// seam is g's seam to area a, nil when it has none.
func (g *Graph) seam(a string) *Seam {
	for i := range g.Seams {
		if g.Seams[i].To == a {
			return &g.Seams[i]
		}
	}
	return nil
}

// area checks an area graph: its responsibility, and each seam's kind and
// contract, every operation cited where it is defined. In an area whose
// nodes are areas (the top of a tree), each seam edge between two of them
// is the from-area's seam, and each such seam is drawn.
func (c *checker) area(g *Graph, byName map[string]*Graph) {
	if strings.TrimSpace(g.Owns) == "" {
		c.fail(g, "an area says what it owns, in one sentence (owns)")
	}
	for _, sm := range g.Seams {
		where := "seam to " + sm.To
		if a := byName[sm.To]; a == nil || a.Kind != "area" {
			c.fail(g, "%s: no area graph %q", where, sm.To)
		}
		if !seamKinds[sm.Kind] {
			c.fail(g, "%s: a seam's kind is api, props or events, not %q", where, sm.Kind)
		}
		if len(sm.Contract) == 0 {
			c.fail(g, "%s: a seam lists its contract: the operations, events or props it crosses", where)
		}
		for _, ct := range sm.Contract {
			if ct.Op == "" {
				c.fail(g, "%s: a contract entry names its operation (op)", where)
			}
			c.cite(g, where+" "+ct.Op, ct.cite())
		}
		for _, a := range sm.Artifacts {
			c.artifact(g, where, a, false)
		}
	}
	areaOf := map[string]string{} // node id → the area it opens
	for _, n := range g.Nodes {
		if n.Kind == "area" {
			areaOf[n.ID] = n.Area
		}
	}
	drawn := map[string]bool{}
	for _, e := range g.Edges {
		if e.Kind == "seam" {
			drawn[areaOf[e.From]+"\x00"+areaOf[e.To]] = true
		}
	}
	for _, n := range g.Nodes {
		a := byName[n.Area]
		if n.Kind != "area" || a == nil || !g.top() {
			continue
		}
		for _, sm := range a.Seams {
			for id, to := range areaOf {
				if to == sm.To && !drawn[n.Area+"\x00"+to] {
					c.fail(g, "%s's seam to %s is no seam edge here (%s → %s)", n.Area, to, n.ID, id)
				}
			}
		}
	}
}

// structureEdge checks a structure or area edge: its kind, and an edge
// that ends at an area node: a seam edge between two area nodes is the
// from-area's seam; any other into an area names the node it reaches
// there (at), across a seam this area has.
func (c *checker) structureEdge(g *Graph, byName map[string]*Graph, where string, e Edge) {
	if !structureEdges[e.Kind] {
		c.fail(g, "%s: a structure edge is uses, calls, reads or seam, not %q", where, e.Kind)
		return
	}
	from, to := g.node(e.From), g.node(e.To)
	if from == nil || to == nil {
		return
	}
	if e.Kind == "seam" {
		if from.Kind != "area" || to.Kind != "area" {
			c.fail(g, "%s: a seam edge is between two area nodes", where)
		} else if a := byName[from.Area]; a != nil && a.seam(to.Area) == nil {
			c.fail(g, "%s: %s has no seam to %s", where, from.Area, to.Area)
		}
		return
	}
	if from.Kind == "area" {
		c.fail(g, "%s: an edge is drawn in the graph of its from node's area, not from an area node", where)
		return
	}
	if to.Kind != "area" {
		if e.At != "" {
			c.fail(g, "%s: at is an edge into an area node's", where)
		}
		return
	}
	if g.seam(to.Area) == nil {
		c.fail(g, "%s: it crosses into %s, and %s has no seam to it", where, to.Area, g.Name)
	}
	if a := byName[to.Area]; a != nil && (e.At == "" || a.node(e.At) == nil || a.node(e.At).Kind == "area") {
		c.fail(g, "%s: an edge into area %s names the node it reaches there (at), not %q", where, to.Area, e.At)
	}
}

// tree is the graphs under the structure or area graph named root: it,
// and the area graphs its area nodes open, all the way down.
func tree(root string, byName map[string]*Graph) []*Graph {
	var out []*Graph
	seen := map[string]bool{}
	var walk func(string)
	walk = func(name string) {
		g := byName[name]
		if g == nil || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, g)
		for _, n := range g.Nodes {
			if n.Kind == "area" {
				walk(n.Area)
			}
		}
	}
	walk(root)
	return out
}

// homes are the graphs under root by node id: where each node that is not
// an area node lives.
func homes(root string, byName map[string]*Graph) map[string]string {
	out := map[string]string{}
	for _, g := range tree(root, byName) {
		for _, n := range g.Nodes {
			if n.Kind != "area" {
				out[n.ID] = g.Name
			}
		}
	}
	return out
}

// top is whether g is the top of a tree of areas: every node an area.
func (g *Graph) top() bool {
	for _, n := range g.Nodes {
		if n.Kind != "area" {
			return false
		}
	}
	return len(g.Nodes) > 0
}

// parents are each area graph's parent: the top whose area node opens it
// (an area node in another area is a neighbour at a seam, not a parent).
func parents(gs []*Graph) map[string]string {
	out := map[string]string{}
	for _, g := range gs {
		if !g.top() {
			continue
		}
		for _, n := range g.Nodes {
			if n.Area != g.Name {
				out[n.Area] = g.Name
			}
		}
	}
	return out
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
	if len(ids) == 0 && !g.desk() {
		return
	}
	if byName[g.Structure] == nil {
		c.fail(g, "structure graph %q is not loaded", g.Structure)
		return
	}
	home := homes(g.Structure, byName)
	for _, r := range ids {
		if home[r] == "" {
			c.fail(g, "%s: %s (and the areas under it) has no node %s", where, g.Structure, r)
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

func (c *checker) artifact(g *Graph, where string, a Artifact, outsideToo bool) {
	where = fmt.Sprintf("%s: artifact %q", where, a.Title)
	if !artifactTypes[a.Type] {
		c.fail(g, "%s: an artifact is render, mockup, doc, decision, ref, link, code, trial, issue, sequence or finding, not %q", where, a.Type)
	}
	if a.Target == "" || a.Title == "" {
		c.fail(g, "%s: an artifact has a target and a title", where)
		return
	}
	if strings.TrimSpace(a.Relevance) == "" || strings.TrimSpace(a.Implies) == "" {
		c.fail(g, "%s: an artifact says how it bears on the node (relevance) and what it implies for it (implies)", where)
	}
	switch {
	case a.Type == "finding":
		c.finding(g, where, a)
		return
	case a.Type == "issue":
		if !issueRe.MatchString(a.Target) {
			c.fail(g, "%s: an issue's target is its aw4 id (i_…), not %q", where, a.Target)
		}
		return
	case isURL(a.Target):
		if a.Type != "link" && a.Type != "ref" {
			c.fail(g, "%s: a URL is a link or a ref", where)
		}
		return
	case a.Type == "link":
		c.fail(g, "%s: a link's target is a URL", where)
		return
	}
	p, anchor := a.split()
	if a.Type == "decision" && (p != "docs/decisions.md" || anchor == "") {
		c.fail(g, "%s: a decision is docs/decisions.md#<its anchor>", where)
	}
	if outside(p) {
		// a guideline, a trial: checked when the machine has them (-check)
		if outsideToo {
			src, err := os.ReadFile(expand(p))
			if err != nil {
				c.fail(g, "%s: %s is not there", where, p)
			} else if anchor != "" && strings.HasSuffix(p, ".md") {
				if _, ok := sections(string(src))[anchor]; !ok {
					c.fail(g, "%s: %s has no heading #%s", where, p, anchor)
				}
			}
		}
		return
	}
	src, ok := c.read(p)
	if !ok {
		c.fail(g, "%s: %s does not exist", where, p)
		return
	}
	if anchor == "" {
		return
	}
	if strings.HasSuffix(p, ".md") {
		if _, ok := sections(src)[anchor]; !ok {
			c.fail(g, "%s: %s has no heading #%s", where, p, anchor)
		}
	} else if defLine(src, Cite{File: p, Symbol: anchor}) == 0 {
		c.fail(g, "%s: %s defines no %s", where, p, anchor)
	}
}

func (c *checker) state(g *Graph, where string, st State, seen map[string]bool) {
	where = fmt.Sprintf("%s: state %s/%s", where, st.Fixture, st.Variant)
	if st.Fixture == "" {
		c.fail(g, "%s: a state names its fixture", where)
	} else if _, ok := c.read(filepath.Join("ux/fixtures", st.Fixture, "fixture.json")); !ok {
		c.fail(g, "%s: there is no fixture ux/fixtures/%s", where, st.Fixture)
	}
	if !variants[st.Variant] {
		c.fail(g, "%s: a variant is typical, empty, long-names, many, pending or done, not %q", where, st.Variant)
	}
	if seen[st.Variant] {
		c.fail(g, "%s: two states of a node have one variant", where)
	}
	seen[st.Variant] = true
	if st.Select["view"] != "old" {
		c.fail(g, "%s: select names the view, old (the desk; the Asks view is gone)", where)
	} else if g.View != "" && st.Select["view"] != g.View {
		c.fail(g, "%s: the flow is the %s view's, the state the %s view's", where, g.View, st.Select["view"])
	}
	for k := range st.Select {
		if !selectKeys[k] {
			c.fail(g, "%s: select has view, context, ask, item, panel, text and focus, not %q", where, k)
		}
	}
	for _, v := range st.Viewports {
		if !viewportRe.MatchString(v) {
			c.fail(g, "%s: a viewport is WxH, not %q", where, v)
		}
	}
	for _, r := range st.Replay {
		if !replayRe.MatchString(r) {
			c.fail(g, "%s: a replay step is click, type, key or until and its text (phone first: at the phone's size only), not %q", where, r)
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
	if g.Goal == "" || g.View == "" || g.desk() && g.View != "old" {
		c.fail(g, "a flow names its goal and its view (the desk's: old; the Asks view is gone)")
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
		if !g.desk() && g.Trial == "" {
			continue // another app's flow: its pictures are its nodes' artifacts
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
	byName := map[string]*Graph{}
	for _, x := range context {
		byName[x.Name] = x
	}
	byName[g.Name] = g
	for _, f := range context {
		if f.Kind != "flow" || !under(g.Name, f.Structure, byName) {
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

// under is whether graph name is root or one of the areas under it.
func under(name, root string, byName map[string]*Graph) bool {
	for _, a := range tree(root, byName) {
		if a.Name == name {
			return true
		}
	}
	return false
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
