package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/doc"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// goSourceNames lists what `go test ./... -list .*` lists, from the
// source, with no build (aw4 i_1mahw3tby2cbfrxawqyfwt: the listing linked
// every test binary of the module, 30 s and 300 s of CPU a run under load).
// It follows the go command's own rules (cmd/go/internal/load/test.go):
//
//   - the packages: every directory under root that ./... matches: not
//     testdata, vendor, or a name starting with "." or "_", and not inside
//     another module (a directory with its own go.mod);
//   - the files: a package's _test.go files that build on this platform
//     (go/build.Default: GOOS, GOARCH, CGO_ENABLED, no -tags), in-package
//     first, then the external _test package, each sorted by name;
//   - the names: a top-level func, no receiver, named Test, Benchmark or
//     Fuzz followed by nothing or a character that is not lower case, with
//     the one parameter *T, *B or *F (*testing.T: the go command checks the
//     type's name only, so does this); an Example with an output comment
//     (doc.Examples), in the file's order. TestMain(*testing.M) is not a
//     test;
//   - the order: a package's tests, then its benchmarks, fuzz tests and
//     examples (testing's listTests); the packages in the walk's order,
//     each directory's entries by name (a, a/sub, then a-b), as ./...
//     matches them.
//
// A file that does not parse fails the listing, as its package's build
// would. A package that parses but does not build, or a Test func of the
// wrong signature, is listed where go test -list fails: nothing here
// type-checks.
func goSourceNames(root string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if p != root {
			n := d.Name()
			if n == "testdata" || n == "vendor" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_") {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir // another module
			}
		}
		dirs = append(dirs, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	var names []string
	for _, dir := range dirs {
		pkg, err := build.Default.ImportDir(dir, 0)
		var noGo *build.NoGoError
		if errors.As(err, &noGo) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dir, err)
		}
		var files []string
		for _, f := range pkg.TestGoFiles {
			files = append(files, filepath.Join(dir, f))
		}
		for _, f := range pkg.XTestGoFiles {
			files = append(files, filepath.Join(dir, f))
		}
		got, err := testNamesIn(files)
		if err != nil {
			return nil, err
		}
		names = append(names, got...)
	}
	return names, nil
}

// testNamesIn are one package's listed names, from its test files.
func testNamesIn(files []string) ([]string, error) {
	var tests, benches, fuzzes, examples []string
	fset := token.NewFileSet()
	for _, p := range files {
		f, err := parser.ParseFile(fset, p, nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			name := fn.Name.Name
			switch {
			case name == "TestMain" && takesOne(fn, "M"):
			case isTestName(name, "Test") && takesOne(fn, "T"):
				tests = append(tests, name)
			case isTestName(name, "Benchmark") && takesOne(fn, "B"):
				benches = append(benches, name)
			case isTestName(name, "Fuzz") && takesOne(fn, "F"):
				fuzzes = append(fuzzes, name)
			}
		}
		ex := doc.Examples(f)
		sort.Slice(ex, func(i, j int) bool { return ex[i].Order < ex[j].Order })
		for _, e := range ex {
			if e.Output == "" && !e.EmptyOutput {
				continue // not run, not listed
			}
			examples = append(examples, "Example"+e.Name)
		}
	}
	out := append(tests, benches...)
	out = append(out, fuzzes...)
	return append(out, examples...), nil
}

// isTestName is the go command's isTest: prefix, then nothing or a
// character that is not lower case ("Testify" is not a test).
func isTestName(name, prefix string) bool {
	if !strings.HasPrefix(name, prefix) {
		return false
	}
	if len(name) == len(prefix) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(name[len(prefix):])
	return !unicode.IsLower(r)
}

// takesOne is the go command's isTestFunc: no results, one parameter, of
// type *arg or *pkg.arg.
func takesOne(fn *ast.FuncDecl, arg string) bool {
	ft := fn.Type
	if ft.Results != nil && len(ft.Results.List) > 0 || ft.Params.List == nil ||
		len(ft.Params.List) > 1 || len(ft.Params.List[0].Names) > 1 {
		return false
	}
	ptr, ok := ft.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch x := ptr.X.(type) {
	case *ast.Ident:
		return x.Name == arg
	case *ast.SelectorExpr:
		return x.Sel.Name == arg
	}
	return false
}
