package acpgw

import "syscall"

// browserSysProcAttr puts the browser in its own process group (killed as
// one) and kills it if the gateway dies without closing it.
func browserSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
