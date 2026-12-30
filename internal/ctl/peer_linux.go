package ctl

import "golang.org/x/sys/unix"

// PeerPID is the pid of a unix socket's peer, from SO_PEERCRED.
func PeerPID(fd int) (int, error) {
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, err
	}
	return int(cred.Pid), nil
}
