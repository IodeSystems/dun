package ctl

import "golang.org/x/sys/unix"

// PeerPID is the pid of a unix socket's peer, from LOCAL_PEERPID.
func PeerPID(fd int) (int, error) {
	return unix.GetsockoptInt(fd, unix.SOL_LOCAL, unix.LOCAL_PEERPID)
}
