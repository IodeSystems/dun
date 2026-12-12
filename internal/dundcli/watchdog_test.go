//go:build unix

package dundcli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The watchdog's way out writes every goroutine's stack, lets go of the
// socket and the pidfile (so the next start is not refused as "already
// running"), and exits non-zero for a service manager's restart.
func TestWedgedDumpsReleasesAndExits(t *testing.T) {
	resetPidLock(t)
	home := t.TempDir()
	pf := filepath.Join(home, "dund.pid")
	sock := filepath.Join(home, "dund.sock")
	if err := claimPidfile(pf, sock); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sock, nil, 0o600); err != nil { // stands for the socket file
		t.Fatal(err)
	}
	var out bytes.Buffer
	code := -1
	wedged(&out, pf, sock, "no answer from dund's own socket for 1m0s", func(c int) { code = c })
	if code != wedgedExit || code == 0 {
		t.Fatalf("exit %d", code)
	}
	s := out.String()
	for _, want := range []string{"dund: watchdog: no answer", "goroutine ", "TestWedgedDumpsReleasesAndExits", "end of stacks"} {
		if !strings.Contains(s, want) {
			t.Errorf("the log lacks %q", want)
		}
	}
	for _, p := range []string{pf, sock} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s left behind: %v", p, err)
		}
	}
	if _, alive := pidAlive(pf); alive {
		t.Error("the home still reads as owned")
	}
}
