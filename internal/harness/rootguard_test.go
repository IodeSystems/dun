package harness

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

// manyRepos makes n git repositories (a .git directory and two files each)
// under a new directory, named r00, r01, …
func manyRepos(t testing.TB, n int) string {
	t.Helper()
	ws := t.TempDir()
	for i := range n {
		r := filepath.Join(ws, fmt.Sprintf("r%02d", i))
		for _, d := range []string{".git", "pkg"} {
			if err := os.MkdirAll(filepath.Join(r, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for _, f := range []string{"a.go", "pkg/b.go"} {
			if err := os.WriteFile(filepath.Join(r, f), []byte("package x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return ws
}

func TestScanRoot(t *testing.T) {
	ws := manyRepos(t, 20)
	s := ScanRoot(ws)
	if s.InRepo || len(s.Repos) != 20 || s.Repos[3] != "r03" || s.Files != 40 || s.Over || !s.TooBig() {
		t.Fatalf("20 repos: %+v", s)
	}
	if got := scanSummary(s); got != "20 git repos (40 files)" {
		t.Errorf("summary %q", got)
	}

	// Two repos, one nested deeper than the depth: not too big.
	two := t.TempDir()
	for _, d := range []string{"a/.git", "b/c/.git", "x/y/z/w/.git"} {
		os.MkdirAll(filepath.Join(two, d), 0o755)
	}
	if s := ScanRoot(two); len(s.Repos) != 2 || s.TooBig() {
		t.Fatalf("two repos: %+v", s)
	}

	// A git repository: git lists the files; a nested checkout is git's to
	// leave out.
	if _, err := exec.LookPath("git"); err == nil {
		repo := t.TempDir()
		if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
		for _, f := range []string{"a.go", "b.go", "c/d.go"} {
			os.MkdirAll(filepath.Dir(filepath.Join(repo, f)), 0o755)
			os.WriteFile(filepath.Join(repo, f), []byte("x"), 0o644)
		}
		for i := range 4 {
			os.MkdirAll(filepath.Join(repo, fmt.Sprintf("clones/c%d/.git", i)), 0o755)
		}
		if s := ScanRoot(repo); !s.InRepo || s.Files != 3 || s.TooBig() {
			t.Fatalf("repo: %+v", s)
		}
	}

	// Over the file cap: counting stops there.
	defer func(n int) { guardMaxFiles = n }(guardMaxFiles)
	guardMaxFiles = 30
	if s := ScanRoot(ws); !s.Over || s.Files != 31 || len(s.Repos) != 20 {
		t.Fatalf("over the cap: %+v", s)
	}
}

// What the guard costs: on dun's own tree (a git repository) and on a
// directory of 20 repositories, and on $DUN_GUARD_COST_ROOTS (a list of
// directories) when set. Run with -v to read it.
func TestScanRoot_Cost(t *testing.T) {
	wd, _ := os.Getwd()
	cases := []struct{ name, root string }{{"dun", wd}, {"20 repos", manyRepos(t, 20)}}
	for _, r := range filepath.SplitList(os.Getenv("DUN_GUARD_COST_ROOTS")) {
		cases = append(cases, struct{ name, root string }{r, r})
	}
	for _, c := range cases {
		best := time.Hour
		var s RootScan
		for range 5 {
			s = ScanRoot(c.root)
			best = min(best, s.Took)
		}
		t.Logf("%s: %s, best of 5 %s", c.name, scanSummary(s), best)
		if best > time.Second && !s.TimedOut {
			t.Errorf("%s: the guard took %s", c.name, best)
		}
	}
}

// startGuarded starts a session on ws with the fake poly-lsp (an index
// build that is ready at once) as its code server.
func startGuarded(t *testing.T, ws string, env ...string) (*Harness, string) {
	t.Helper()
	rootScans.Delete(filepath.Clean(ws))
	h, log, _ := startIndexed(t, ws, append([]string{fakeIndexEnv + "=ready"}, env...)...)
	waitIndex(t, h, IndexReady)
	return h, log
}

func dispatchTool(t *testing.T, h *Harness, name, args string) string {
	t.Helper()
	tc := llm.ToolCall{}
	tc.Function.Name, tc.Function.Arguments = name, args
	out, err := h.Session.Dispatch(context.Background(), tc)
	if err != nil {
		t.Fatal(err)
	}
	return out.Text
}

// spawnRoot is the --root of a spawn's args line.
func spawnRoot(args string) string {
	f := strings.Fields(args)
	for i := range f {
		if f[i] == "--root" && i+1 < len(f) {
			return f[i+1]
		}
	}
	return ""
}

// calls are the fake's node_query calls, their arguments.
func calls(log string) []string {
	var out []string
	for _, l := range fakeLog(log) {
		if a, ok := strings.CutPrefix(l, "call node_query "); ok {
			out = append(out, a)
		}
	}
	return out
}
