package main

import (
	"errors"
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

// runEntry runs the entry point against the real checkout and returns
// stdout, stderr and the exit status. pathEnv, when non-empty, replaces
// PATH for the run (to make a toolchain unreachable).
func runEntry(t *testing.T, root, pathEnv string) (string, string, int) {
	t.Helper()
	r := entry(root, pathEnv)
	if r.err != nil {
		t.Fatalf("running the entry point: %v\nstderr:\n%s", r.err, r.stderr)
	}
	return r.stdout, r.stderr, r.code
}

// entryRun is one run of the entry point.
type entryRun struct {
	stdout, stderr string
	code           int
	err            error // it did not run (not a non-zero exit)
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
func runEntryFullPath(t *testing.T, root string) (string, string, int) {
	t.Helper()
	fullPath.once.Do(func() { fullPath.r = entry(root, "") })
	if fullPath.r.err != nil {
		t.Fatalf("running the entry point: %v\nstderr:\n%s", fullPath.r.err, fullPath.r.stderr)
	}
	return fullPath.r.stdout, fullPath.r.stderr, fullPath.r.code
}

func entry(root, pathEnv string) entryRun {
	cmd := exec.Command("go", "run", ".", "-root", root)
	cmd.Dir = filepath.Join(root, "tools", "testlist")
	if pathEnv != "" {
		var env []string
		for _, e := range os.Environ() {
			if !strings.HasPrefix(e, "PATH=") {
				env = append(env, e)
			}
		}
		cmd.Env = append(env, "PATH="+pathEnv)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	r := entryRun{}
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			r.err = err
		} else {
			r.code = ee.ExitCode()
		}
	}
	r.stdout, r.stderr = stdout.String(), stderr.String()
	return r
}

// goOnlyPath is a PATH of one temp dir holding the go command and the C
// compiler go uses (`go env CC`, by the same name), nothing else: python3,
// node and jest are not on it. The C compiler is there so the listing's
// builds are the ones this run's go test made: without it cgo is off, and
// every package of the module compiled again, under keys of its own
// (34 s of the package's 51, 2026-12-11).
func goOnlyPath(t *testing.T, goBin string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Symlink(goBin, filepath.Join(dir, "go")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(goBin, "env", "CC").Output(); err == nil {
		cc := strings.TrimSpace(string(out))
		if cc != "" && !strings.ContainsAny(cc, " /") {
			if p, err := exec.LookPath(cc); err == nil {
				if err := os.Symlink(p, filepath.Join(dir, cc)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	return dir
}

// The shapes every stdout line must have: a bare Go identifier, a Python
// unittest node-id under examples/, or a repo-relative jest test path
// under mobile/test/. A status line or any other shape is a leak onto the
// name stream and fails the listing's reader.
var (
	lineGo = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	linePy = regexp.MustCompile(`^examples/.+\.py::[A-Za-z_][A-Za-z0-9_]*::[A-Za-z_][A-Za-z0-9_]*$`)
	lineTS = regexp.MustCompile(`^mobile/test/.+\.test\.tsx?$`)
)

// TestTestListCoversNonGoCorpus is the proof test: the listing names the
// whole corpus — the Python test under examples/ under its own node-id,
// and (when the TS toolchain is installed) at least one jest test under
// mobile/ — with nothing on stdout that is not a test name.
func TestTestListCoversNonGoCorpus(t *testing.T) {
	t.Parallel() // its own process; the listing it reads is shared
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
		case lineGo.MatchString(n), linePy.MatchString(n), lineTS.MatchString(n):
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
	jestBin := filepath.Join(root, "mobile", "node_modules", ".bin", "jest")
	if _, err := os.Stat(jestBin); err != nil {
		t.Logf("mobile jest is not installed (%v); skipping the TypeScript "+
			"assertion per the convention for optional tools — install with "+
			"`cd mobile && pnpm install` and rerun to cover it.", err)
	} else {
		found := false
		for _, n := range lines {
			if strings.HasPrefix(n, "mobile/test/") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("the TS toolchain is installed but no mobile/ jest test appears on the listing")
		}
	}
}

// TestTestListDegradesWhenToolchainsMissing runs the entry point with only
// the Go toolchain on PATH: the Python and jest sections must degrade with
// a stderr note, exit status must stay 0, and stdout must hold nothing but
// Go test names — no note may leak onto the name stream.
func TestTestListDegradesWhenToolchainsMissing(t *testing.T) {
	t.Parallel() // its own process and PATH (cmd.Env)
	root := repoRoot(t)
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not found")
	}
	stdout, stderr, code := runEntry(t, root, goOnlyPath(t, goBin))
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
	for _, n := range lines {
		if !lineGo.MatchString(n) {
			t.Errorf("a non-Go line reached stdout with the toolchains missing: %q\nstderr:\n%s", n, stderr)
		}
	}
}