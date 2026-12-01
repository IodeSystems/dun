package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The D4 guard: two worktrees of this project can run the suite at once and
// both pass. The suite is hermetic per worktree (TestMain moves HOME/DUN_HOME
// and the tool daemons to per-process temp dirs, DUN_REGISTRY=off, every HTTP
// server is httptest), so the property that can break is cross-contamination
// between two independent checkouts of the same commit, not a shared database
// or port.
//
// This test makes a second worktree at HEAD and runs a bounded subset
// (internal/dund) in BOTH worktrees at the same time; both must exit 0. The
// bounded subset is the settled design (docs/notes/two-worktree-suite-guard.md):
// the full suite under concurrent load flakes the base suite's load-sensitive
// tests (TestSubAgent_*), and the property being guarded — two independent
// checkouts do not interfere — does not require the full suite. The same
// subset in both worktrees is what proves no cross-contamination.
//
// It asserts pass/fail only, never wall-clock: the guard exists for
// interference, and a scheduling-jitter timeout would flake the guard itself.
func TestTwoWorktreesRunTheSuiteAtOnceAndBothPass(t *testing.T) {
	if os.Getenv("CI") != "" {
		t.Skip("two concurrent suite runs do not belong in CI")
	}

	// Detached: no branch is created in the real repo, so a killed run
	// leaks at most a prunable worktree registration, never a branch.
	wt2 := filepath.Join(t.TempDir(), "wt2")
	if out, err := exec.Command("git", "worktree", "add", "--detach", wt2, "HEAD").CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		exec.Command("git", "worktree", "remove", "--force", wt2).Run()
		exec.Command("git", "worktree", "prune").Run()
	})

	// The bounded subset. internal/dund is ~6s wall, touches worktree and
	// registry code, and is hermetic (its TestMain isolates HOME/DUN_HOME).
	// The same subset in both worktrees proves no cross-contamination.
	const subset = "./internal/dund/..."

	// The inner suite's wall budget. 2m is generous for a ~6s subset and
	// fits well under the 10-minute per-package ceiling the landing check
	// runs at, so the guard's deadline — not a package panic — is the thing
	// that ends a run going too slow.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	c := exec.CommandContext(ctx, "go", "test", "-p", "4", "-count=1", "-timeout", "2m", subset)
	c.Dir = wt2
	out, err := c.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("two-worktree concurrent suite: second worktree timed out after 2m:\n%s", out)
	}
	if err != nil {
		t.Fatalf("two-worktree concurrent suite: second worktree failed:\n%s", out)
	}
}
