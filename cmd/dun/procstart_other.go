//go:build !linux && !darwin

package main

import "time"

// procStart: not known here; the startup timing starts at main's package
// init instead.
func procStart(time.Time) (time.Time, bool) { return time.Time{}, false }
