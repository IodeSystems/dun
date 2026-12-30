//go:build !linux && !darwin

package ctl

import (
	"errors"
	"runtime"
)

// PeerPID has no implementation here.
func PeerPID(int) (int, error) {
	return 0, errors.New("peer credentials are not supported on " + runtime.GOOS)
}
