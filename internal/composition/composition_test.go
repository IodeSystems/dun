package composition_test

import (
	"bufio"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/composition"
)

const modulePath = "github.com/iodesystems/dun"

const baselinePath = "testdata/baseline.txt"

// moduleRoot walks up from the test's working directory (the package
// directory) to the module root: the nearest ancestor holding go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod above %s", dir)
		}
		dir = parent
	}
}

func readBaseline(t *testing.T) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(moduleRoot(t), "internal", "composition", baselinePath))
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	keys, err := composition.ReadBaseline(string(data))
	if err != nil {
		t.Fatalf("parse baseline: %v", err)
	}
	return keys
}

// TestCompositionCoverage is the module's composition gate. It parses
// the whole module and fails when a cross-package pair — an interface
// in one package implemented by a type in a peer package — ships
// without its proof: no compile-time assertion, or an assertion whose
// real type no _test.go in the implementing package references (a fake
// substituting for the peer attests nothing). Pairs listed in
// testdata/baseline.txt are waived; the baseline is the ratchet and
// only shrinks.
//
// It fails on the incident's own shape: a production peerLink that
// implements a peer package's LoopGater with no assertion and no
// real-type test, green on every package's own suite yet dead end to
// end. The synthetic self-tests below pin each leg on parsed-from-
// string sources.
func TestCompositionCoverage(t *testing.T) {
	root := moduleRoot(t)
	sources, err := composition.ModuleSources(root)
	if err != nil {
		t.Fatalf("parse module: %v", err)
	}
	if len(sources) < 100 {
		t.Fatalf("only %d sources parsed from %s — the walk missed most of the module", len(sources), root)
	}
	m := composition.Build(modulePath, sources)
	baseline := readBaseline(t)

	// The baseline is the ratchet: every entry must match a pair that
	// still exists. A stale entry would silently loosen the gate.
	current := map[string]bool{}
	for _, k := range m.PairKeys() {
		current[k] = true
	}
	data, err := os.ReadFile(filepath.Join(root, "internal", "composition", baselinePath))
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	var stale []string
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !current[line] {
			stale = append(stale, line)
		}
	}
	if len(stale) > 0 {
		sort.Strings(stale)
		t.Errorf("baseline holds %d entr(ies) that match no current pair — remove them (the ratchet only shrinks):\n  %s",
			len(stale), strings.Join(stale, "\n  "))
	}

	violations := composition.Check(m, baseline)
	if len(violations) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "%d cross-package pair(s) ship without the composition proof the rule requires:\n", len(violations))
		for _, v := range violations {
			fmt.Fprintf(&b, "  %s\n", v)
		}
		fmt.Fprintf(&b, "\nEither add the assertion and a real-type test, or record the pair in %s with a reason.", baselinePath)
		t.Error(b.String())
		return
	}
	t.Logf("%d cross-package pairs checked, all asserted and real-type-tested or baselined (%d baseline entries)",
		len(m.PairKeys()), len(baseline))
}

// --- synthetic self-tests: the same legs, on parsed-from-string sources ---

const selfModule = "ex.com/m"

func parseSelfSources(t *testing.T, files [][2]string) []composition.Source {
	t.Helper()
	fset := token.NewFileSet()
	out := make([]composition.Source, 0, len(files))
	for _, f := range files {
		name, src := f[0], f[1]
		parsed, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		dir := path.Dir(name)
		if dir == "." {
			dir = ""
		}
		out = append(out, composition.Source{
			Dir:  dir,
			Pkg:  parsed.Name.Name,
			Test: strings.HasSuffix(name, "_test.go"),
			File: parsed,
		})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Dir < out[b].Dir })
	return out
}

func buildSelf(t *testing.T, files [][2]string) *composition.Model {
	t.Helper()
	return composition.Build(selfModule, parseSelfSources(t, files))
}

