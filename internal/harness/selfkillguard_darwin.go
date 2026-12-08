//go:build darwin

package harness

import (
	"bytes"
	"encoding/binary"
	"strings"

	"golang.org/x/sys/unix"
)

// procEntry reads the process from sysctl, as ps does, without running ps:
// kern.proc.pid's kinfo_proc for the parent (e_ppid) and the name (p_comm,
// what killall and pkill match without -f), and kern.procargs2 for the
// argv. macOS has no /proc, so the guard read no ancestors there and
// protected nothing (Carl, 2026-12-07; i_1m8nb840a2z2kcf4j8r2ez).
//
// kern.procargs2 is refused for another user's process (launchd, sshd,
// login when not root): its cmdline is then "", and its name still counts.
func procEntry(pid int) (ppid int, name, cmdline string, ok bool) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || int(k.Proc.P_pid) != pid {
		return 0, "", "", false
	}
	comm := k.Proc.P_comm[:]
	if i := bytes.IndexByte(comm, 0); i >= 0 {
		comm = comm[:i]
	}
	return int(k.Eproc.Ppid), string(comm), strings.Join(procArgv(pid), "\x00"), true
}

// procArgv is the argv from kern.procargs2: argc (a 32-bit int), the exec
// path, NUL padding, then argc NUL-ended arguments (then the environment,
// which is not read).
func procArgv(pid int) []string {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(b) < 4 {
		return nil
	}
	argc := int(binary.LittleEndian.Uint32(b[:4]))
	b = b[4:]
	i := bytes.IndexByte(b, 0)
	if i < 0 {
		return nil
	}
	b = b[i:]
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	var argv []string
	for len(argv) < argc && len(b) > 0 {
		j := bytes.IndexByte(b, 0)
		if j < 0 {
			argv = append(argv, string(b))
			break
		}
		argv = append(argv, string(b[:j]))
		b = b[j+1:]
	}
	return argv
}
