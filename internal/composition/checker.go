package composition

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Source is one parsed Go file of the module. Dir is the file's directory
// as a slash path relative to the module root ("" for the root package);
// Test says whether the file is a _test.go.
type Source struct {
	Dir  string
	Pkg  string
	Test bool
	File *ast.File
}

// ModuleSources parses every Go file of the module rooted at root: all
// directories under it, skipping dot-directories, vendor, node_modules
// and testdata (the go tool ignores those) and directories holding their
// own go.mod (nested modules are separate modules). Parse errors are
// returned.
func ModuleSources(root string) ([]Source, error) {
	var sources []Source
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == "vendor" || name == "node_modules" || name == "testdata" ||
				strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			if p != root {
				if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
					return filepath.SkipDir // nested module
				}
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(p))
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(rel)
		if dir == "." {
			dir = ""
		}
		sources = append(sources, Source{
			Dir:  dir,
			Pkg:  f.Name.Name,
			Test: strings.HasSuffix(p, "_test.go"),
			File: f,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return sources, nil
}

// canonical names a package-level declaration by its package's full
// import path and its name.
type canonical struct {
	pkg  string
	name string
}

func (c canonical) String() string { return c.pkg + "." + c.name }

// PairKey is the ratchet key of a cross-package pair: the interface's
// canonical name, then the implementing type's.
func PairKey(iface, impl canonical) string {
	return iface.String() + " -> " + impl.String()
}

// Violation is one pair the rule is not satisfied for. Kind is
// "unasserted" (no compile-time assertion) or "untested" (asserted, but
// no _test.go in the implementing package references the production
// type).
type Violation struct {
	Kind    string
	Key     string
	Message string
}

func (v Violation) String() string { return v.Kind + ": " + v.Message }

type typeInfo struct {
	canon  canonical
	file   string // declaring file, for the violation message
	own    map[string]string
	embeds []embedRef
	set    map[string]string
}

type ifaceInfo struct {
	canon  canonical
	file   string
	own    map[string]string
	embeds []embedRef
	set    map[string]string
	cross  bool // exported name and every method exported: implementable from a peer package
}

type embedRef struct {
	pkg  string // full import path; "" means same package as the embedder
	name string
}

type pair struct {
	iface *ifaceInfo
	impl  *typeInfo
}

// Model is the structural picture of a set of sources.
type Model struct {
	module  string
	types   []*typeInfo
	ifaces  []*ifaceInfo
	byKey   map[string]*typeInfo  // pkgPath|name -> concrete type
	iByKey  map[string]*ifaceInfo // pkgPath|name -> interface
	pairs   []pair
	assert  map[string]bool       // PairKey carrying var _ Peer.Iface = (*Type)(nil)
	tested  map[string]bool       // pkgPath|name mentioned in that package's _test.go
	imports map[*ast.File]map[string]string
}

func dirKey(pkg, name string) string { return pkg + "|" + name }

var builtins = map[string]bool{
	"bool": true, "string": true, "int": true, "int8": true, "int16": true,
	"int32": true, "int64": true, "uint": true, "uint8": true, "uint16": true,
	"uint32": true, "uint64": true, "uintptr": true, "byte": true, "rune": true,
	"float32": true, "float64": true, "complex64": true, "complex128": true,
	"error": true, "any": true,
}

func exported(name string) bool { return name != "" && name[0] >= 'A' && name[0] <= 'Z' }

// Build assembles the model from parsed sources; module is the module
// path used to resolve package-relative directories to import paths.
func Build(module string, sources []Source) *Model {
	m := &Model{
		module:  module,
		byKey:   map[string]*typeInfo{},
		iByKey:  map[string]*ifaceInfo{},
		assert:  map[string]bool{},
		tested:  map[string]bool{},
		imports: map[*ast.File]map[string]string{},
	}
	type pendingMethod struct {
		dir  string
		recv string
		name string
		ft   *ast.FuncType
		file *ast.File
	}
	var methods []pendingMethod

	// Pass 1: enumerate declarations, record method declarations and
	// test-file identifiers.
	for _, src := range sources {
		m.imports[src.File] = fileImports(src.File)
		if src.Test {
			ast.Inspect(src.File, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					m.tested[dirKey(m.pkgPath(src.Dir), id.Name)] = true
				}
				return true
			})
		}
		for _, decl := range src.File.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				if d.Tok != token.TYPE {
					continue
				}
				for _, spec := range d.Specs {
					ts, ok := spec.(*ast.TypeSpec)
					if !ok || ts.TypeParams != nil {
						continue // generics are not matched
					}
					if src.Test {
						continue
					}
					if _, ok := ts.Type.(*ast.InterfaceType); ok {
						ii := &ifaceInfo{
							canon: canonical{pkg: m.pkgPath(src.Dir), name: ts.Name.Name},
							file:  src.File.Name.Name,
							own:   map[string]string{},
						}
						m.ifaces = append(m.ifaces, ii)
						m.iByKey[dirKey(ii.canon.pkg, ii.canon.name)] = ii
						continue
					}
					ti := &typeInfo{
						canon: canonical{pkg: m.pkgPath(src.Dir), name: ts.Name.Name},
						file:  src.File.Name.Name,
						own:   map[string]string{},
					}
					m.types = append(m.types, ti)
					m.byKey[dirKey(ti.canon.pkg, ti.canon.name)] = ti
				}
			case *ast.FuncDecl:
				if d.Recv == nil || len(d.Recv.List) != 1 {
					continue
				}
				recv := recvTypeName(d.Recv.List[0].Type)
				if recv == "" {
					continue
				}
				if d.Type.TypeParams == nil {
					methods = append(methods, pendingMethod{
						dir: src.Dir, recv: recv, name: d.Name.Name,
						ft: d.Type, file: src.File,
					})
				}
			}
		}
	}

	// Pass 2: canonicalize signatures now that every declaration is known.
	for _, pm := range methods {
		ti := m.byKey[dirKey(m.pkgPath(pm.dir), pm.recv)]
		if ti == nil {
			continue
		}
		ti.own[pm.name] = m.canonFunc(pm.ft, m.imports[pm.file], pm.dir)
	}
	for _, src := range sources {
		if src.Test {
			continue
		}
		imports := m.imports[src.File]
		for _, decl := range src.File.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok || ts.TypeParams != nil {
					continue
				}
				it, ok := ts.Type.(*ast.InterfaceType)
				if !ok {
					if ti := m.byKey[dirKey(m.pkgPath(src.Dir), ts.Name.Name)]; ti != nil {
						if st, ok := ts.Type.(*ast.StructType); ok {
							for _, f := range st.Fields.List {
								if len(f.Names) == 0 { // embedded field
									ti.embeds = append(ti.embeds, resolveEmbed(f.Type, imports)...)
								}
							}
						} else {
							ti.embeds = append(ti.embeds, resolveEmbed(ts.Type, imports)...)
						}
					}
					continue
				}
				if ii, ok := m.iByKey[dirKey(m.pkgPath(src.Dir), ts.Name.Name)]; ok {
					for _, f := range it.Methods.List {
						if len(f.Names) == 0 {
							ii.embeds = append(ii.embeds, resolveEmbed(f.Type, imports)...)
							continue
						}
						ft, ok := f.Type.(*ast.FuncType)
						if !ok || ft.TypeParams != nil {
							continue
						}
						ii.own[f.Names[0].Name] = m.canonFunc(ft, imports, src.Dir)
					}
				}
			}
		}
	}

	// Pass 3: method sets, cross flags, pairs, assertions.
	for _, t := range m.types {
		t.set = m.methodSet(t)
	}
	for _, i := range m.ifaces {
		i.set = m.methodSetIface(i)
		i.cross = len(i.set) > 0 && exported(i.canon.name)
		for mn := range i.set {
			if !exported(mn) {
				i.cross = false
				break
			}
		}
	}
	m.pairs = m.findPairs()
	for _, src := range sources {
		m.scanAssertions(src)
	}
	sort.Slice(m.types, func(a, b int) bool {
		if m.types[a].canon.pkg != m.types[b].canon.pkg {
			return m.types[a].canon.pkg < m.types[b].canon.pkg
		}
		return m.types[a].canon.name < m.types[b].canon.name
	})
	sort.Slice(m.ifaces, func(a, b int) bool {
		if m.ifaces[a].canon.pkg != m.ifaces[b].canon.pkg {
			return m.ifaces[a].canon.pkg < m.ifaces[b].canon.pkg
		}
		return m.ifaces[a].canon.name < m.ifaces[b].canon.name
	})
	sort.Slice(m.pairs, func(a, b int) bool {
		return PairKey(m.pairs[a].iface.canon, m.pairs[a].impl.canon) <
			PairKey(m.pairs[b].iface.canon, m.pairs[b].impl.canon)
	})
	return m
}

