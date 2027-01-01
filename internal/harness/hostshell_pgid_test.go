package harness

import (
	"fmt"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/proc"
	"github.com/iodesystems/std/testwait"
)

// spawnGroupLeader starts a detached `sleep` in its own session, so its pid
// is also its pgid — the shape a stranger's group takes once it reuses an
// id a reaped shell freed. The caller cleans it up.
func spawnGroupLeader(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if pgid, err := syscall.Getpgid(cmd.Process.Pid); err != nil || pgid != cmd.Process.Pid {
		t.Fatalf("stranger pid %d is not its own group leader (pgid %d, err %v)", cmd.Process.Pid, pgid, err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd
}

// Once the waiter has reaped the shell, its pgid is free: a stranger's group
// may lead with the same id. kill must not signal -pid then — it would
// SIGKILL the stranger's group. The dead channel closed below is the reap;
// the stranger standing in for the shell's pid is the reuse.
func TestShellProc_KillSkipsGroupKillAfterExit(t *testing.T) {
	parallel(t)
	stranger := spawnGroupLeader(t)

	p := &shellProc{cmd: stranger, dead: make(chan struct{})}
	close(p.dead)

	p.kill()

	if !running(stranger.Process.Pid) {
		t.Fatalf("kill signalled the reused pgid %d after the shell was reaped", stranger.Process.Pid)
	}
	testwait.Never(t, fmt.Sprintf("reused pgid %d killed by kill after reap", stranger.Process.Pid), 200*time.Millisecond, func() bool {
		return !running(stranger.Process.Pid)
	})
}

// The skip is only post-reap: while the shell is unreaped, kill still takes
// down its group, or a command it was running would be orphaned.
func TestShellProc_KillKillsGroupWhileAlive(t *testing.T) {
	parallel(t)
	cmd := spawnGroupLeader(t)

	p := &shellProc{cmd: cmd, dead: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		p.state = cmd.ProcessState
		close(p.dead)
	}()

	p.kill()

	if !testwait.Eventually(t, func() bool { return !running(cmd.Process.Pid) }) {
		t.Fatalf("kill left group leader %d running while the shell was alive", cmd.Process.Pid)
	}
}
