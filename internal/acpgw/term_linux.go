package acpgw

import "syscall"

// dieWithParent has the kernel kill a's process when the gateway dies,
// even by SIGKILL, so no command outlives it.
func dieWithParent(a *syscall.SysProcAttr) { a.Pdeathsig = syscall.SIGKILL }