func (m *Model) pkgPath(dir string) string {
	if dir == "" {
		return m.module
	}
	return m.module + "/" + dir
}

func (m *Model) dirOf(pkg string) (string, bool) {
	if pkg == m.module {
		return "", true
	}
	if strings.HasPrefix(pkg, m.module+"/") {
		return strings.TrimPrefix(pkg, m.module+"/"), true
	}
	return "", false
}

func fileImports(f *ast.File) map[string]string {
	out := map[string]string{}
	for _, im := range f.Imports {
		p := strings.Trim(im.Path.Value, `"`)
		name := ""
		if im.Name != nil {
			name = im.Name.Name
		} else {
			name = p[strings.LastIndex(p, "/")+1:]
		}
		if name == "_" || name == "." {
			continue
		}
		out[name] = p
	}
	return out
}

func recvTypeName(e ast.Expr) string {
	if st, ok := e.(*ast.StarExpr); ok {
		e = st.X
	}
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// resolveEmbed turns an embedded field expression into package
// references. A bare ident embeds the same package; a selector resolves
// through the file's imports. Unresolvable names are dropped: a missed
// promotion is invisible to the ratchet, never a false failure.
func resolveEmbed(e ast.Expr, imports map[string]string) []embedRef {
	if st, ok := e.(*ast.StarExpr); ok {
		e = st.X
	}
	switch v := e.(type) {
	case *ast.Ident:
		return []embedRef{{name: v.Name}}
	case *ast.SelectorExpr:
		id, ok := v.X.(*ast.Ident)
		if !ok {
			return nil
		}
		p, ok := imports[id.Name]
		if !ok {
			return nil
		}
		return []embedRef{{pkg: p, name: v.Sel.Name}}
	}
	return nil
}

// methodSet is the full method set of a concrete type: own methods plus
// those promoted through embedded same-package and module-internal
// packages, memoized and cycle-safe.
func (m *Model) methodSet(t *typeInfo) map[string]string {
	out := map[string]string{}
	visited := map[string]bool{}
	var walk func(pkg, name string)
	walk = func(pkg, name string) {
		k := dirKey(pkg, name)
		if visited[k] {
			return
		}
		visited[k] = true
		ti, ok := m.byKey[k]
		if !ok {
			return
		}
		for mn, sig := range ti.own {
			out[mn] = sig
		}
		for _, e := range ti.embeds {
			if e.pkg == "" {
				walk(pkg, e.name)
			} else {
				walk(e.pkg, e.name)
			}
		}
	}
	walk(t.canon.pkg, t.canon.name)
	return out
}

func (m *Model) methodSetIface(i *ifaceInfo) map[string]string {
	out := map[string]string{}
	visited := map[string]bool{}
	var walk func(pkg, name string)
	walk = func(pkg, name string) {
		k := dirKey(pkg, name)
		if visited[k] {
			return
		}
		visited[k] = true
		ii, ok := m.iByKey[k]
		if !ok {
			return
		}
		for mn, sig := range ii.own {
			out[mn] = sig
		}
		for _, e := range ii.embeds {
			if e.pkg == "" {
				walk(pkg, e.name)
			} else {
				walk(e.pkg, e.name)
			}
		}
	}
	walk(i.canon.pkg, i.canon.name)
	return out
}

// findPairs records every concrete type in one package whose method set
// satisfies an interface declared in a peer package.
func (m *Model) findPairs() []pair {
	var out []pair
	for _, t := range m.types {
		if len(t.set) == 0 {
			continue
		}
		for _, i := range m.ifaces {
			if !i.cross || i.canon.pkg == t.canon.pkg {
				continue
			}
			match := true
			for mn, sig := range i.set {
				if t.set[mn] != sig {
					match = false
					break
				}
			}
			if match {
				out = append(out, pair{iface: i, impl: t})
			}
		}
	}
	return out
}

// scanAssertions records `var _ Peer.Iface = (*Type)(nil)` declarations
// (a plain `Type(nil)` or `pkg.Type(nil)` counts too).
func (m *Model) scanAssertions(src Source) {
	imports := m.imports[src.File]
	ast.Inspect(src.File, func(n ast.Node) bool {
		gd, ok := n.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			return true
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok || len(vs.Names) != 1 || vs.Names[0].Name != "_" || len(vs.Values) != 1 {
				continue
			}
			sel, ok := vs.Type.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok {
				continue
			}
			p, ok := imports[id.Name]
			if !ok {
				continue
			}
			iDir, ok := m.dirOf(p)
			if !ok {
				continue
			}
			iface, ok := m.iByKey[dirKey(m.pkgPath(iDir), sel.Sel.Name)]
			if !ok {
				continue
			}
			// `var _ peer.Iface = (*T)(nil)` is a conversion: the type is
			// in the call's Fun, not its Args (Args[0] is the nil literal).
			arg := vs.Values[0]
			if call, ok := arg.(*ast.CallExpr); ok && len(call.Args) == 1 {
				arg = call.Fun
			}
			if paren, ok := arg.(*ast.ParenExpr); ok {
				arg = paren.X
			}
			if star, ok := arg.(*ast.StarExpr); ok {
				arg = star.X
			}
			var implPkg, implName string
			switch a := arg.(type) {
			case *ast.Ident:
				implPkg, implName = m.pkgPath(src.Dir), a.Name
			case *ast.SelectorExpr:
				sid, ok := a.X.(*ast.Ident)
				if !ok {
					continue
				}
				ip, ok := imports[sid.Name]
				if !ok {
					continue
				}
				implPkg, implName = ip, a.Sel.Name
			default:
				continue
			}
			ti := m.byKey[dirKey(implPkg, implName)]
			if ti == nil {
				continue
			}
			m.assert[PairKey(iface.canon, ti.canon)] = true
		}
		return true
	})
}

