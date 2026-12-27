// Package testlint keeps two things out of the repo's tests (Carl,
// 2026-12-11):
//
//   - time.Sleep: "we want to drop out all time.Sleep, right? bad in test."
//     A test waits for the event it means (a channel, internal/testwait's
//     bounded poll of a state, an injected clock), never for a stretch of
//     time that is enough on a quiet box and too little on a loaded one.
//
//   - the go tool: "We should NOT build binaries in test." No test runs
//     `go build`, `go install`, `go run`, `go test` or any go command. What
//     a test runs of this tree is the test binary run again, as the program
//     (by its name, or an env switch: docs/decisions.md "Tests need no
//     prebuilt fixtures"). Running an already-built binary to check it is
//     fine: the real pinned releases a test runs it fetches itself
//     (internal/testfixture), it builds none.
//
//   - a wall-clock deadline (Carl, 2026-12-26: "busy systems are allowed
//     to be sluggish"): a test fails on a wrong state or a hang, never on a
//     slow state, and the hang is bounded by go test -timeout. So no
//     time.After, context.WithTimeout or context.WithDeadline (other than
//     at testwait.Deadline), and no conn Set*Deadline(time.Now().Add(...)),
//     unless the line says why it is not a failure deadline, in a
//     `// testlint:timer <reason>` comment: a window that proves nothing
//     happens, a product timeout under test, a fake's own pacing, a grace
//     before a kill in cleanup. A wait for a state uses internal/testwait
//     (Until, Eventually, Recv, After, Ctx, Deadline), which ends at the
//     test's deadline. Rule "timer".
//
//   - a local wait helper with its own deadline: `if !testwait.Within(d,
//     ok) { t.Fatal(...) }` fails a slow state; it is
//     testwait.Eventually(t, ok). Rule "within".
//
// A use with truly no other way is listed in allow.txt, with why. The
// check is a test, so make test and CI run it.
package testlint

