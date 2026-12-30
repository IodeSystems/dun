package main

// The structure inside an area, generated from the code (guidelines/
// design-review.md "Scale: fractal areas with responsibility seams":
// "Inside an area, structure is generated from the code (imports and
// calls), and people add only the responsibilities and annotations"). The
// facts are read from the nodes' cited files, with no build: a TypeScript
// file's relative imports, a Go file's imports (go/parser, imports only),
// a name used in the file or package that defines it, and a gateway route
// a desk file names. An edge drawn with none of them behind it is a claim,
// and the test fails on it; an import between two nodes that no edge draws
// is reported.

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// code reads the facts from the repo at root, a file at a time.
type code struct {
	root   string
	module string
	src    map[string]string
	imp    map[string][]string // repo file → the repo files (TS) or dirs (Go) it imports
	named  map[string][]tsImport
	routes map[string][]string // a gateway handler's name → the routes it serves
	used   map[[2]string]bool  // (file, name) → uses(the file's source, name)
	routed map[[2]string]bool  // (file, route) → namesRoute(the file's source, route)
}

func newCode(root string) *code {
	c := &code{root: root, src: map[string]string{}, imp: map[string][]string{}, named: map[string][]tsImport{},
		used: map[[2]string]bool{}, routed: map[[2]string]bool{}}
	if b, err := os.ReadFile(filepath.Join(root, "go.mod")); err == nil {
		if m := regexp.MustCompile(`(?m)^module\s+(\S+)`).FindSubmatch(b); m != nil {
			c.module = string(m[1])
		}
	}
	return c
}

func (c *code) read(p string) string {
	if s, ok := c.src[p]; ok {
		return s
	}
	b, _ := os.ReadFile(filepath.Join(c.root, p))
	c.src[p] = string(b)
	return c.src[p]
}

var (
	tsImportRe = regexp.MustCompile(`(?m)(?:^\s*(?:import|export)\b[^"'\n;]*?(?:from\s*)?|\bimport\s*\(\s*)["'](\.{1,2}/[^"']+)["']`)
	// an import's clause: import [type] X, { a, b as c } | * as ns from "…"
	tsClauseRe = regexp.MustCompile(`(?s)\b(?:import|export)\s+(?:type\s+)?([^;]*?)\s+from\s*["'](\.{1,2}/[^"']+)["']`)
	tsNsRe     = regexp.MustCompile(`\*\s+as\s+(\w+)`)
	tsLazyRe   = regexp.MustCompile(`\bimport\(\s*["'](\.{1,2}/[^"']+)["']\s*\)`)
)

// tsImport is one import of a TypeScript file: the repo file it reads, the
// names it takes by name, and the namespace it takes all of them as.
type tsImport struct {
	file  string
	names map[string]bool
	ns    string
}

// resolve is a relative import of file's, as the bundler finds it.
func (c *code) resolve(file, spec string) string {
	base := path.Join(path.Dir(file), spec)
	for _, cand := range []string{base, base + ".ts", base + ".tsx", base + "/index.ts", base + "/index.tsx"} {
		if st, err := os.Stat(filepath.Join(c.root, cand)); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

// tsImports are a TypeScript file's imports with the names each takes.
func (c *code) tsImports(file string) []tsImport {
	if out, ok := c.named[file]; ok {
		return out
	}
	var out []tsImport
	for _, m := range tsClauseRe.FindAllStringSubmatch(c.read(file), -1) {
		to := c.resolve(file, m[2])
		if to == "" {
			continue
		}
		ti := tsImport{file: to, names: map[string]bool{}}
		cl := m[1]
		if ns := tsNsRe.FindStringSubmatch(cl); ns != nil {
			ti.ns = ns[1]
		}
		if i, j := strings.Index(cl, "{"), strings.LastIndex(cl, "}"); i >= 0 && j > i {
			for _, part := range strings.Split(cl[i+1:j], ",") {
				f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(part), "type "))
				if len(f) > 0 {
					ti.names[f[0]] = true
				}
			}
		}
		out = append(out, ti)
	}
	for _, m := range tsLazyRe.FindAllStringSubmatch(c.read(file), -1) { // lazy(() => import("./x")): its default
		if to := c.resolve(file, m[1]); to != "" {
			out = append(out, tsImport{file: to, names: map[string]bool{"*": true}})
		}
	}
	c.named[file] = out
	return out
}

