package dundcli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iodesystems/dun/internal/dund"
)

// The pidfile is locked (flock) by the dund that owns the home, for as long
// as it runs: the kernel lets go of the lock when the process dies, zombie
// or not, so "a dund owns this home" is "the lock is held", not "a process
// with that pid exists". kill(pid, 0) alone (as before) answered yes for a
// zombie nobody had reaped and for any process that reused the pid, and
// every later `dund serve` refused with "already running" (Carl's Mac,
// 2026-12-11). A pidfile nobody locks is still honoured when it names a
// live, non-zombie dund process: a dund of an older build holds no lock.

// pidLock is this process's lock on its pidfile, held until it exits (and
// across an in-place re-exec: keepPidLockForExec).
var pidLock *os.File

// pidLockFD names the descriptor a re-exec'd dund inherits its lock on.
const pidLockFD = "DUND_PIDLOCK_FD"

// claimWait is how long a claim retries a lock held for a moment: a reader
// (pidAlive) takes a shared lock to test it.
var claimWait = time.Second

// claimPidfile makes this process the home's dund: the pidfile locked and
// naming it. It refuses while another dund owns the home, saying whether
// that one answers at sock.
func claimPidfile(path, sock string) error {
	if f := inheritedPidLock(path); f != nil {
		pidLock = f
		return writePid(f)
	}
	for start := time.Now(); ; {
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return fmt.Errorf("pidfile %s: %w", path, err)
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err != nil {
			f.Close()
			if !errors.Is(err, syscall.EWOULDBLOCK) {
				return fmt.Errorf("lock %s: %w", path, err)
			}
			if time.Since(start) < claimWait {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			pid, _ := readPid(path)
			return alreadyRunning(pid, path, sock)
		}
		// The file locked must still be the one at path: one a stopping
		// dund removed after this opened it is no claim.
		if !lockedIsPath(f, path) {
			f.Close()
			continue
		}
		// An older build's dund holds no lock: its pid still counts.
		if pid, ok := readPid(path); ok && pid != os.Getpid() && legacyAlive(pid) {
			f.Close()
			return alreadyRunning(pid, path, sock)
		}
		if err := writePid(f); err != nil {
			f.Close()
			return err
		}
		pidLock = f
		return nil
	}
}

// releasePidfile removes the pidfile, when it is still this dund's.
func releasePidfile(path string) {
	if pidLock == nil {
		return
	}
	if lockedIsPath(pidLock, path) {
		_ = os.Remove(path)
	}
	pidLock.Close()
	pidLock = nil
}

// keepPidLockForExec hands the lock to the image an in-place re-exec
// starts: its descriptor stays open across exec and the environment names
// it. Without it the lock went at the exec, and a client in that moment
// started a second dund.
func keepPidLockForExec() {
	if pidLock == nil {
		return
	}
	fd := pidLock.Fd()
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_SETFD, 0); e != 0 {
		return
	}
	os.Setenv(pidLockFD, strconv.Itoa(int(fd)))
}

// inheritedPidLock is the lock a re-exec'd dund was handed, when it is a
// lock on path.
func inheritedPidLock(path string) *os.File {
	v := os.Getenv(pidLockFD)
	if v == "" {
		return nil
	}
	os.Unsetenv(pidLockFD)
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return nil
	}
	syscall.CloseOnExec(fd)
	f := os.NewFile(uintptr(fd), path)
	if f == nil || !lockedIsPath(f, path) || syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return nil
	}
	return f
}

func writePid(f *os.File) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	_, err := f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	return err
}

func lockedIsPath(f *os.File, path string) bool {
	a, err1 := f.Stat()
	b, err2 := os.Stat(path)
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

func readPid(path string) (int, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

// pidAlive is the pid a pidfile names and whether a dund owns the home: the
// pidfile's lock is held, or (an older build's dund) it names a live dund
// process.
func pidAlive(path string) (int, bool) {
	pid, ok := readPid(path)
	if !ok {
		return 0, false
	}
	switch lockHeld(path) {
	case lockOn:
		return pid, true
	case lockOff:
		return pid, legacyAlive(pid)
	}
	return pid, syscall.Kill(pid, 0) == nil // cannot tell: as before
}

type lockState int

const (
	lockUnknown lockState = iota
	lockOn
	lockOff
)

func lockHeld(path string) lockState {
	f, err := os.Open(path)
	if err != nil {
		return lockUnknown
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	switch {
	case err == nil:
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return lockOff
	case errors.Is(err, syscall.EWOULDBLOCK):
		return lockOn
	}
	return lockUnknown
}

// legacyAlive: pid is a live process, not a zombie, whose command is a dund
// serve. What cannot be read is taken as alive (kill(pid, 0) decides), so
// nothing running is taken for gone.
func legacyAlive(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	state, argv, ok := procState(pid)
	if !ok {
		return true
	}
	if strings.HasPrefix(state, "Z") {
		return false
	}
	return looksLikeDund(argv)
}

// looksLikeDund: `dun dund serve …` or the standalone `dund serve …`.
func looksLikeDund(argv []string) bool {
	serve, dundWord := false, false
	for i, a := range argv {
		if a == "serve" {
			serve = true
		}
		if a == "dund" || i == 0 && strings.HasPrefix(filepath.Base(a), "dund") {
			dundWord = true
		}
	}
	return serve && dundWord
}

// procState is a process's state letter(s) and command line.
var procState = func(pid int) (state string, argv []string, ok bool) {
	if runtime.GOOS == "linux" {
		st, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return "", nil, false
		}
		s := string(st)
		i := strings.LastIndexByte(s, ')')
		if i < 0 || i+2 >= len(s) {
			return "", nil, false
		}
		state = s[i+2 : i+3]
		cl, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
		if err != nil {
			return "", nil, false
		}
		return state, strings.Split(strings.TrimRight(string(cl), "\x00"), "\x00"), true
	}
	out, err := exec.Command("ps", "-o", "stat=", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return "", nil, false
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return "", nil, false
	}
	return f[0], f[1:], true
}

// alreadyRunning is the refusal of a second dund: whether the one running
// answers, and what to do when it does not.
func alreadyRunning(pid int, path, sock string) error {
	r, err := dund.ProbeHello(sock, 2*time.Second)
	if err == nil {
		build := r.Version
		if build == "" {
			build = "unknown"
		}
		return fmt.Errorf("already running (pid %d, %s), answering at %s (build %s)", pid, path, sock, build)
	}
	return fmt.Errorf("already running (pid %d, %s) but not answering at %s (%v): it is wedged — its watchdog ends it within %s of the hang, "+
		"with every goroutine's stack in its log; or kill -QUIT %d (the stacks go to its log), then start dund again; dun doctor says more",
		pid, path, sock, err, dund.WatchLimit, pid)
}
