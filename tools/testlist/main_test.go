package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// repoRoot walks up from the test's working directory (tools/testlist) to
// the directory holding dun's go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("working directory: %v", err)
	}
	for {
		if isDunModule(filepath.Join(dir, "go.mod")) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no dun go.mod at or above %s", dir)
		}
		dir = parent
	}
}

// runEntry runs the entry point (list, in-process: a test does not build
// the tool with `go run`) against the real checkout and returns stdout,
// stderr and the exit status, with PATH as it is.
func runEntry(t *testing.T, root string) (string, string, int) {
	t.Helper()
	r := entry(root)
	return r.stdout, r.stderr, r.code
}

// entryRun is one run of the entry point.
type entryRun struct {
	stdout, stderr string
	code           int
}

// fullPath is the run with the box's PATH, made once: two tests read the
// same listing. Each run is a `go test ./... -list` of the whole module
// (every test binary linked), 7-9 s under load, and the three tests ran
// one after another (docs/notes/test-times.md, 2026-12-11).
var fullPath struct {
	once sync.Once
	r    entryRun
}

// runEntryFullPath is runEntry with the box's PATH, run once a test run.
// Its callers are parallel tests: they run after every serial one, so
// after the PATH change of the one that makes the toolchains missing.
func runEntryFullPath(t *testing.T, root string) (string, string, int) {
	t.Helper()
	fullPath.once.Do(func() { fullPath.r = entry(root) })
	return fullPath.r.stdout, fullPath.r.stderr, fullPath.r.code
}