// pairSource is the incident's shape, minus the proof: package a
// declares the boundary interface, package b implements it with a
// production type and (optionally) asserts and tests it.
func pairSource(assertLine, testSrc string) [][2]string {
	bSrc := `package b

import (
	"context"

	"ex.com/m/a"
)

type peerLink struct{}

func (p *peerLink) Gate(ctx context.Context, gate, reason string) error { return nil }
`
	if assertLine == "keep" {
		bSrc += "\nvar _ a.Gater = (*peerLink)(nil)\n"
	}
	files := [][2]string{
		{"a/a.go", `package a

import "context"

type Gater interface {
	Gate(ctx context.Context, gate, reason string) error
}
`},
		{"b/b.go", bSrc},
	}
	if testSrc != "" {
		files = append(files, [2]string{"b/b_test.go", testSrc})
	}
	return files
}

const realTest = `package b

import "testing"

func TestPeerLinkGates(t *testing.T) {
	var p peerLink
	if err := p.Gate(t.Context(), "g", "r"); err != nil {
		t.Fatal(err)
	}
}
`

// fakeOnlyTest is the failure the incident shipped: the test exercises
// a fake standing in for the peer, never the production type.
const fakeOnlyTest = `package b

import "testing"

type fakeGater struct{}

func (f fakeGater) Gate(ctx context.Context, gate, reason string) error { return nil }

func TestFakeGates(t *testing.T) {
	var f fakeGater
	_ = f
}
`

// TestSelfAssertedAndTestedPairPasses pins the positive leg: the
// production type asserted against the peer interface and referenced by
// its own package's test is clean.
func TestSelfAssertedAndTestedPairPasses(t *testing.T) {
	m := buildSelf(t, pairSource("keep", realTest))
	keys := m.PairKeys()
	if len(keys) != 1 || keys[0] != "ex.com/m/a.Gater -> ex.com/m/b.peerLink" {
		t.Fatalf("pairs = %v, want exactly the peerLink/Gater pair", keys)
	}
	if v := composition.Check(m, nil); len(v) != 0 {
		t.Fatalf("violations = %v, want none", v)
	}
}

// TestSelfUnassertedPairFails is the absence case — the original
// peerLink/LoopGater shape: the pair exists, nothing asserts it, and
// with no baseline entry the suite must fail.
func TestSelfUnassertedPairFails(t *testing.T) {
	m := buildSelf(t, pairSource("drop", realTest))
	v := composition.Check(m, nil)
	if len(v) != 1 || v[0].Kind != "unasserted" {
		t.Fatalf("violations = %v, want one unasserted", v)
	}
	if !strings.Contains(v[0].Message, "peerLink") || !strings.Contains(v[0].Message, "Gater") {
		t.Errorf("message does not name the pair: %s", v[0].Message)
	}
	// The baseline waives it: with the pair recorded, the suite is green.
	baseline, _ := composition.ReadBaseline(v[0].Key + "\n")
	if v2 := composition.Check(m, baseline); len(v2) != 0 {
		t.Fatalf("violations with baseline = %v, want none", v2)
	}
}

// TestSelfAssertionWithoutRealTypeTestFails pins the second leg: the
// assertion alone is not enough when nothing in the implementing
// package's tests drives the real type.
func TestSelfAssertionWithoutRealTypeTestFails(t *testing.T) {
	// No test file at all.
	m := buildSelf(t, pairSource("keep", ""))
	// A test file that substitutes a fake for the peer proves nothing.
	m2 := buildSelf(t, pairSource("keep", fakeOnlyTest))
	for _, tc := range []struct {
		name string
		m    *composition.Model
	}{{"no test", m}, {"fake-only test", m2}} {
		v := composition.Check(tc.m, nil)
		if len(v) != 1 || v[0].Kind != "untested" {
			t.Errorf("%s: violations = %v, want one untested", tc.name, v)
		}
	}
}

// TestSelfSamePackagePairIsNotCross pins the boundary: an interface
// implemented within its own package is not a cross-package pair.
func TestSelfSamePackagePairIsNotCross(t *testing.T) {
	m := buildSelf(t, [][2]string{
		{"a/a.go", `package a

type Gater interface {
	Gate(gate string) error
}

type local struct{}

func (l local) Gate(gate string) error { return nil }

var _ Gater = local{}
`},
	})
	if keys := m.PairKeys(); len(keys) != 0 {
		t.Fatalf("pairs = %v, want none for same-package implementation", keys)
	}
}

