package ctl

import (
	"net"
	"os"
	"strconv"
)

// ConnPID is c's peer's pid, from the kernel (PeerPID); 0 when c is not a
// unix socket or the kernel does not say.
func ConnPID(c net.Conn) int {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0
	}
	pid := 0
	_ = raw.Control(func(fd uintptr) { pid, _ = PeerPID(int(fd)) })
	return pid
}

// OtherMountNS reports whether pid runs in another mount namespace than
// this process: a container, whose socket is a bind mount of the host's.
// false when either link does not read: no /proc (another OS), or pid
// gone or not readable.
func OtherMountNS(pid int) bool {
	self, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil {
		return false
	}
	peer, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/ns/mnt")
	return err == nil && peer != self
}
