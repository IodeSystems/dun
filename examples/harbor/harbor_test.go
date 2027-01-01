// Package harbor_test runs the shell proofs for examples/harbor/run.sh
// as Go tests, so the hand-off gate (go test) executes them. The proofs
// themselves live in test_task_path.sh and test_preflight.sh, which fake
// HOME, docker and the TASKS trees and need no daemon or checkout.
package harbor_test

import (
	"os/exec"
	"testing"
)

// TestTaskPathCache proves task_path's content-keyed, per-user conversion
// cache (see test_task_path.sh), plus run.sh syntax and the preflight
// regression proof, in the order the testplan runs them.
func TestTaskPathCache(t *testing.T) {
	for _, args := range [][]string{
		{"-n", "run.sh"},
		{"test_task_path.sh"},
		{"test_preflight.sh"},
	} {
		cmd := exec.Command("bash", args...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("bash %v: %v\n%s", args, err, out)
		}
	}
}
