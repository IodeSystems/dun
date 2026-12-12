package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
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
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			t.Fatalf("running the entry point: %v\nstderr:\n%s", err, stderr.String())
		}
		code = ee.ExitCode()
	}
	return stdout.String(), stderr.String(), code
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
	root := repoRoot(t)
	stdout, stderr, code := runEntry(t, root, "")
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
	root := repoRoot(t)
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not found")
	}
	stdout, stderr, code := runEntry(t, root, filepath.Dir(goBin))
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
