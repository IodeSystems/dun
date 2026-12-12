package main

import (
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// procStart is when this process started: sysctl kern.proc.pid's start
// time, to the microsecond.
func procStart(now time.Time) (time.Time, bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", os.Getpid())
	if err != nil {
		return time.Time{}, false
	}
	t := k.Proc.P_starttime
	st := time.Unix(int64(t.Sec), int64(t.Usec)*1000)
	if age := now.Sub(st); age < 0 || age > time.Minute {
		return time.Time{}, false
	}
	return st, true
}