// TestSelfSignatureMismatchIsNotAPair pins that near-matches do not
// count: a type whose method differs in name or signature is not an
// implementation of the boundary.
func TestSelfSignatureMismatchIsNotAPair(t *testing.T) {
	m := buildSelf(t, [][2]string{
		{"a/a.go", `package a

import "context"

type Gater interface {
	Gate(ctx context.Context, gate, reason string) error
}
`},
		{"b/b.go", `package b

import "context"

type peerLink struct{}

func (p *peerLink) Gate(gate string) error { return nil }

func (p *peerLink) Other(ctx context.Context, gate, reason string) error { return nil }
`},
	})
	if keys := m.PairKeys(); len(keys) != 0 {
		t.Fatalf("pairs = %v, want none for mismatched signatures", keys)
	}
}

// TestSelfPromotedMethodsSatisfyTheInterface pins that the method set
// counts promoted methods: a type satisfying the peer interface through
// an embedded same-package base still crosses the boundary.
func TestSelfPromotedMethodsSatisfyTheInterface(t *testing.T) {
	m := buildSelf(t, [][2]string{
		{"a/a.go", `package a

type Reader interface {
	Read() string
}
`},
		{"b/base.go", `package b

type Base struct{}

func (Base) Read() string { return "" }
`},
		{"b/impl.go", `package b

type Impl struct {
	Base
}
`},
	})
	keys := m.PairKeys()
	// Both Base and the embedding Impl satisfy the peer interface —
	// two pairs, one crossing via promotion.
	want := []string{"ex.com/m/a.Reader -> ex.com/m/b.Base", "ex.com/m/a.Reader -> ex.com/m/b.Impl"}
	if len(keys) != len(want) {
		t.Fatalf("pairs = %v, want %v", keys, want)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("pairs = %v, want %v", keys, want)
		}
	}
}

// TestSelfPeerInterfaceEmbeddingCounts pins that an interface
// aggregating a peer interface is itself a cross-package boundary: a
// concrete type satisfying it crosses both boundaries.
func TestSelfPeerInterfaceEmbeddingCounts(t *testing.T) {
	m := buildSelf(t, [][2]string{
		{"a/a.go", `package a

type Closer interface {
	Close() error
}
`},
		{"b/b.go", `package b

import "ex.com/m/a"

type Combined interface {
	a.Closer
}
`},
		{"c/c.go", `package c

type Impl struct{}

func (Impl) Close() error { return nil }
`},
	})
	keys := m.PairKeys()
	want := []string{"ex.com/m/a.Closer -> ex.com/m/c.Impl", "ex.com/m/b.Combined -> ex.com/m/c.Impl"}
	if len(keys) != len(want) {
		t.Fatalf("pairs = %v, want %v", keys, want)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("pairs = %v, want %v", keys, want)
		}
	}
}

// TestSelfNestedModulesAreSkipped pins the walk: a directory with its
// own go.mod is another module and is not scanned.
func TestSelfNestedModulesAreSkipped(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module ex.com/root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "go.mod"), []byte("module ex.com/nested\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "x.go"), []byte("package nested\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "root", "r.go"), []byte("package root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sources, err := composition.ModuleSources(dir)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, s := range sources {
		dirs = append(dirs, s.Dir)
	}
	want := []string{"root"}
	if len(dirs) != len(want) || dirs[0] != want[0] {
		t.Fatalf("dirs = %v, want %v", dirs, want)
	}
}

// TestSelfBaselineParsing pins the baseline format: keys, # comments
// and blank lines.
func TestSelfBaselineParsing(t *testing.T) {
	keys, err := composition.ReadBaseline("# comment\n\nex.com/m/a.Gater -> ex.com/m/b.peerLink\n")
	if err != nil {
		t.Fatal(err)
	}
	if !keys["ex.com/m/a.Gater -> ex.com/m/b.peerLink"] || len(keys) != 1 {
		t.Fatalf("keys = %v", keys)
	}
}
