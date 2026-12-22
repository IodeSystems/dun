// graphview builds the viewer of docs/graphs/ (docs/graphs/README.md): one
// static HTML file with each graph as a diagram, a node's summary, sources
// and artifacts in a side panel, and a diff mode. bin/graph-view runs it.
//
//	graphview [-out DIR] GRAPH.yaml...                 DIR/index.html
//	graphview [-out DIR] -base A.yaml -change B.yaml [GRAPH.yaml...]
//	                                                   DIR/diff-<A>-<B>.html: B against A;
//	                                                   the other graphs say which flows it touches
//	graphview -check GRAPH.yaml...                     the graphs against the repo, the renders
//	                                                   on disk and the trials that walked the flows
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"strings"
)

//go:embed view.html
var viewHTML string

const defaultOut = "/mnt/ssd/games/.cache/dun-ux/graphs"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "graph-view:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	fl := flag.NewFlagSet("graph-view", flag.ContinueOnError)
	out := fl.String("out", defaultOut, "the directory the HTML file is written to")
	base := fl.String("base", "", "diff mode: the graph as it is")
	change := fl.String("change", "", "diff mode: the graph as proposed")
	checkOnly := fl.Bool("check", false, "check the graphs, the renders and the trials; write nothing")
	if err := fl.Parse(args); err != nil {
		return err
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	paths := fl.Args()
	if (*base == "") != (*change == "") {
		return errors.New("-base and -change go together")
	}
	gs, err := loadAll(paths)
	if err != nil {
		return err
	}
	if *checkOnly {
		errs := check(root, gs, true)
		terrs, missing := checkTrials(gs)
		errs = append(errs, terrs...)
		for _, m := range missing {
			errs = append(errs, "the trial is not on this machine: "+m)
		}
		for _, e := range errs {
			fmt.Fprintln(stdout, e)
		}
		if len(errs) > 0 {
			return fmt.Errorf("%d problems", len(errs))
		}
		fmt.Fprintf(stdout, "%d graphs, their renders and their trials: ok\n", len(gs))
		return nil
	}
	var d *Diff
	name := "index.html"
	if *base != "" {
		b, err := load(*base)
		if err != nil {
			return err
		}
		c, err := load(*change)
		if err != nil {
			return err
		}
		if errs := check(root, append(withStructure(gs, c), c), false); len(errs) > 0 {
			return fmt.Errorf("the change: %s", strings.Join(errs, "; "))
		}
		d = diff(b, c, gs)
		name = "diff-" + stem(*base) + "-" + stem(*change) + ".html"
	} else {
		if len(gs) == 0 {
			return errors.New("no graphs: graph-view docs/graphs/*.yaml")
		}
		if errs := check(root, gs, false); len(errs) > 0 {
			return fmt.Errorf("the graphs do not check out:\n  %s", strings.Join(errs, "\n  "))
		}
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	page, err := build(root, *out, gs, d)
	if err != nil {
		return err
	}
	dst := filepath.Join(*out, name)
	if err := os.WriteFile(dst, page, 0o644); err != nil {
		return err
	}
	if err := copyMermaid(root, *out); err != nil {
		return err
	}
	fmt.Fprintln(stdout, dst)
	return nil
}

// withStructure is gs without a graph of c's name (c stands for it).
func withStructure(gs []*Graph, c *Graph) []*Graph {
	var out []*Graph
	for _, g := range gs {
		if g.Name != c.Name {
			out = append(out, g)
		}
	}
	return out
}

func stem(p string) string { return strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)) }

// repoRoot is the directory with go.mod, from the working directory up.
func repoRoot() (string, error) {
	d, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			return d, nil
		}
		up := filepath.Dir(d)
		if up == d {
			return "", errors.New("not in the repo (no go.mod above here)")
		}
		d = up
	}
}

// copyMermaid puts the desk's mermaid beside the page: no network.
func copyMermaid(root, out string) error {
	src := filepath.Join(root, "desk/node_modules/mermaid/dist/mermaid.min.js")
	b, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("mermaid is in desk/node_modules (cd desk && pnpm install): %w", err)
	}
	dst := filepath.Join(out, "mermaid.min.js")
	if st, err := os.Stat(dst); err == nil && st.Size() == int64(len(b)) {
		return nil
	}
	return os.WriteFile(dst, b, 0o644)
}

