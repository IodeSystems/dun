package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// A process the agent backgrounded outlives Close (session end): a server a
// task says to leave running must still be up after dun exits. The shell
// itself is gone.
func TestHostShell_CloseLeavesBackgroundedProcess(t *testing.T) {
	parallel(t)
	dir := t.TempDir()
	hs := &HostShell{Dir: dir}
	r := hs.Run(context.Background(), "nohup sleep 30 > /dev/null 2>&1 & echo $! > bg.pid; echo $$", nil)
	if r.Failed() {
		t.Fatalf("run: %v", r)
	}
	shPid, _ := strconv.Atoi(strings.TrimSpace(r.Output))
	b, err := os.ReadFile(filepath.Join(dir, "bg.pid"))
	if err != nil {
		t.Fatal(err)
	}
	bg, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	t.Cleanup(func() { _ = syscall.Kill(bg, syscall.SIGKILL) })

	hs.Close()

	// A killed process can linger as a zombie until its new parent reaps it,
	// and kill(pid, 0) succeeds on a zombie: read its state instead.
	// The shell's end is the sync point: a kill that reached the background
	// process too came with it.
	if !testwait.Within(2*time.Second, func() bool { return !running(shPid) }) {
		t.Fatalf("shell pid %d still alive after Close", shPid)
	}
	testwait.Never(t, fmt.Sprintf("backgrounded pid %d killed by Close", bg), 100*time.Millisecond, func() bool { return !running(bg) })
}

// running: the pid exists and is not a zombie.
func running(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	return i >= 0 && i+2 < len(s) && s[i+2] != 'Z'
}