import (
	"bufio"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// finding is one use: its rule (sleep, gotool, timer or within), the file from the repo
// root, and the enclosing top-level function ("" at file level).
type finding struct {
	rule, file, fn string
	line           int
}

func (f finding) key() string { return f.rule + " " + f.file + " " + f.fn }

func TestNoSleepGoToolOrTimerInTests(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	allow := readAllow(t, "allow.txt")
	found, err := scan(root)
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, f := range found {
		if _, ok := allow[f.key()]; ok {
			used[f.key()] = true
			continue
		}
		switch f.rule {
		case "sleep":
			t.Errorf("%s:%d (%s): time.Sleep in a test: wait for the event instead (a channel, internal/testwait, an injected clock)", f.file, f.line, f.fn)
		case "gotool":
			t.Errorf("%s:%d (%s): a test runs the go tool: run the test binary again as the program it needs (docs/decisions.md: Tests need no prebuilt fixtures)", f.file, f.line, f.fn)
		case "timer":
			t.Errorf("%s:%d (%s): a wall-clock deadline in a test: wait with internal/testwait (After, Ctx, Deadline, Recv: the test's own deadline), or say why it is not a failure deadline in a `// testlint:timer <reason>` comment on the line", f.file, f.line, f.fn)
		case "within":
			t.Errorf("%s:%d (%s): a failing testwait.Within is a deadline of its own: use testwait.Eventually(t, ok) (the test's deadline)", f.file, f.line, f.fn)
		}
	}
	var stale []string
	for k := range allow {
		if !used[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(stale)
	for _, k := range stale {
		t.Errorf("allow.txt: %q matches nothing now: remove it", k)
	}
}

// The checker finds both, through an import alias too, and leaves other
// commands, other Sleeps and non-test files alone.
func TestScanFindsBoth(t *testing.T) {
	dir := t.TempDir()
	src := `package x

import (
	"os/exec"
	tm "time"
)

type fake struct{}

func (fake) Sleep(int) {}

func helper() {
	tm.Sleep(1)
	exec.Command("go", "build", ".").Run()
	exec.Command("git", "status").Run()
	var f fake
	f.Sleep(1)
}

var _ = func() { exec.CommandContext(nil, "/usr/local/go/bin/go", "env") }
`
	for _, name := range []string{"a_test.go", "a.go"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, f := range got {
		keys = append(keys, f.key())
	}
	want := []string{"sleep a_test.go helper", "gotool a_test.go helper", "gotool a_test.go "}
	if strings.Join(keys, "|") != strings.Join(want, "|") {
		t.Fatalf("found %q, want %q", keys, want)
	}
}

// The timer rule finds time.After, context.WithTimeout/WithDeadline and a
// conn deadline from now, through aliases, and passes a line that says why
// and a deadline at testwait.Deadline; the within rule finds a failing
// Within and passes a Within whose false is an answer.
func TestScanFindsTimers(t *testing.T) {
	dir := t.TempDir()
	src := `package x

import (
	ctxpkg "context"
	"net"
	"testing"
	tm "time"

	"github.com/iodesystems/dun/internal/testwait"
)

func waits(t *testing.T, c net.Conn, ch chan int) {
	select {
	case <-ch:
	case <-tm.After(5 * tm.Second):
		t.Fatal("no value")
	}
	select {
	case <-ch:
		t.Fatal("a value")
	case <-tm.After(100 * tm.Millisecond): // testlint:timer a window: nothing comes within it
	}
	ctx, cancel := ctxpkg.WithTimeout(ctxpkg.Background(), tm.Second)
	defer cancel()
	_, c2 := ctxpkg.WithDeadline(ctx, tm.Now().Add(tm.Second))
	defer c2()
	_, c3 := ctxpkg.WithDeadline(ctx, testwait.Deadline(t))
	defer c3()
	_ = c.SetReadDeadline(tm.Now().Add(5 * tm.Second))
	_ = c.SetReadDeadline(testwait.Deadline(t))
	_ = tm.After(tm.Second) // testlint:timer
}

func helper(t *testing.T, ok func() bool) {
	if !testwait.Within(10*tm.Second, ok) {
		t.Fatalf("not yet")
	}
	if testwait.Within(tm.Second, ok) {
		t.Fatalf("too soon")
	}
	if !testwait.Within(tm.Second, ok) {
		return
	}
}
`
	if err := os.WriteFile(filepath.Join(dir, "w_test.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, f := range got {
		keys = append(keys, f.rule+":"+strconv.Itoa(f.line))
	}
	// line 33: a testlint:timer comment with no reason is no reason.
	want := []string{"timer:15", "timer:23", "timer:25", "timer:29", "timer:31", "within:35"}
	if strings.Join(keys, " ") != strings.Join(want, " ") {
		t.Fatalf("found %q, want %q", keys, want)
	}
}

// scan parses every _test.go under root (not under testdata,
// node_modules, vendor, tmp or a dot directory), in walk order.
func scan(root string) ([]finding, error) {
	var out []finding
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			n := d.Name()
			if path != root && (strings.HasPrefix(n, ".") || n == "testdata" || n == "node_modules" || n == "tmp" || n == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return err
		}
		out = append(out, inspect(fset, file, filepath.ToSlash(rel))...)
		return nil
	})
	return out, err
}

func inspect(fset *token.FileSet, file *ast.File, rel string) []finding {
	timeName, execName, ctxName, twName := "", "", "", ""
	for _, im := range file.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		name := ""
		if im.Name != nil {
			name = im.Name.Name
		}
		switch p {
		case "time":
			timeName = or(name, "time")
		case "os/exec":
			execName = or(name, "exec")
		case "context":
			ctxName = or(name, "context")
		case "github.com/iodesystems/dun/internal/testwait":
			twName = or(name, "testwait")
		}
	}
	// the lines that say why their timer is not a failure deadline
	timerOK := map[int]bool{}
	for _, cg := range file.Comments {
		for _, c := range cg.List {
			if _, why, ok := strings.Cut(c.Text, "testlint:timer"); ok && strings.TrimSpace(why) != "" {
				timerOK[fset.Position(c.Pos()).Line] = true
			}
		}
	}
	var out []finding
	for _, decl := range file.Decls {
		fn := ""
		if fd, ok := decl.(*ast.FuncDecl); ok {
			fn = fd.Name.Name
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			if is, ok := n.(*ast.IfStmt); ok && twName != "" && failingWithin(is, twName) {
				out = append(out, finding{"within", rel, fn, fset.Position(is.Pos()).Line})
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "SetDeadline", "SetReadDeadline", "SetWriteDeadline":
				if len(call.Args) == 1 && timeName != "" && fromNow(call.Args[0], timeName) && !timerOK[fset.Position(call.Pos()).Line] {
					out = append(out, finding{"timer", rel, fn, fset.Position(call.Pos()).Line})
				}
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok {
				return true
			}
			rule := ""
			switch {
			case timeName != "" && pkg.Name == timeName && sel.Sel.Name == "Sleep":
				rule = "sleep"
			case execName != "" && pkg.Name == execName && sel.Sel.Name == "Command":
				if len(call.Args) > 0 && isGo(call.Args[0]) {
					rule = "gotool"
				}
			case execName != "" && pkg.Name == execName && sel.Sel.Name == "CommandContext":
				if len(call.Args) > 1 && isGo(call.Args[1]) {
					rule = "gotool"
				}
			case timeName != "" && pkg.Name == timeName && sel.Sel.Name == "After",
				ctxName != "" && pkg.Name == ctxName && sel.Sel.Name == "WithTimeout":
				rule = "timer"
			case ctxName != "" && pkg.Name == ctxName && sel.Sel.Name == "WithDeadline":
				if len(call.Args) == 2 && !isPkgCall(call.Args[1], twName, "Deadline") {
					rule = "timer"
				}
			}
			if rule == "timer" && timerOK[fset.Position(call.Pos()).Line] {
				rule = ""
			}
			if rule != "" {
				out = append(out, finding{rule, rel, fn, fset.Position(call.Pos()).Line})
			}
			return true
		})
	}
	return out
}

// failingWithin: if !testwait.Within(...) { ... t.Fatal/Error ... }.
func failingWithin(is *ast.IfStmt, twName string) bool {
	u, ok := is.Cond.(*ast.UnaryExpr)
	if !ok || u.Op != token.NOT || !isPkgCall(u.X, twName, "Within") {
		return false
	}
	fails := false
	ast.Inspect(is.Body, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		if c, ok := n.(*ast.CallExpr); ok {
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
				switch sel.Sel.Name {
				case "Fatal", "Fatalf", "Error", "Errorf", "FailNow":
					fails = true
				}
			}
		}
		return !fails
	})
	return fails
}

// isPkgCall: a call pkg.name(...).
func isPkgCall(e ast.Expr, pkg, name string) bool {
	c, ok := e.(*ast.CallExpr)
	if !ok || pkg == "" {
		return false
	}
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

// fromNow: time.Now().Add(...).
func fromNow(e ast.Expr, timeName string) bool {
	c, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := c.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Add" && isPkgCall(sel.X, timeName, "Now")
}

// isGo: the literal "go", or a literal path ending in /go.
func isGo(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	s, _ := strconv.Unquote(lit.Value)
	return s == "go" || strings.HasSuffix(s, "/go")
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// readAllow reads "rule file [func]  # why" lines. A line without a why
// is refused: an entry is a reviewed exception, and the why is the review.
func readAllow(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entry, why, ok := strings.Cut(line, "#")
		fields := strings.Fields(entry)
		if !ok || strings.TrimSpace(why) == "" || len(fields) < 2 || len(fields) > 3 {
			t.Errorf("%s:%d: want `rule file [func]  # why`, got %q", path, n, line)
			continue
		}
		for len(fields) < 3 {
			fields = append(fields, "")
		}
		out[strings.Join(fields, " ")] = strings.TrimSpace(why)
	}
	return out
}
