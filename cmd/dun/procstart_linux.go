package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

// procStart is when this process started, to 10ms: /proc/self/stat's start
// (clock ticks after boot, at the usual 100 a second) against
// /proc/uptime's seconds since boot (btime is whole seconds, too coarse
// for a startup timing).
func procStart(now time.Time) (time.Time, bool) {
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return time.Time{}, false
	}
	i := strings.LastIndexByte(string(b), ')')
	if i < 0 {
		return time.Time{}, false
	}
	f := strings.Fields(string(b[i+1:]))
	if len(f) < 20 { // starttime is field 22: the 20th after the name
		return time.Time{}, false
	}
	ticks, err := strconv.ParseInt(f[19], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	u, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return time.Time{}, false
	}
	uf := strings.Fields(string(u))
	if len(uf) == 0 {
		return time.Time{}, false
	}
	up, err := strconv.ParseFloat(uf[0], 64)
	if err != nil {
		return time.Time{}, false
	}
	age := time.Duration(up*float64(time.Second)) - time.Duration(ticks)*10*time.Millisecond
	if age < 0 || age > time.Minute {
		return time.Time{}, false
	}
	return now.Add(-age), true
}
