// Package statelint keeps package-level mutable state out of the code
// that serves a system: the relay, and the gateway's per-system packages
// (Carl, 2026-12-15: "We need a good way to prove and show that there is
// NO mixing, cross connecting, sharing ANYTHING between the two. It is
// preferable to make this a compile time error."). A process serves one
// system; state at package level is shared by everything in the process,
// so it is where two systems' data could meet (two in one process, a
// test, a future refactor). State belongs to a value one system owns.
//
// The rule, for the packages listed in checked.txt (their non-test files;
// what their tests do is not checked): a package-level var is a finding
// unless it is
//
//   - the blank identifier (var _ Iface = (*T)(nil)), or
//   - unexported, never written, and of no sync or sync/atomic type: set
//     once by its initializer (a sentinel error, a compiled regexp, an
//     encoding, a read-only table) or by //go:embed, and only read, or
//   - exported and a sentinel error (errors.New, fmt.Errorf), never
//     written. Any other exported var can be written from another package,
//     which this check cannot see.
//
// "Written" is, anywhere in the package's own files (tests included: a
// var a test swaps is a knob the code reads at run time; pass it in
// instead): the var assigned (=, op=, a range's =), incremented, a field,
// element or slice of it assigned, its address taken, or it given to
// delete, clear or copy's destination. A var named in a sync or atomic
// type (a mutex, a sync.Map, an atomic counter, a sync.Once guarding a
// lazy value) is state by its nature and always a finding.
//
// What it cannot see: a read-only-looking var mutated through a method
// with a pointer receiver or a function that writes through a slice or map
// it is passed. Review those; the canary test (docs/relay.md "Isolation")
// is the check that watches the data itself.
//
// A var with truly no other way is listed in allow.txt with why. The check
// is a test, so make test and CI run it, and make test-changed runs it
// whenever a Go file changed.
package statelint

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type finding struct {
	pkg, name, why string
	file           string
	line           int
}

func (f finding) key() string { return f.pkg + " " + f.name }

