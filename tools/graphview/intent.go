package main

// The intent check (guidelines/design-review.md, "An independent reading
// must match the intent"; docs/graphs/intent/README.md). Intent is written
// apart from the build, each claim cited to the design text it comes from;
// a blind run is a fresh agent's reading of a built graph; a finding on a
// node is a mismatch of the two. Only the files are checked here: the
// agents that write them do not run in a test.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// intentDir is where the intent files are, under the repo.
const intentDir = "docs/graphs/intent"

// Sources is one citation or a list of them: `source: {file, lines}` or
// `source: [{…}, {…}]`.
type Sources []Source

// Source cites design text (lines) or code (symbol, text).
type Source struct {
	File   string `yaml:"file" json:"file"`
	Lines  string `yaml:"lines,omitempty" json:"lines,omitempty"` // "12" or "12-15"
	Symbol string `yaml:"symbol,omitempty" json:"symbol,omitempty"`
	Text   string `yaml:"text,omitempty" json:"text,omitempty"`
}

func (s *Sources) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.MappingNode {
		var one Source
		if err := n.Decode(&one); err != nil {
			return err
		}
		*s = Sources{one}
		return nil
	}
	var many []Source
	if err := n.Decode(&many); err != nil {
		return err
	}
	*s = many
	return nil
}

// Claim is one plain, observable sentence.
type Claim struct {
	ID       string  `yaml:"id"`
	Text     string  `yaml:"text"`
	Source   Sources `yaml:"source,omitempty"`   // intent: where it was asked
	Node     string  `yaml:"node,omitempty"`     // a blind run's: the node it is about
	Evidence Sources `yaml:"evidence,omitempty"` // a blind run's: what it read it from
}

// Intent is docs/graphs/intent/<graph>.yaml.
type Intent struct {
	Name      string   `yaml:"name"`
	Kind      string   `yaml:"kind"`
	Scope     string   `yaml:"scope"`
	WrittenBy string   `yaml:"written_by"`
	Claims    []Claim  `yaml:"claims"`
	Gaps      []string `yaml:"gaps"`
}

// Blind is docs/graphs/intent/blind/<graph>.<run>.yaml.
type Blind struct {
	Graph  string  `yaml:"graph"`
	Run    int     `yaml:"run"`
	Claims []Claim `yaml:"claims"`
}

var linesRe = regexp.MustCompile(`^(\d+)(?:-(\d+))?$`)

// lastLine is the last line lines cites ("12", "12-15", "3, 6-7"), and
// whether it is that shape.
func lastLine(lines string) (int, bool) {
	last := 0
	for _, part := range strings.Split(lines, ",") {
		m := linesRe.FindStringSubmatch(strings.TrimSpace(part))
		if m == nil {
			return 0, false
		}
		end := m[1]
		if m[2] != "" {
			end = m[2]
		}
		n, _ := strconv.Atoi(end)
		last = max(last, n)
	}
	return last, true
}

// intentFiles reads the intent and blind files under dir (repo-relative).
func intentFiles(root, dir string) (map[string]*Intent, map[string]*Blind, []string) {
	var errs []string
	intents := map[string]*Intent{}
	blinds := map[string]*Blind{}
	read := func(p string, v any) bool {
		b, err := os.ReadFile(filepath.Join(root, p))
		if err != nil {
			errs = append(errs, err.Error())
			return false
		}
		dec := yaml.NewDecoder(strings.NewReader(string(b)))
		dec.KnownFields(true)
		if err := dec.Decode(v); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", p, err))
			return false
		}
		return true
	}
	ps, _ := filepath.Glob(filepath.Join(root, dir, "*.yaml"))
	for _, p := range ps {
		rel, _ := filepath.Rel(root, p)
		var in Intent
		if read(rel, &in) {
			intents[rel] = &in
		}
	}
	bs, _ := filepath.Glob(filepath.Join(root, dir, "blind", "*.yaml"))
	for _, p := range bs {
		rel, _ := filepath.Rel(root, p)
		var b Blind
		if read(rel, &b) {
			blinds[rel] = &b
		}
	}
	cs, _ := filepath.Glob(filepath.Join(root, dir, "compare", "*.yaml"))
	for _, p := range cs {
		rel, _ := filepath.Rel(root, p)
		var cmp Compare
		if read(rel, &cmp) && cmp.Graph+".yaml" != filepath.Base(p) {
			errs = append(errs, fmt.Sprintf("%s: is named for its graph, %s.yaml", rel, cmp.Graph))
		}
	}
	return intents, blinds, errs
}

// Compare is docs/graphs/intent/compare/<graph>.yaml, a judge's comparison.
type Compare struct {
	Graph  string `yaml:"graph"`
	Judge  string `yaml:"judge"`
	Intent []struct {
		Claim         string   `yaml:"claim"`
		Status        string   `yaml:"status"` // matched | missing
		ReaderOmitted bool     `yaml:"reader_omitted"`
		Node          string   `yaml:"node"`
		By            []string `yaml:"by"`
		Note          string   `yaml:"note"`
	} `yaml:"intent"`
	Extra []struct {
		By   []string `yaml:"by"`
		Node string   `yaml:"node"`
		Text string   `yaml:"text"`
	} `yaml:"extra"`
	Agreement struct {
		Run1 struct {
			Claims int `yaml:"claims"`
			Also   int `yaml:"also_in_run2"`
		} `yaml:"run1"`
		Run2 struct {
			Claims int `yaml:"claims"`
			Also   int `yaml:"also_in_run1"`
		} `yaml:"run2"`
	} `yaml:"agreement"`
}

