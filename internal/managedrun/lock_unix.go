//go:build unix

package managedrun

import (
	"os"
	"syscall"
)

func holdShared(path string) func() {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return func() {}
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil {
		f.Close()
		return func() {}
	}
	return func() { f.Close() }
}

func tryExclusive(path string) (bool, func()) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return false, func() {} // never held: no one made the file
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		// EWOULDBLOCK: a holder. Any other error keeps the folder too:
		// removing one a process may run is the harm to avoid.
		f.Close()
		return true, func() {}
	}
	return false, func() { f.Close() }
}
