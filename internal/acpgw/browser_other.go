//go:build !linux

package acpgw

import "syscall"

// browserSysProcAttr puts the browser in its own process group, killed as
// one when the gateway closes.
func browserSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}