// checkIntent checks the intent files under dir against the graphs: each
// intent names a graph and each claim cites the lines it comes from, lines
// the file has; each blind run's claim is about a node of its graph. open
// is the findings marked missing that nothing has resolved yet.
func checkIntent(root, dir string, gs []*Graph) (errs, open []string) {
	byName := map[string]*Graph{}
	for _, g := range gs {
		byName[g.Name] = g
	}
	intents, blinds, errs := intentFiles(root, dir)
	lineCount := map[string]int{}
	lines := func(p string) int {
		if n, ok := lineCount[p]; ok {
			return n
		}
		b, err := os.ReadFile(filepath.Join(root, p))
		n := -1
		if err == nil {
			n = strings.Count(string(b), "\n") + 1
		}
		lineCount[p] = n
		return n
	}
	for _, p := range sortedKeys(intents) {
		in := intents[p]
		if byName[in.Name] == nil {
			errs = append(errs, fmt.Sprintf("%s: names no graph %q", p, in.Name))
		}
		if strings.TrimSpace(filepath.Base(p)) != in.Name+".yaml" {
			errs = append(errs, fmt.Sprintf("%s: is named for its graph, %s.yaml", p, in.Name))
		}
		if len(in.Claims) == 0 && len(in.Gaps) == 0 {
			errs = append(errs, fmt.Sprintf("%s: no claims and no gaps", p))
		}
		seen := map[string]bool{}
		for _, cl := range in.Claims {
			where := fmt.Sprintf("%s: claim %s", p, cl.ID)
			if cl.ID == "" || seen[cl.ID] {
				errs = append(errs, where+": a claim has an id, unique in its file")
			}
			seen[cl.ID] = true
			if strings.TrimSpace(cl.Text) == "" {
				errs = append(errs, where+": no text")
			}
			if len(cl.Source) == 0 {
				errs = append(errs, where+": no source: an intent claim cites the design text it comes from")
			}
			for _, s := range cl.Source {
				last, ok := lastLine(s.Lines)
				switch {
				case s.File == "":
					errs = append(errs, where+": a source names its file")
				case !ok:
					errs = append(errs, fmt.Sprintf("%s: %s: lines are N, N-M or a comma list of them, not %q", where, s.File, s.Lines))
				default:
					if n := lines(s.File); n < 0 {
						errs = append(errs, fmt.Sprintf("%s: %s does not exist", where, s.File))
					} else if last > n {
						errs = append(errs, fmt.Sprintf("%s: %s has %d lines, not %s", where, s.File, n, s.Lines))
					}
				}
			}
		}
	}
	for _, p := range sortedKeys(blinds) {
		b := blinds[p]
		g := byName[b.Graph]
		if g == nil {
			errs = append(errs, fmt.Sprintf("%s: names no graph %q", p, b.Graph))
			continue
		}
		for _, cl := range b.Claims {
			if !g.has(cl.Node) && !anyHas(gs, cl.Node) { // a flow's claim may be on a structure node that serves it
				errs = append(errs, fmt.Sprintf("%s: claim %s: %s has no node %q", p, cl.ID, g.Name, cl.Node))
			}
		}
	}
	for _, g := range gs {
		for _, n := range g.Nodes {
			for _, a := range n.Artifacts {
				if a.Type == "finding" && a.Finding == "missing" && strings.TrimSpace(a.Resolved) == "" {
					open = append(open, fmt.Sprintf("%s/%s: %s", g.Name, n.ID, a.Title))
				}
			}
		}
	}
	return errs, open
}

// claimIDs is the claim ids of an intent or blind file, nil when it is not one.
func claimIDs(root, p string) map[string]bool {
	b, err := os.ReadFile(filepath.Join(root, p))
	if err != nil {
		return nil
	}
	var v struct {
		Claims []Claim `yaml:"claims"`
	}
	if yaml.Unmarshal(b, &v) != nil {
		return nil
	}
	ids := map[string]bool{}
	for _, c := range v.Claims {
		ids[c.ID] = true
	}
	return ids
}

// finding checks a finding artifact: what kind, the claim it is (an intent
// claim for a missing one, a blind run's for an extra), and its evidence.
func (c *checker) finding(g *Graph, where string, a Artifact) {
	p, id := a.split()
	if a.Finding != "missing" && a.Finding != "extra" {
		c.fail(g, "%s: a finding is missing or extra, not %q", where, a.Finding)
	}
	switch {
	case a.Finding == "missing" && filepath.Dir(p) != intentDir:
		c.fail(g, "%s: a missing finding's target is the intent claim, %s/<graph>.yaml#<id>", where, intentDir)
	case a.Finding == "extra" && filepath.Dir(p) != intentDir+"/blind":
		c.fail(g, "%s: an extra finding's target is the blind run's claim, %s/blind/<graph>.<run>.yaml#<id>", where, intentDir)
	}
	if ids := claimIDs(c.root, p); ids == nil {
		c.fail(g, "%s: %s is not an intent or blind file", where, p)
	} else if !ids[id] {
		c.fail(g, "%s: %s has no claim %q", where, p, id)
	}
	if len(a.Evidence) == 0 {
		c.fail(g, "%s: a finding has its evidence", where)
	}
	for _, e := range a.Evidence {
		if _, ok := c.read(e.File); !ok {
			c.fail(g, "%s: evidence %s does not exist", where, e.File)
		}
	}
}

func anyHas(gs []*Graph, id string) bool {
	for _, g := range gs {
		if g.has(id) {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
