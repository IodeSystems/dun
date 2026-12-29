package dund

import (
	"bytes"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
)

// A proposal is the person's to answer (plansvc propose.go): dund refuses
// an answer to one from a client that runs inside a session, a process
// with a session's control in its environment (DUN_SESSION_TOKEN, which
// dun's engine and dun-acp give the agents' tools), or one descended from
// such a process: `dun` or a socket client started from the agent's own
// shell. The desk answers through dun-acp, and the TUI from the person's
// terminal, neither inside a session.

// errInSession is an answer to a proposal from inside a session.
var errInSession = errors.New("a proposal is answered by the person (the desk, an ACP client, the TUI), not from inside a session")

// sessionEnvKeys mark a process run for a session.
var sessionEnvKeys = [][]byte{[]byte("DUN_SESSION_TOKEN="), []byte("DUN_CTL=")}

// connPID is c's peer's pid (0 when the kernel does not say).
func connPID(c net.Conn) int {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0
	}
	pid := 0
	_ = raw.Control(func(fd uintptr) { pid, _ = peerPID(int(fd)) })
	return pid
}

// procRoot is /proc (tests point it elsewhere).
var procRoot = "/proc"

// inSession reports whether pid, or a process it descends from, runs for
// a session (sessionEnvKeys in its environment). Where /proc does not
// tell (another OS), it reports false.
func inSession(pid int) bool {
	for i := 0; pid > 1 && i < 64; i++ {
		env, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/environ")
		if err != nil {
			return false
		}
		for _, kv := range bytes.Split(env, []byte{0}) {
			for _, k := range sessionEnvKeys {
				if bytes.HasPrefix(kv, k) && len(kv) > len(k) {
					return true
				}
			}
		}
		pid = parentPID(pid)
	}
	return false
}

// parentPID is pid's parent, from /proc/<pid>/stat (0 when it does not
// read).
func parentPID(pid int) int {
	b, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')') // the name may hold spaces and parens
	if i < 0 {
		return 0
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 2 {
		return 0
	}
	p, _ := strconv.Atoi(f[1])
	return p
}

// procEnv is name's value in pid's environment, from /proc ("" when unset
// or unread).
func procEnv(pid int, name string) string {
	env, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return ""
	}
	k := []byte(name + "=")
	for _, kv := range bytes.Split(env, []byte{0}) {
		if bytes.HasPrefix(kv, k) {
			return string(kv[len(k):])
		}
	}
	return ""
}