// imports are the repo files a TypeScript file imports (relative imports,
// resolved as the bundler does), or the repo dirs a Go file imports.
func (c *code) imports(file string) []string {
	if out, ok := c.imp[file]; ok {
		return out
	}
	var out []string
	switch {
	case strings.HasSuffix(file, ".ts") || strings.HasSuffix(file, ".tsx"):
		for _, m := range tsImportRe.FindAllStringSubmatch(c.read(file), -1) {
			if to := c.resolve(file, m[1]); to != "" {
				out = append(out, to)
			}
		}
	case strings.HasSuffix(file, ".go"):
		f, err := parser.ParseFile(token.NewFileSet(), file, c.read(file), parser.ImportsOnly)
		if err == nil {
			for _, is := range f.Imports {
				p, _ := strconv.Unquote(is.Path.Value)
				if c.module != "" && strings.HasPrefix(p, c.module+"/") {
					out = append(out, strings.TrimPrefix(p, c.module+"/"))
				}
			}
		}
	}
	c.imp[file] = out
	return out
}

var (
	hostRouteRe = regexp.MustCompile(`hostRoute\("(/[^"]*)",\s*s\.(\w+)`)
	pathCaseRe  = regexp.MustCompile(`r\.URL\.Path == "(/[^"]*)":\s*\n\s*s\.(\w+)\(`)
)

// routesOf are the routes the gateway serves with handler sym
// (internal/acpgw: s.hostRoute and the host mux's cases).
func (c *code) routesOf(sym string) []string {
	if c.routes == nil {
		c.routes = map[string][]string{}
		paths, _ := filepath.Glob(filepath.Join(c.root, "internal/acpgw/*.go"))
		for _, p := range paths {
			if strings.HasSuffix(p, "_test.go") {
				continue
			}
			rel, _ := filepath.Rel(c.root, p)
			src := c.read(rel)
			for _, re := range []*regexp.Regexp{hostRouteRe, pathCaseRe} {
				for _, m := range re.FindAllStringSubmatch(src, -1) {
					c.routes[m[2]] = append(c.routes[m[2]], m[1])
				}
			}
		}
	}
	return c.routes[sym]
}

// names a route in a desk file: "plans", `sessions?…`, "/pinned", `a/${…}`.
func namesRoute(src, route string) bool {
	r := strings.Trim(route, "/")
	if r == "" || !strings.Contains(src, r) {
		return false
	}
	re := regexp.MustCompile("[\"'`]/?" + regexp.QuoteMeta(r) + "(?:[\"'`?/]|\\$\\{)")
	return re.MatchString(src)
}

// usesIn is uses on file's source, each (file, name) worked out once:
// facts asks it for every pair of nodes, the same pairs again and again
// (tools/graphview took 55 s of CPU in regexp before, 2026-12-30).
func (c *code) usesIn(file, sym string) bool {
	k := [2]string{file, sym}
	if v, ok := c.used[k]; ok {
		return v
	}
	v := uses(c.read(file), sym)
	c.used[k] = v
	return v
}

// namesRouteIn is namesRoute on file's source, each (file, route) once.
func (c *code) namesRouteIn(file, route string) bool {
	k := [2]string{file, route}
	if v, ok := c.routed[k]; ok {
		return v
	}
	v := namesRoute(c.read(file), route)
	c.routed[k] = v
	return v
}

// symbols are a node's cited names.
func symbols(n *Node) []string {
	var out []string
	for _, s := range n.Source {
		if s.Symbol != "" {
			out = append(out, s.Symbol)
		}
	}
	return out
}

// cites is whether n cites file f.
func cites(n *Node, f string) bool {
	for _, s := range n.Source {
		if s.File == f {
			return true
		}
	}
	return false
}

func isTS(f string) bool { return strings.HasSuffix(f, ".ts") || strings.HasSuffix(f, ".tsx") }

// uses is whether src names sym anywhere but where it is defined.
func uses(src, sym string) bool {
	if !strings.Contains(src, sym) { // the regexps below need it: most files lack it
		return false
	}
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(sym) + `\b`)
	def := defRe(sym)
	for _, l := range strings.Split(src, "\n") {
		if strings.Contains(l, sym) && re.MatchString(l) && !def.MatchString(l) && !strings.HasPrefix(strings.TrimSpace(l), "//") && !strings.HasPrefix(strings.TrimSpace(l), "*") {
			return true
		}
	}
	return false
}