// ---- the page's data

type viewCite struct {
	Cite
	Line    int    `json:"line"`
	Href    string `json:"href"`
	Excerpt string `json:"excerpt"`
}

type viewArtifact struct {
	Artifact
	Href string `json:"href"`
	Img  string `json:"img,omitempty"`
	Text string `json:"text,omitempty"` // a doc's or decision's section
	// Code is a code artifact's place and excerpt.
	Code []viewCite `json:"code,omitempty"`
}

type viewNode struct {
	Node
	Sources   []viewCite     `json:"sources"`
	StuckCode []viewCite     `json:"stuckCode,omitempty"`
	Arts      []viewArtifact `json:"arts"`
}

type viewGraph struct {
	*Graph
	VNodes  []viewNode `json:"vnodes"`
	File    string     `json:"file"`
	Touched []Touch    `json:"touched,omitempty"`
}

func build(root, out string, gs []*Graph, d *Diff) ([]byte, error) {
	files := map[string]string{}
	read := func(p string) string {
		if s, ok := files[p]; ok {
			return s
		}
		b, _ := os.ReadFile(filepath.Join(root, p))
		files[p] = string(b)
		return files[p]
	}
	cites := func(cs []Cite) []viewCite {
		var out []viewCite
		for _, c := range cs {
			src := read(c.File)
			ln := defLine(src, c)
			out = append(out, viewCite{Cite: c, Line: ln, Href: "file://" + filepath.Join(root, c.File), Excerpt: excerpt(src, ln, 40)})
		}
		return out
	}
	view := func(g *Graph) viewGraph {
		v := viewGraph{Graph: g, File: g.file}
		for _, n := range g.Nodes {
			vn := viewNode{Node: n, Sources: cites(n.Source), StuckCode: cites(n.StuckAt)}
			for _, a := range n.Artifacts {
				va := viewArtifact{Artifact: a, Href: a.URL}
				if a.Type == "code" {
					va.Code = cites([]Cite{{File: a.Path, Symbol: a.Symbol, Text: a.Text}})
					va.Href = va.Code[0].Href
					vn.Arts = append(vn.Arts, va)
					continue
				}
				if a.Path != "" {
					abs := a.Path
					if !filepath.IsAbs(abs) {
						abs = filepath.Join(root, a.Path)
					}
					va.Href = "file://" + abs
					if a.Anchor != "" {
						va.Href += "#" + a.Anchor
						va.Text = clip(sections(read(a.Path))[a.Anchor], 6000)
					}
					if a.Type == "render" {
						va.Img = va.Href
						if rel, err := filepath.Rel(out, abs); err == nil && !strings.HasPrefix(rel, "..") {
							va.Img = rel
						}
					}
				}
				vn.Arts = append(vn.Arts, va)
			}
			v.VNodes = append(v.VNodes, vn)
		}
		return v
	}
	data := struct {
		Graphs []viewGraph `json:"graphs"`
		Diff   *Diff       `json:"diff"`
		DiffG  *viewGraph  `json:"diffGraph"`
		Root   string      `json:"root"`
	}{Diff: d, Root: root}
	for _, g := range gs {
		v := view(g)
		v.Touched = touches(g, gs)
		data.Graphs = append(data.Graphs, v)
	}
	if d != nil {
		v := view(d.Graph)
		v.Touched = d.Touched
		data.DiffG = &v
	}
	js, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	t, err := template.New("view").Parse(viewHTML)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	title := "docs/graphs"
	if d != nil {
		title = "diff: " + stem(d.Base) + " → " + stem(d.Change)
	}
	if err := t.Execute(&b, map[string]any{"Title": title, "Data": template.JS(js)}); err != nil {
		return nil, err
	}
	return []byte(b.String()), nil
}

// excerpt is up to n lines of src from line ln (1-based).
func excerpt(src string, ln, n int) string {
	if ln < 1 {
		return ""
	}
	lines := strings.Split(src, "\n")
	if ln > len(lines) {
		return ""
	}
	end := min(len(lines), ln-1+n)
	return strings.Join(lines[ln-1:end], "\n")
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…"
}
