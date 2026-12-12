//go:build unix

package dundcli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/testwait"
)

// resetPidLock forgets this process's claim, as a new process would start.
func resetPidLock(t *testing.T) {
	t.Helper()
	old := claimWait
	claimWait = 50 * time.Millisecond
	t.Cleanup(func() { claimWait = old })
	if pidLock != nil {
		pidLock.Close()
		pidLock = nil
	}
	t.Cleanup(func() {
		if pidLock != nil {
			pidLock.Close()
			pidLock = nil
		}
	})
}

// holdLock locks pf the way a running dund does, from another open file
// (flock locks conflict across open files, in one process too).
func holdLock(t *testing.T, pf string, pid int) *os.File {
	t.Helper()
	f, err := os.OpenFile(pf, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pf, []byte(strconv.Itoa(pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// One dund per home: claimPidfile refuses a second start while a dund holds
// the pidfile's lock, says the running one does not answer when it does
// not, and leaves its file untouched. A pidfile nobody locks is replaced.
func TestClaimPidfileOnePerHome(t *testing.T) {
	resetPidLock(t)
	home := t.TempDir()
	l := &loader{home: home}
	pf := l.pidfile()
	sock := filepath.Join(home, "none.sock") // nothing answers

	live := os.Getppid()
	held := holdLock(t, pf, live)
	if pid, alive := pidAlive(pf); !alive || pid != live {
		t.Fatalf("a held lock reads as pid %d alive=%v", pid, alive)
	}
	err := claimPidfile(pf, sock)
	if err == nil {
		t.Fatal("second start was not refused: the live instance owns the home")
	}
	if !strings.Contains(err.Error(), "already running") || !strings.Contains(err.Error(), "not answering") ||
		!strings.Contains(err.Error(), strconv.Itoa(live)) {
		t.Fatalf("refusal does not say the live pid does not answer: %v", err)
	}
	if b, _ := os.ReadFile(pf); strings.TrimSpace(string(b)) != strconv.Itoa(live) {
		t.Fatalf("the running instance's pidfile was changed: %q", b)
	}

	// Its process ends (the kernel drops the lock): replaced.
	held.Close()
	if err := claimPidfile(pf, sock); err != nil {
		t.Fatalf("a pidfile nobody locks was not replaced: %v", err)
	}
	if b, _ := os.ReadFile(pf); strings.TrimSpace(string(b)) != strconv.Itoa(os.Getpid()) {
		t.Fatalf("the pidfile does not name this process after the claim: %q", b)
	}
	if _, alive := pidAlive(pf); !alive {
		t.Fatal("the claimed pidfile does not read as alive")
	}
	releasePidfile(pf)
	if _, err := os.Stat(pf); !os.IsNotExist(err) {
		t.Fatalf("release left the pidfile: %v", err)
	}
}

// A pidfile no lock holds, naming a process that exists but is no dund (a
// reused pid) or is a zombie, is stale: kill(pid, 0) alone took both for a
// running dund, and every start refused (Carl's Mac, 2026-12-11).
func TestPidfileReusedOrZombiePid(t *testing.T) {
	resetPidLock(t)
	home := t.TempDir()
	pf := filepath.Join(home, "dund.pid")
	sock := filepath.Join(home, "none.sock")

	// A live process that is not a dund: this test's parent.
	other := os.Getppid()
	if err := os.WriteFile(pf, []byte(strconv.Itoa(other)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, alive := pidAlive(pf); alive {
		t.Fatal("a reused pid (not a dund) reads as a running dund")
	}
	if err := claimPidfile(pf, sock); err != nil {
		t.Fatalf("a reused pid blocked the start: %v", err)
	}
	releasePidfile(pf)

	// A zombie: a child that exited and is not reaped yet.
	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	zpid := cmd.Process.Pid
	defer cmd.Wait()
	// Not reaped until the deferred Wait: a zombie meanwhile.
	testwait.Until(t, "the child is a zombie", 10*time.Second, func() bool {
		st, _, ok := procState(zpid)
		return ok && strings.HasPrefix(st, "Z")
	})
	if err := os.WriteFile(pf, []byte(strconv.Itoa(zpid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if syscall.Kill(zpid, 0) != nil {
		t.Skip("the zombie is gone already")
	}
	if _, alive := pidAlive(pf); alive {
		t.Fatal("a zombie reads as a running dund")
	}
	if err := claimPidfile(pf, sock); err != nil {
		t.Fatalf("a zombie blocked the start: %v", err)
	}
	releasePidfile(pf)
}

// A dund of an older build holds no lock: a pidfile naming a live dund
// process still refuses the start.
func TestPidfileOlderDundWithoutLock(t *testing.T) {
	resetPidLock(t)
	old := procState
	t.Cleanup(func() { procState = old })
	other := os.Getppid()
	procState = func(pid int) (string, []string, bool) {
		if pid == other {
			return "S", []string{"/usr/local/bin/dun", "dund", "serve", "--dun", "/usr/local/bin/dun"}, true
		}
		return old(pid)
	}
	home := t.TempDir()
	pf := filepath.Join(home, "dund.pid")
	if err := os.WriteFile(pf, []byte(strconv.Itoa(other)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, alive := pidAlive(pf); !alive {
		t.Fatal("an older build's dund (no lock) reads as gone")
	}
	if err := claimPidfile(pf, filepath.Join(home, "none.sock")); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("an older build's dund did not refuse the start: %v", err)
	}
}

func TestLooksLikeDund(t *testing.T) {
	for argv, want := range map[string]bool{
		"/x/dun dund serve --dun /x/dun": true,
		"/x/dund serve":                  true,
		"/x/dun --engine --resume abc":   false,
		"/usr/bin/go test ./...":         false,
		"/x/dun dund status":             false,
	} {
		if got := looksLikeDund(strings.Fields(argv)); got != want {
			t.Errorf("%q: %v, want %v", argv, got, want)
		}
	}
}
