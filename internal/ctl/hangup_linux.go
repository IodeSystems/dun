package ctl

import (
	"context"
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// waitHangup returns when c's peer has closed its end fully (POLLHUP), or
// ctx ends. After a read's EOF it tells a half-close (shutdown SHUT_WR:
// POLLRDHUP alone, the client still reads the reply) from a close.
func waitHangup(ctx context.Context, c net.Conn) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return
	}
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		hup := false
		cerr := raw.Control(func(fd uintptr) {
			fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			if n, err := unix.Poll(fds, 0); err == nil && n > 0 {
				hup = fds[0].Revents&(unix.POLLHUP|unix.POLLERR|unix.POLLNVAL) != 0
			}
		})
		if cerr != nil || hup {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