// Check reports the pairs that fail the rule after subtracting the
// pairs the baseline waives. A pair fails when it carries no
// compile-time assertion, or when it carries one but nothing in the
// implementing type's own package references the production type from a
// _test.go — a test that substitutes a fake for the cross-boundary peer
// does not attest the path, however green every package's suite is.
func Check(m *Model, baseline map[string]bool) []Violation {
	var out []Violation
	for _, p := range m.pairs {
		key := PairKey(p.iface.canon, p.impl.canon)
		if baseline[key] {
			continue
		}
		ifaceDir, _ := m.dirOf(p.iface.canon.pkg)
		implDir, _ := m.dirOf(p.impl.canon.pkg)
		ifaceDesc := fmt.Sprintf("%s (%s)", p.iface.canon, path.Join(ifaceDir, p.iface.file))
		implDesc := fmt.Sprintf("%s (%s)", p.impl.canon, path.Join(implDir, p.impl.file))
		if !m.assert[key] {
			out = append(out, Violation{
				Kind: "unasserted",
				Key:  key,
				Message: fmt.Sprintf(
					"%s is implemented by %s with no compile-time assertion; add `var _ peer.%s = (*%s)(nil)` in the implementing package, and a test in %s's _test.go that drives the real type, not a fake",
					ifaceDesc, implDesc, p.iface.canon.name, p.impl.canon.name, implDir),
			})
			continue
		}
		if !m.tested[dirKey(p.impl.canon.pkg, p.impl.canon.name)] {
			out = append(out, Violation{
				Kind: "untested",
				Key:  key,
				Message: fmt.Sprintf(
					"%s is asserted against %s, but no _test.go in %s references %s; a test that substitutes a fake for the peer does not attest the path — add one that drives the real type",
					ifaceDesc, implDesc, implDir, p.impl.canon.name),
			})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Key < out[b].Key })
	return out
}

