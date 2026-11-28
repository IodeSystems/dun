package harness

import (
	"net"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// peerInOtherMountNS reports whether c's peer (SO_PEERCRED's pid) runs in
// another mount namespace than dun: a container, whose socket is a
// bind mount of dun's. false when it cannot tell (the token decides).
func peerInOtherMountNS(c net.Conn) bool {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	var cred *unix.Ucred
	_ = raw.Control(func(fd uintptr) { cred, err = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	if err != nil || cred == nil || cred.Pid <= 0 {
		return false
	}
	self, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil {
		return false
	}
	peer, err := os.Readlink("/proc/" + strconv.Itoa(int(cred.Pid)) + "/ns/mnt")
	return err == nil && peer != self
}