// behind is what in the code stands behind an edge from a to b: an import,
// a name used in its file or package, a route named; "" when nothing does.
func (c *code) behind(a, b *Node) string {
	for _, sa := range a.Source {
		fa := sa.File
		for _, sb := range b.Source {
			fb := sb.File
			switch {
			case isTS(fa) && isTS(fb):
				if fa == fb {
					for _, sym := range symbols(b) {
						if c.usesIn(fa, sym) {
							return "same file: " + path.Base(fa) + " uses " + sym
						}
					}
					continue
				}
				for _, ti := range c.tsImports(fa) {
					if ti.file != fb {
						continue
					}
					for _, sym := range symbols(b) {
						if ti.names[sym] || ti.names["*"] || ti.ns != "" && c.usesIn(fa, ti.ns+"."+sym) {
							return "import: " + path.Base(fa) + " imports " + sym + " from " + path.Base(fb)
						}
					}
				}
			case strings.HasSuffix(fa, ".go") && strings.HasSuffix(fb, ".go"):
				if path.Dir(fa) == path.Dir(fb) {
					for _, sym := range symbols(b) {
						if c.usesIn(fa, sym) {
							return "same package: " + path.Base(fa) + " calls " + sym
						}
					}
					continue
				}
				for _, d := range c.imports(fa) {
					if d != path.Dir(fb) {
						continue
					}
					for _, sym := range symbols(b) {
						if c.usesIn(fa, "."+sym) || strings.Contains(c.read(fa), "."+sym) {
							return "import: " + path.Base(fa) + " imports " + d + " and calls " + sym
						}
					}
				}
			case fa == fb: // a page's script, say: a function the other calls
				for _, sym := range symbols(b) {
					if c.usesIn(fa, sym) {
						return "same file: " + path.Base(fa) + " uses " + sym
					}
				}
			case isTS(fa) && strings.HasSuffix(fb, ".go"):
				for _, sym := range symbols(b) {
					for _, r := range c.routesOf(sym) {
						if c.namesRouteIn(fa, r) {
							return "route: " + path.Base(fa) + " names " + r + " (" + sym + ")"
						}
						for _, ti := range c.tsImports(fa) { // a call into the file that names it
							if len(ti.names) > 0 && c.namesRouteIn(ti.file, r) {
								return "route: " + path.Base(fa) + " calls into " + path.Base(ti.file) + ", which names " + r + " (" + sym + ")"
							}
						}
					}
				}
			}
		}
	}
	return ""
}

// Fact is one edge of an area, drawn or generated, and what is behind it.
type Fact struct {
	Area   string `json:"area"`
	From   string `json:"from"`
	To     string `json:"to"`            // the node reached, in this area or across a seam
	Via    string `json:"via,omitempty"` // the area node it crosses into
	Kind   string `json:"kind,omitempty"`
	Behind string `json:"behind,omitempty"`
}

func (f Fact) String() string {
	to := f.To
	if f.Via != "" {
		to = f.Via + "/" + f.To
	}
	if f.Behind == "" {
		return fmt.Sprintf("%s: %s %s %s", f.Area, f.From, f.Kind, to)
	}
	return fmt.Sprintf("%s: %s → %s (%s)", f.Area, f.From, to, f.Behind)
}

