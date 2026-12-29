package harness

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// childSettleLimit is how long waitIdle allows a child to settle. Generous
// on purpose: three full-suite runs failed a fixed 10s deadline under load
// (dev's 9m12s run, the reviewer's two ~9m runs) while the same tests are
// green in isolation and an unloaded full run (1m30s). A generous limit
// costs nothing when the state comes quickly, and the deadline still fails
// a truly wedged child.
const childSettleLimit = 90 * time.Second

func waitIdle(t *testing.T, sa *subAgent) {
	t.Helper()
	testwait.Until(t, "the child to settle", 0, func() bool {
		select {
		case <-sa.waitCh():
			return true
		default:
			return false
		}
	})
}
