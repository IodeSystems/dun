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
//	graphview -code GRAPH.yaml...                      the structure inside each area, from
//	                                                   the code: each drawn edge and what is
//	                                                   behind it, the edges with nothing behind
//	                                                   them (it fails on one), and the imports
//	                                                   no edge draws
//	graphview -render [-only G[/NODE],…] [-check] GRAPH.yaml...
//	                                                   each screen state's states drawn by the
//	                                                   desk in the sandbox, into DIR/renders/
//	                                                   <graph>/<node>/<variant>-<WxH>.png, a
//	                                                   machine a fixture; with -check, fails on
//	                                                   a state it could not reach, and says why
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
	"sort"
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
	checkOnly := fl.Bool("check", false, "check the graphs, the renders and the trials; write nothing (with -render: fail on a state not reached)")
	doRender := fl.Bool("render", false, "draw the screen states' states in the sandbox (bin/ux-desk render), then write the page")
	only := fl.String("only", "", "with -render: the graphs or graph/node to draw, comma-separated (all when empty)")
	lock := fl.String("lock", os.Getenv("UX_GATE_LOCK"), "with -render: the gate lock each machine runs under (flock -o, in a MemoryMax scope); none when empty")
	intentOnly := fl.Bool("intent", false, "check the intent files (docs/graphs/intent/): every claim cited, every finding well formed; fail on a missing finding not resolved")
	codeOnly := fl.Bool("code", false, "list each area's edges from the code: what is behind each drawn one, and the imports none draws")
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
	if *intentOnly {
		errs := check(root, gs, false)
		ierrs, open := checkIntent(root, intentDir, gs)
		errs = append(errs, ierrs...)
		for _, e := range errs {
			fmt.Fprintln(stdout, e)
		}
		for _, o := range open {
			fmt.Fprintln(stdout, "missing, not resolved:", o)
		}
		if len(errs)+len(open) > 0 {
			return fmt.Errorf("%d problems, %d missing findings not resolved", len(errs), len(open))
		}
		fmt.Fprintf(stdout, "%d graphs, their intent and findings: ok\n", len(gs))
		return nil
	}
	if *codeOnly {
		backed, unbacked, undrawn := facts(root, gs)
		for _, f := range backed {
			fmt.Fprintln(stdout, "drawn:   ", f)
		}
		for _, f := range undrawn {
			fmt.Fprintln(stdout, "undrawn: ", f)
		}
		for _, f := range unbacked {
			fmt.Fprintln(stdout, "NOTHING BEHIND:", f)
		}
		if len(unbacked) > 0 {
			return fmt.Errorf("%d drawn edges have no import, call or route behind them", len(unbacked))
		}
		return nil
	}
	if *doRender {
		if errs := check(root, gs, false); len(errs) > 0 {
			return fmt.Errorf("the graphs do not check out:\n  %s", strings.Join(errs, "\n  "))
		}
		var names []string
		if *only != "" {
			names = strings.Split(*only, ",")
		}
		boots, errs := plan(gs, names)
		if len(errs) > 0 {
			return fmt.Errorf("the states do not render:\n  %s", strings.Join(errs, "\n  "))
		}
		if len(boots) == 0 {
			return fmt.Errorf("no states to render (-only %q)", *only)
		}
		r := &renderer{root: root, out: *out, lock: *lock, log: os.Stderr}
		res, err := r.render(boots)
		if err != nil {
			return err
		}
		failed := 0
		per := map[string][2]int{}
		for _, x := range res {
			g := strings.SplitN(x.Out, string(filepath.Separator), 2)[0]
			c := per[g]
			if x.OK {
				c[0]++
			} else {
				c[1]++
				failed++
				fmt.Fprintf(stdout, "not reached: %s: %s\n", x.Out, x.Why)
			}
			per[g] = c
		}
		var keys []string
		for k := range per {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(stdout, "%s: %d rendered, %d not reached\n", k, per[k][0], per[k][1])
		}
		if failed > 0 && *checkOnly {
			return fmt.Errorf("%d of %d states not reached", failed, len(res))
		}
		*checkOnly = false
	}
	if *checkOnly {
		errs := check(root, gs, true)
		for _, g := range gs {
			for _, n := range g.Nodes {
				for _, st := range n.States {
					for _, size := range st.sizes() {
						o := renderOut(g, n, st, size)
						if _, err := os.Stat(filepath.Join(*out, "renders", o)); err != nil {
							errs = append(errs, "not rendered (bin/graph-view --render): "+o)
						}
					}
				}
			}
		}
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
	Href    string `json:"href"`
	Img     string `json:"img,omitempty"`
	Text    string `json:"text,omitempty"` // a doc's or decision's section, a code excerpt
	Variant string `json:"variant,omitempty"`
	Size    string `json:"size,omitempty"`
	Missing bool   `json:"missing,omitempty"` // a render not drawn yet
}

