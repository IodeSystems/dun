package jsclient

import (
	"os/exec"
	"testing"
)

// TestNode runs the package's node --test suite (fixture replay, error
// classes, stale warning, load()). Skipped without node.
func TestNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	cmd := exec.Command(node, "--test", "test/runtime.test.js")
	cmd.Dir = "."
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node --test: %v\n%s", err, out)
	}
}