func entry(root string) entryRun {
	var stdout, stderr strings.Builder
	code := list(root, &stdout, &stderr)
	return entryRun{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

// goOnlyPath is a PATH of one temp dir holding the go command and the C
// compilers go may use (CC, or gcc, clang and cc, whichever are on PATH),
// nothing else: python3, node and jest are not on it. The C compiler is
// there so the listing's builds are the ones this run's go test made:
// without it cgo is off, and every package of the module compiled again,
// under keys of its own (34 s of the package's 51, 2026-12-11). They are
// found by name, not by asking `go env CC`: a test does not run the go
// command.
func goOnlyPath(t *testing.T, goBin string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Symlink(goBin, filepath.Join(dir, "go")); err != nil {
		t.Fatal(err)
	}
	ccs := []string{"gcc", "clang", "cc"}
	if cc := os.Getenv("CC"); cc != "" && !strings.ContainsAny(cc, " /") {
		ccs = []string{cc}
	}
	for _, cc := range ccs {
		if p, err := exec.LookPath(cc); err == nil {
			if err := os.Symlink(p, filepath.Join(dir, cc)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

// The shapes every stdout line must have: a bare Go identifier, a Python
// unittest node-id under examples/, or a desk test-file path. A status line
// or any other shape is a leak onto the name stream and fails the listing's
// reader.
var (
	lineGo   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	linePy   = regexp.MustCompile(`^examples/.+\.py::[A-Za-z_][A-Za-z0-9_]*::[A-Za-z_][A-Za-z0-9_]*$`)
	lineDesk = regexp.MustCompile(`^desk/.+\.test\.tsx?$`)
)

// TestTestListCoversNonGoCorpus is the proof test: the listing names the
// whole corpus — the Python test under examples/ under its own node-id —
// with nothing on stdout that is not a test name.
func TestTestListCoversNonGoCorpus(t *testing.T) {
	if testing.Short() {
		t.Skip("lists the whole module's tests (go test -list, 12-50 s): not in -short")
	}
	t.Parallel() // the listing it reads is shared
	root := repoRoot(t)
	stdout, stderr, code := runEntryFullPath(t, root)
	if code != 0 {
		t.Fatalf("exit status %d, want 0\nstderr:\n%s", code, stderr)
	}
	lines := strings.Split(strings.TrimRight(stdout, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		t.Fatalf("stdout holds no names at all\nstderr:\n%s", stderr)
	}
	seen := map[string]bool{}
	for _, n := range lines {
		switch {
		case lineGo.MatchString(n), linePy.MatchString(n), lineDesk.MatchString(n):
		default:
			t.Errorf("stdout line is not a test name: %q", n)
		}
		if seen[n] {
			t.Errorf("duplicate name on stdout: %s", n)
		}
		seen[n] = true
	}
	const want = "examples/harbor/test_dun_agent.py::T::test_arms_run_lean_no_profile_flag"
	if !seen[want] {
		t.Errorf("the Python test is missing from the listing: want %s", want)
	}
	const deskWant = "desk/src/net.test.ts"
	if !seen[deskWant] {
		t.Errorf("the desk test file is missing from the listing: want %s", deskWant)
	}
	deskCount := 0
	for n := range seen {
		if lineDesk.MatchString(n) {
			deskCount++
		}
	}
	if deskCount == 0 {
		t.Errorf("the listing names no desk test files, so the whole corpus is not listed")
	}
}

// TestDeskSectionListsTestFilesOnly pins deskSection against a synthetic
// tree: it names *.test.ts(x) under desk/src/ as root-relative paths in
// walk order, ignores sources and other suffixes, and degrades (empty
// list, stderr note, no error) when desk/src is absent. The absence case
// discriminates: a deskSection that walked the wrong root or errored on
// a missing desk/ would fail here.
func TestDeskSectionListsTestFilesOnly(t *testing.T) {
	root := t.TempDir()
	write := func(rel string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("desk/src/net.test.ts")
	write("desk/src/tiles/composer.test.tsx")
	write("desk/src/net.ts")
	write("desk/src/notes.test.js")
	write("desk/other.test.ts")
	names, note, err := deskSection(root)
	if err != nil {
		t.Fatalf("deskSection: %v", err)
	}
	if note != "" {
		t.Errorf("deskSection note = %q, want empty", note)
	}
	want := []string{"desk/src/net.test.ts", "desk/src/tiles/composer.test.tsx"}
	if strings.Join(names, "\n") != strings.Join(want, "\n") {
		t.Errorf("deskSection = %q, want %q", names, want)
	}
	// Absence: no desk/src at all degrades, it does not fail.
	names, note, err = deskSection(t.TempDir())
	if err != nil {
		t.Fatalf("deskSection on absent desk/src: %v", err)
	}
	if len(names) != 0 {
		t.Errorf("deskSection on absent desk/src = %q, want empty", names)
	}
	if !strings.Contains(note, "no desk/src") {
		t.Errorf("deskSection absence note = %q, want it to name the missing desk/src", note)
	}
}

// TestTestListDegradesWhenToolchainsMissing runs the entry point with only
// the Go toolchain on PATH: the Python section must degrade with a
// stderr note while the toolchain-free desk section still lists.
// Exit status must stay 0, and stdout must hold nothing but
// Go and desk names — no note may leak onto the name stream. The desk
// section walks files only and needs no toolchain, so desk names still
// appear without python3/node; Python names do not.
//
// Serial: the entry point runs in this process, so the PATH it sees is the
// process's (t.Setenv).
func TestTestListDegradesWhenToolchainsMissing(t *testing.T) {
	if testing.Short() {
		t.Skip("lists the whole module's tests (go test -list, 12-50 s): not in -short")
	}
	root := repoRoot(t)
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not found")
	}
	t.Setenv("PATH", goOnlyPath(t, goBin))
	stdout, stderr, code := runEntry(t, root)
	if code != 0 {
		t.Fatalf("exit status %d with the other toolchains missing, want 0\nstderr:\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "python3 not found") {
		t.Errorf("stderr does not note the missing python3:\n%s", stderr)
	}
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) == 0 || lines[0] == "" {
		t.Fatalf("stdout holds no Go names\nstderr:\n%s", stderr)
	}
	deskCount := 0
	for _, n := range lines {
		switch {
		case lineGo.MatchString(n):
		case lineDesk.MatchString(n):
			deskCount++
		case linePy.MatchString(n):
			t.Errorf("a Python line reached stdout without python3: %q\nstderr:\n%s", n, stderr)
		default:
			t.Errorf("a non-name line reached stdout with the toolchains missing: %q\nstderr:\n%s", n, stderr)
		}
	}
	if deskCount == 0 {
		t.Errorf("no desk test files listed with the toolchains missing; the desk section should not need a toolchain\nstderr:\n%s", stderr)
	}
}