func TestNoPackageStateInSystemCode(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	pkgs := readLines(t, "checked.txt")
	if len(pkgs) == 0 {
		t.Fatal("checked.txt lists no package")
	}
	allow := map[string]bool{}
	for _, l := range readLines(t, "allow.txt") {
		f := strings.Fields(l)
		if len(f) != 2 {
			t.Fatalf("allow.txt: %q: want a package and a name, then # why", l)
		}
		allow[f[0]+" "+f[1]] = false
	}
	for _, p := range pkgs {
		found, err := scanPkg(filepath.Join(root, p), p)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			if _, ok := allow[f.key()]; ok {
				allow[f.key()] = true
				continue
			}
			t.Errorf("%s:%d: package-level %s: %s; keep it in a value one system owns (tools/statelint)", f.file, f.line, f.name, f.why)
		}
	}
	var stale []string
	for k, used := range allow {
		if !used {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	for _, k := range stale {
		t.Errorf("allow.txt: %q matches nothing now: remove it", k)
	}
}

// The checker's own cases: each kind of var, each kind of write, a local
// of the same name, and another file's write.
func TestScanFindsState(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a.go": `package x

import (
	"embed"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"sync/atomic"
)

type T struct{ f int }

func (*T) Error() string { return "" }

var _ error = (*T)(nil)

var (
	errOK     = errors.New("fine")
	ErrOK     = fmt.Errorf("fine")
	reOK      = regexp.MustCompile("x")
	tableOK   = map[string]int{"a": 1}
	shadowOK  = 1
	refOK     = &T{}
	ErrSwap   = errors.New("written below")
	Exported  = 3
	counter   int
	mu        sync.Mutex
	hits      atomic.Int64
	cache     = map[string]int{}
	ptr       = &T{}
	addr      = 1
	list      = []int{1}
	inc       = 0
	ranged    = 0
	other     = 0
	swapped   = 0
)

//go:embed a.go
var embedded embed.FS

func f() {
	shadowOK := 2
	shadowOK = 3
	_ = shadowOK
	_ = tableOK["a"] + reOK.NumSubexp() + refOK.f
	_ = errOK
	ErrSwap = nil
	counter = 1
	cache["k"] = 1
	ptr.f = 2
	p := &addr
	_ = p
	clear(list)
	inc++
	for ranged = range 3 {
	}
}
`,
		"b.go": `package x

func g() { other += 1 }
`,
		"b_test.go": `package x

func h() { swapped = 1 }
`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := scanPkg(dir, "x")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range got {
		names = append(names, f.name)
	}
	sort.Strings(names)
	want := []string{"ErrSwap", "Exported", "addr", "cache", "counter", "hits", "inc", "list", "mu", "other", "ptr", "ranged", "swapped"}
	if strings.Join(names, " ") != strings.Join(want, " ") {
		t.Fatalf("found %q\nwant  %q", names, want)
	}
}

type pkgVar struct {
	name, file string
	line       int
	exported   bool
	sentinel   bool // errors.New or fmt.Errorf
	syncTyped  bool
	obj        *ast.Object
}

// scanPkg reads the package in dir (its own files, not subdirectories).
func scanPkg(dir, pkg string) ([]finding, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, e.Name()), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	vars := map[string]*pkgVar{}
	objs := map[*ast.Object]*pkgVar{}
	for _, f := range files {
		name := fset.Position(f.Pos()).Filename
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		rel := filepath.ToSlash(filepath.Join(pkg, filepath.Base(name)))
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				continue
			}
			for _, s := range gd.Specs {
				vs := s.(*ast.ValueSpec)
				for i, id := range vs.Names {
					if id.Name == "_" {
						continue
					}
					v := &pkgVar{name: id.Name, file: rel, line: fset.Position(id.Pos()).Line, exported: id.IsExported(), obj: id.Obj}
					if i < len(vs.Values) {
						v.sentinel = isCall(vs.Values[i], "errors", "New") || isCall(vs.Values[i], "fmt", "Errorf")
						v.syncTyped = namesSync(vs.Values[i])
					}
					if vs.Type != nil && namesSync(vs.Type) {
						v.syncTyped = true
					}
					vars[id.Name] = v
					if id.Obj != nil {
						objs[id.Obj] = v
					}
				}
			}
		}
	}
	written := map[string]bool{}
	for _, f := range files {
		for _, n := range writes(f) {
			if n.Obj == nil {
				if _, ok := vars[n.Name]; ok {
					written[n.Name] = true
				}
			} else if v, ok := objs[n.Obj]; ok {
				written[v.name] = true
			}
		}
	}
	var out []finding
	for _, v := range vars {
		why := ""
		switch {
		case v.syncTyped:
			why = "a sync or atomic value is shared state"
		case written[v.name]:
			why = "it is written after it is made"
		case v.exported && !v.sentinel:
			why = "an exported var other than a sentinel error can be written from any package"
		}
		if why != "" {
			out = append(out, finding{pkg: pkg, name: v.name, why: why, file: v.file, line: v.line})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].file+out[i].name < out[j].file+out[j].name })
	return out, nil
}

func isCall(e ast.Expr, pkg, fn string) bool {
	c, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	s, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	x, ok := s.X.(*ast.Ident)
	return ok && x.Name == pkg && s.Sel.Name == fn
}

// namesSync reports whether e mentions sync.X or atomic.X.
func namesSync(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if s, ok := n.(*ast.SelectorExpr); ok {
			if x, ok := s.X.(*ast.Ident); ok && (x.Name == "sync" || x.Name == "atomic") {
				found = true
			}
		}
		return !found
	})
	return found
}

// base is the variable an expression writes into: x for x, x.f, x[i],
// x[i:j], *x, (x).
func base(e ast.Expr) *ast.Ident {
	for {
		switch v := e.(type) {
		case *ast.Ident:
			return v
		case *ast.ParenExpr:
			e = v.X
		case *ast.SelectorExpr:
			e = v.X
		case *ast.IndexExpr:
			e = v.X
		case *ast.IndexListExpr:
			e = v.X
		case *ast.SliceExpr:
			e = v.X
		case *ast.StarExpr:
			e = v.X
		default:
			return nil
		}
	}
}

// writes is every identifier a file writes into (by the rule above).
func writes(f *ast.File) []*ast.Ident {
	var out []*ast.Ident
	add := func(e ast.Expr) {
		if id := base(e); id != nil {
			out = append(out, id)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.AssignStmt:
			if v.Tok != token.DEFINE {
				for _, l := range v.Lhs {
					add(l)
				}
			}
		case *ast.IncDecStmt:
			add(v.X)
		case *ast.UnaryExpr:
			if v.Op == token.AND {
				add(v.X)
			}
		case *ast.RangeStmt:
			if v.Tok == token.ASSIGN {
				if v.Key != nil {
					add(v.Key)
				}
				if v.Value != nil {
					add(v.Value)
				}
			}
		case *ast.CallExpr:
			if id, ok := v.Fun.(*ast.Ident); ok && id.Obj == nil && len(v.Args) > 0 && (id.Name == "delete" || id.Name == "clear" || id.Name == "copy") {
				add(v.Args[0])
			}
		}
		return true
	})
	return out
}

func readLines(t *testing.T, name string) []string {
	t.Helper()
	fh, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	var out []string
	sc := bufio.NewScanner(fh)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if i := strings.Index(l, "#"); i >= 0 {
			l = strings.TrimSpace(l[:i])
		}
		if l != "" {
			out = append(out, l)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