// facts are, for each area graph (and structure graph), its drawn edges
// with what is behind each (unbacked: none is), and the imports between
// its nodes, or from its nodes into a node of a neighbouring area, that no
// edge draws (undrawn).
func facts(root string, gs []*Graph) (backed, unbacked, undrawn []Fact) {
	c := newCode(root)
	byName := map[string]*Graph{}
	for _, g := range gs {
		byName[g.Name] = g
	}
	for _, g := range gs {
		if !g.structural() || g.top() {
			continue
		}
		// what each end is: a node here, or one in the area an area node opens
		target := func(e Edge) (*Node, string) {
			n := g.node(e.To)
			if n == nil || n.Kind != "area" {
				return n, ""
			}
			if a := byName[n.Area]; a != nil {
				return a.node(e.At), n.ID
			}
			return nil, n.ID
		}
		drawn := map[string]bool{}
		for _, e := range g.Edges {
			a := g.node(e.From)
			b, via := target(e)
			if a == nil || b == nil || a.Kind == "area" || e.Kind == "seam" || e.Status == "added" {
				continue
			}
			drawn[a.ID+"\x00"+b.ID] = true
			f := Fact{Area: g.Name, From: a.ID, To: b.ID, Via: via, Kind: e.Kind, Behind: c.behind(a, b)}
			if f.Behind == "" && len(e.Wire) > 0 && cites(a, e.Wire[0].File) {
				var w []string
				for _, ct := range e.Wire {
					w = append(w, path.Base(ct.File)+" "+strings.TrimSpace(ct.Text+ct.Symbol))
				}
				f.Behind = "wire: " + strings.Join(w, " → ")
			}
			if f.Behind == "" {
				unbacked = append(unbacked, f)
			} else {
				backed = append(backed, f)
			}
		}
		// the nodes an edge from here could reach: its own, and those of
		// the areas its area nodes open
		type reach struct {
			n   *Node
			via string
		}
		var cands []reach
		for i := range g.Nodes {
			n := &g.Nodes[i]
			if n.Kind != "area" {
				cands = append(cands, reach{n, ""})
			} else if a := byName[n.Area]; a != nil {
				for j := range a.Nodes {
					if a.Nodes[j].Kind != "area" {
						cands = append(cands, reach{&a.Nodes[j], n.ID})
					}
				}
			}
		}
		for i := range g.Nodes {
			a := &g.Nodes[i]
			if a.Kind == "area" {
				continue
			}
			for _, r := range cands {
				if r.n.ID == a.ID || drawn[a.ID+"\x00"+r.n.ID] {
					continue
				}
				if how := c.behind(a, r.n); strings.HasPrefix(how, "import: ") {
					undrawn = append(undrawn, Fact{Area: g.Name, From: a.ID, To: r.n.ID, Via: r.via, Behind: how})
				}
			}
		}
	}
	sort.SliceStable(undrawn, func(i, j int) bool { return undrawn[i].String() < undrawn[j].String() })
	return backed, unbacked, undrawn
}

// seamFacts checks each area's seams against the code: every contract
// entry is used by a file of the area's own nodes (its symbol called, or a
// text entry's op named as a string or read as a YAML key), or is the wire
// one of its edges cites; and every edge from the area into a neighbour reaches
// a node one of the seam's contract entries is in.
func seamFacts(root string, gs []*Graph) []string {
	c := newCode(root)
	byName := map[string]*Graph{}
	for _, g := range gs {
		byName[g.Name] = g
	}
	var errs []string
	for _, g := range gs {
		if g.Kind != "area" || g.top() {
			continue
		}
		var files []string
		for _, n := range g.Nodes {
			for _, s := range n.Source {
				files = append(files, s.File)
			}
		}
		for _, e := range g.Edges {
			for _, w := range e.Wire {
				files = append(files, w.File)
			}
		}
		for _, sm := range g.Seams {
			for _, ct := range sm.Contract {
				used := false
				for _, f := range files {
					src := c.read(f)
					if f == ct.File || ct.Symbol != "" && c.usesIn(f, ct.Symbol) ||
						ct.Text != "" && (strings.Contains(src, strconv.Quote(ct.Op)) || strings.Contains(src, `yaml:"`+ct.Op)) {
						used = true
						break
					}
				}
				if !used {
					errs = append(errs, fmt.Sprintf("%s: seam to %s: no file of the area's uses %s (%s)", g.Name, sm.To, ct.Op, ct.File))
				}
			}
		}
		for _, e := range g.Edges {
			to := g.node(e.To)
			if to == nil || to.Kind != "area" || e.Kind == "seam" {
				continue
			}
			sm, a := g.seam(to.Area), byName[to.Area]
			if sm == nil || a == nil || a.node(e.At) == nil {
				continue // the schema check says so
			}
			at := a.node(e.At)
			ok := false
			for _, ct := range sm.Contract {
				ok = ok || cites(at, ct.File)
			}
			if !ok {
				errs = append(errs, fmt.Sprintf("%s: %s → %s/%s crosses the seam by nothing in its contract", g.Name, e.From, to.Area, e.At))
			}
		}
	}
	return errs
}
