package acpgw

import (
	"crypto/rand"
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// checkPeer refuses a unix socket peer whose uid is not uid (SO_PEERCRED),
// as dund's sockets do.
func checkPeer(c net.Conn, uid uint32) error {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("not a unix socket")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return err
	}
	var got uint32
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		var cred *unix.Ucred
		cred, cerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if cred != nil {
			got = cred.Uid
		}
	}); err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	if got != uid {
		return fmt.Errorf("peer uid %d is not the gateway's", got)
	}
	return nil
}

func randRead(b []byte) (int, error) { return rand.Read(b) }