// PairKeys returns the ratchet key of every detected cross-package
// pair, in sorted order.
func (m *Model) PairKeys() []string {
	out := make([]string, 0, len(m.pairs))
	for _, p := range m.pairs {
		out = append(out, PairKey(p.iface.canon, p.impl.canon))
	}
	return out
}

// ReadBaseline reads ratchet keys from text: one PairKey per line, # for
// comments, blank lines ignored.
func ReadBaseline(text string) (map[string]bool, error) {
	out := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out[line] = true
	}
	return out, sc.Err()
}

func (m *Model) canonFunc(ft *ast.FuncType, imports map[string]string, selfDir string) string {
	var params []string
	if ft.Params != nil {
		for _, f := range ft.Params.List {
			params = append(params, m.canonType(f.Type, imports, selfDir))
		}
	}
	switch {
	case ft.Results == nil || len(ft.Results.List) == 0:
		return "func(" + strings.Join(params, ", ") + ")"
	case len(ft.Results.List) == 1:
		return "func(" + strings.Join(params, ", ") + ") " +
			m.canonType(ft.Results.List[0].Type, imports, selfDir)
	default:
		var rs []string
		for _, f := range ft.Results.List {
			rs = append(rs, m.canonType(f.Type, imports, selfDir))
		}
		return "func(" + strings.Join(params, ", ") + ") (" + strings.Join(rs, ", ") + ")"
	}
}