type viewNode struct {
	Node
	Sources   []viewCite     `json:"sources"`
	StuckCode []viewCite     `json:"stuckCode,omitempty"`
	Arts      []viewArtifact `json:"arts"`
	Thumb     string         `json:"thumb,omitempty"` // the typical laptop render
}

type viewGraph struct {
	*Graph
	VNodes  []viewNode `json:"vnodes"`
	VSeams  []viewSeam `json:"vseams,omitempty"`
	File    string     `json:"file"`
	Touched []Touch    `json:"touched,omitempty"`
	// what is behind each edge, by "from\x00to" (an area's: code.go)
	Behind map[string]string `json:"behind,omitempty"`
}

// viewSeam is a seam with its contract's code and its artifacts.
type viewSeam struct {
	Seam
	Ops  []viewCite     `json:"ops"`
	Arts []viewArtifact `json:"arts"`
}

// variantImplies is what a render of each variant means for the node.
var variantImplies = map[string]string{
	"typical":    "This is the screen today for the common case: a change to this state is judged against this picture, at both sizes.",
	"empty":      "With nothing in it the state must still say what it is and what to do next; a change must not leave it blank or broken.",
	"long-names": "Names that do not fit must clip or wrap without pushing the primary action or the thing in focus off the screen.",
	"many":       "With a dozen rows the one that needs the person must stay findable; a change must keep the list scannable, not longer per row.",
	"pending":    "The pending item is the thing in focus: it leads, itemized and open, its primary action on the right.",
	"done":       "A finished state must say it is done and show what came of it, not an empty pane.",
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
	// img is a picture's address from the page: relative when it is under out.
	img := func(abs string) string {
		if rel, err := filepath.Rel(out, abs); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
		return "file://" + abs
	}
	renderArts := func(g *Graph, n Node) []viewArtifact {
		var arts []viewArtifact
		for _, st := range n.States {
			for _, size := range st.sizes() {
				abs := filepath.Join(out, "renders", renderOut(g, n, st, size))
				how := "straight from the fixture's data, the selection applied on load"
				if len(st.Replay) > 0 {
					how = "from the selection and then a replay of " + fmt.Sprint(len(st.Replay)) + " steps (the fallback: no selection reaches it)"
				}
				va := viewArtifact{Artifact: Artifact{
					Type:      "render",
					Target:    abs,
					Title:     st.Variant + " · " + size,
					Relevance: "The real desk in this state on the " + st.Fixture + " fixture at " + size + ", drawn by bin/graph-view --render " + how + ".",
					Implies:   variantImplies[st.Variant],
				}, Href: "file://" + abs, Img: img(abs), Variant: st.Variant, Size: size}
				if _, err := os.Stat(abs); err != nil {
					va.Missing = true
				}
				arts = append(arts, va)
			}
		}
		return arts
	}
	// drawnIn: a structure node's renders, the typical laptop pictures of
	// the flow states it draws.
	drawnIn := map[string][]viewArtifact{}
	for _, g := range gs {
		if g.Kind != "flow" {
			continue
		}
		for _, n := range g.Nodes {
			for _, ra := range renderArts(g, n) {
				if ra.Variant != "typical" || ra.Size != defaultViewports[0] || ra.Missing {
					continue
				}
				for _, sv := range n.Serves {
					a := ra
					a.Variant, a.Size = "", "" // not its own state's: listed with the artifacts, not in the grid
					a.Title = g.Name + " · " + n.ID
					a.Relevance = "This node draws part of " + g.Name + "'s state \"" + n.Title + "\" (typical, laptop)."
					a.Implies = "A change to this node shows here: re-render the state and compare before and after."
					drawnIn[sv] = append(drawnIn[sv], a)
				}
			}
		}
	}
	viewArt := func(a Artifact) viewArtifact {
		va := viewArtifact{Artifact: a, Href: a.Target}
		p, anchor := a.split()
		switch {
		case a.Type == "issue":
			va.Href = ""
		case isURL(a.Target):
		default:
			abs := expand(p)
			if !outside(p) {
				abs = filepath.Join(root, p)
			}
			va.Href = "file://" + abs
			if anchor != "" {
				va.Href += "#" + anchor
			}
			switch {
			case strings.HasSuffix(p, ".png") && (a.Type == "render" || a.Type == "mockup" || a.Type == "trial"):
				va.Img = img(abs)
			case anchor != "" && strings.HasSuffix(p, ".md"):
				src := read(p)
				if outside(p) {
					b, _ := os.ReadFile(abs)
					src = string(b)
				}
				va.Text = clip(sections(src)[anchor], 6000)
			case anchor != "" && a.Type == "code":
				src := read(p)
				va.Text = excerpt(src, defLine(src, Cite{File: p, Symbol: anchor}), 30)
			case a.Type == "sequence" && !outside(p):
				va.Text = read(p) // mermaid's sequenceDiagram, drawn in the panel
			}
		}
		return va
	}
	backed, unbacked, _ := facts(root, gs)
	view := func(g *Graph) viewGraph {
		v := viewGraph{Graph: g, File: g.file, Behind: map[string]string{}}
		for _, f := range append(backed, unbacked...) {
			if f.Area == g.Name {
				to := f.To
				if f.Via != "" {
					to = f.Via
				}
				v.Behind[f.From+"\x00"+to] = f.Behind
			}
		}
		for _, sm := range g.Seams {
			vs := viewSeam{Seam: sm}
			for _, ct := range sm.Contract {
				vs.Ops = append(vs.Ops, cites([]Cite{ct.cite()})...)
			}
			for _, a := range sm.Artifacts {
				vs.Arts = append(vs.Arts, viewArt(a))
			}
			v.VSeams = append(v.VSeams, vs)
		}
		for _, n := range g.Nodes {
			vn := viewNode{Node: n, Sources: cites(n.Source), StuckCode: cites(n.StuckAt)}
			for _, a := range n.Artifacts {
				vn.Arts = append(vn.Arts, viewArt(a))
			}
			ras := renderArts(g, n)
			for _, ra := range ras {
				if ra.Variant == "typical" && ra.Size == defaultViewports[0] && !ra.Missing {
					vn.Thumb = ra.Img
				}
			}
			vn.Arts = append(vn.Arts, ras...)
			if g.structural() {
				vn.Arts = append(vn.Arts, drawnIn[n.ID]...)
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
		// each area graph's parent (the top that opens it), and, for each
		// flow's structure, where each node it serves lives
		Parents map[string]string            `json:"parents"`
		Homes   map[string]map[string]string `json:"homes"`
	}{Diff: d, Root: root, Parents: parents(gs), Homes: map[string]map[string]string{}}
	byName := map[string]*Graph{}
	for _, g := range gs {
		byName[g.Name] = g
	}
	for _, g := range gs {
		if g.Kind == "flow" && g.Structure != "" && data.Homes[g.Structure] == nil {
			data.Homes[g.Structure] = homes(g.Structure, byName)
		}
	}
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
