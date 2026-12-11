//go:build !linux

package acpgw

import "syscall"

// dieWithParent: only Linux can have the kernel kill a child when its
// parent dies. Elsewhere Server.Close kills them, and a shell's pty hangs
// up when the gateway's end of it closes with the gateway.
func dieWithParent(*syscall.SysProcAttr) {}
