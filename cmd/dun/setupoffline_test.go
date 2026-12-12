package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The D9 guard: a fresh checkout is made offline-ready by `make setup`, and
// nothing about it needs the network. The spike that settled the mechanics
// (GOPROXY=off go mod vendor from the warm GOMODCACHE, ~3 s; vendor/ readable
// at relative paths; offline go get of a new module only at cached versions)
// is recorded in docs/dependencies.md, "Session offline readiness".
//
// Two tests, one per spec:
//   - TestSetupTargetDeclared: the target exists in the Makefile and is named
//     in the docs. Remove the target and this fails.
//   - TestSetupTargetRunsOfflineFromCache: the target runs offline in a
//     scratch checkout from the warm module cache, and a module ABSENT from
//     the cache fails loudly, naming what is missing.
//
// Like twotrees_test.go these read the real checkout (upward from cwd) and
// never write to it; the run happens in a copy under t.TempDir().

// setupOfflineRepoRoot walks up from the test's cwd (cmd/dun) to the
// checkout's root.
func setupOfflineRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			if _, err := os.Stat(filepath.Join(dir, "Makefile")); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no checkout root (go.mod + Makefile) above " + dir)
		}
		dir = parent
	}
}

func TestSetupTargetDeclared(t *testing.T) {
	root := setupOfflineRepoRoot(t)
	mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^setup:`).Match(mk) {
		t.Fatal("the Makefile declares no setup target: a fresh checkout has no declared command to become offline-ready")
	}
	if !regexp.MustCompile(`(?m)^\.PHONY:.*\bsetup\b`).Match(mk) {
		t.Error("setup is not in .PHONY: a vendor/ directory on disk would shadow the target")
	}
	doc, err := os.ReadFile(filepath.Join(root, "docs", "dependencies.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), "make setup") {
		t.Error("docs/dependencies.md never names `make setup`: the command exists but is not declared to anyone")
	}
}

// setupOfflineCopy copies the checkout into dir, skipping the directories
// that are generated state or huge: .git (not needed; git describe falls back
// to "dev"), any vendor/ (the point is to regenerate it), node_modules, and
// build outputs.
func setupOfflineCopy(t *testing.T, src, dst string) {
	t.Helper()
	skip := map[string]bool{".git": true, "vendor": true, "node_modules": true, "tmp": true, "dist": true, ".dun": true}
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			if skip[d.Name()] {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, d.Type().Perm())
		if err != nil {
			return err
		}
		defer out.Close()
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
		// The checkout's own mode bits are not the sandbox's business: a
		// readable-by-nobody source file would make `go mod vendor` fail with
		// "permission denied" on a file the test just wrote.
		return os.Chmod(target, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// setupOfflineRun runs the setup target's recipe in dir with GOPROXY=off.
// With make on PATH that is literally `make setup`; the aw4 test sandbox has
// no make binary at all, so without one the recipe lines are parsed out of
// the target itself (the lines after "setup:", leading @ stripped) and run
// with sh — the same commands, so the test still exercises what the target
// says. A target that grows make-only syntax ($(MAKE), $(VAR)) would need
// make; the recipe today is two plain shell lines.
func setupOfflineRun(t *testing.T, root, dir string) (string, error) {
	t.Helper()
	var cmd *exec.Cmd
	if make, err := exec.LookPath("make"); err == nil {
		cmd = exec.Command(make, "setup")
	} else {
		mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
		if err != nil {
			t.Fatal(err)
		}
		var recipe []string
		in := false
		for _, line := range strings.Split(string(mk), "\n") {
			switch {
			case regexp.MustCompile(`^setup:`).MatchString(line):
				in = true
			case in && strings.HasPrefix(line, "\t"):
				recipe = append(recipe, strings.TrimPrefix(strings.TrimSpace(line), "@"))
			case in:
				in = false // any non-tab line ends the recipe
			}
		}
		if len(recipe) == 0 {
			t.Fatal("the Makefile's setup target has no recipe to run")
		}
		// set -e: like make, the first failing recipe line ends the target.
		cmd = exec.Command("sh", "-c", "set -e\n"+strings.Join(recipe, "\n"))
	}
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestSetupTargetRunsOfflineFromCache(t *testing.T) {
	root := setupOfflineRepoRoot(t)

	t.Run("warm cache", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "checkout")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		setupOfflineCopy(t, root, dir)
		out, err := setupOfflineRun(t, root, dir)
		if err != nil {
			t.Fatalf("make setup failed offline in a scratch checkout (is the module cache warm? docs/dependencies.md, Session offline readiness): %v\n%s", err, out)
		}
		if _, err := os.Stat(filepath.Join(dir, "vendor", "modules.txt")); err != nil {
			t.Fatalf("make setup succeeded but vendored nothing: %v\n%s", err, out)
		}
	})

	t.Run("module absent from the cache fails loudly", func(t *testing.T) {
		dir := t.TempDir()
		const missing = "github.com/iodesystems/no-such-module-offline"
		write := func(name, content string) {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("go.mod", "module offline-negative\n\ngo 1.26\n\nrequire "+missing+" v0.0.1\n")
		write("main.go", "package main\n\nimport _ \""+missing+"\"\n\nfunc main(){}\n")
		mk, err := os.ReadFile(filepath.Join(root, "Makefile"))
		if err != nil {
			t.Fatal(err)
		}
		write("Makefile", string(mk))

		out, err := setupOfflineRun(t, root, dir)
		if err == nil {
			t.Fatalf("make setup succeeded offline for a module absent from the cache — the negative case must fail: %s", out)
		}
		if !strings.Contains(out, missing) {
			t.Errorf("make setup failed but did not name the missing module %s:\n%s", missing, out)
		}
	})
}