// canonType renders a type expression in a package-neutral canonical
// form: named types become pkgPath.Name (same-package names resolve
// through the model), everything structural is rendered structurally.
func (m *Model) canonType(e ast.Expr, imports map[string]string, selfDir string) string {
	switch v := e.(type) {
	case *ast.Ident:
		if builtins[v.Name] {
			return v.Name
		}
		if _, ok := m.byKey[dirKey(m.pkgPath(selfDir), v.Name)]; ok {
			return m.pkgPath(selfDir) + "." + v.Name
		}
		return v.Name
	case *ast.SelectorExpr:
		id, ok := v.X.(*ast.Ident)
		if !ok {
			return "?"
		}
		if p, ok := imports[id.Name]; ok {
			return p + "." + v.Sel.Name
		}
		return id.Name + "." + v.Sel.Name
	case *ast.StarExpr:
		return "*" + m.canonType(v.X, imports, selfDir)
	case *ast.Ellipsis:
		return "..." + m.canonType(v.Elt, imports, selfDir)
	case *ast.ArrayType:
		if v.Len == nil {
			return "[]" + m.canonType(v.Elt, imports, selfDir)
		}
		return "[]"
	case *ast.MapType:
		return "map[" + m.canonType(v.Key, imports, selfDir) + "]" + m.canonType(v.Value, imports, selfDir)
	case *ast.ChanType:
		switch v.Dir {
		case ast.SEND:
			return "chan<- " + m.canonType(v.Value, imports, selfDir)
		case ast.RECV:
			return "<-chan " + m.canonType(v.Value, imports, selfDir)
		default:
			return "chan " + m.canonType(v.Value, imports, selfDir)
		}
	case *ast.FuncType:
		return m.canonFunc(v, imports, selfDir)
	case *ast.StructType:
		return "struct{}"
	case *ast.InterfaceType:
		return "interface{}"
	default:
		return "?"
	}
}