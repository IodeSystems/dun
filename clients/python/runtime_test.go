package python

import (
	"os/exec"
	"testing"
)

// The Python tests replay internal/mcpx/testdata/calls against a fake socket.
func TestPythonRuntime(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	cmd := exec.Command(py, "-I", "-B", "-m", "unittest", "discover", "-s", "tests", "-t", ".")
	cmd.Dir = "."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
