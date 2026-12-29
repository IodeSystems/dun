package harness

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
)

// ErrSessionOpen: another engine runs on the session (LockSession).
var ErrSessionOpen = errors.New("open in another engine")

// LockSession takes the session's engine lock, a flock on "<id>.lock"
// beside sessionFile, for the process's life: shared for an `--engine`
// (dund's engines; two of them overlap in a restart's handoff), exclusive
// for a standalone `dun -p`. Taken by neither while the other holds it:
// ErrSessionOpen. Two writers on one transcript interleave their turns.
// The kernel drops the lock when the process ends, so a crash leaves none.
// An engine older than the lock takes none, and is not seen.
func LockSession(sessionFile string, exclusive bool) error {
	path := strings.TrimSuffix(sessionFile, ".jsonl") + ".lock"
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("session lock %s: %w", path, err)
	}
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	if err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return ErrSessionOpen
		}
		return fmt.Errorf("session lock %s: %w", path, err)
	}
	sessionLocks = append(sessionLocks, f) // held until exit
	return nil
}

// sessionLocks are the lock files LockSession holds open.
var sessionLocks []*os.File
