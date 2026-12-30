package dund

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// A proposal is the person's to answer (plansvc propose.go): dund refuses
// an answer to one from a client that runs inside a session, a process
// with a session's control in its environment (DUN_SESSION_TOKEN, which
// dun's engine and dun-acp give the agents' tools), or one descended from
// such a process: `dun` or a socket client started from the agent's own
// shell. The desk answers through dun-acp, and the TUI from the person's
// terminal, neither inside a session.

// errInSession is an answer to a proposal from inside a session.
var errInSession = errors.New("an approval is the person's (the desk, an ACP client, the TUI), not from inside a session")

// sessionEnvKeys mark a process run for a session.
var sessionEnvKeys = [][]byte{[]byte("DUN_SESSION_TOKEN="), []byte("DUN_CTL=")}

// procRoot is /proc (tests point it elsewhere).
var procRoot = "/proc"

// inSession reports whether pid, or a process it descends from, runs for
// a session: one of dund's engines, or a process with sessionEnvKeys in
// its environment. A session's container reaches no dund socket
// (harness DockerExec shadows them): its calls come through its engine,
// as that session. It fails closed: a process of this uid in the ancestry
// whose environment cannot be read counts as in a session, with the pid
// in dund's log. A tool can make its own environ unreadable
// (PR_SET_DUMPABLE 0) and would otherwise read as the person. The walk
// ends, not in a session, at another uid's process (a login, sshd: a
// tool cannot become another uid), at this uid's service manager
// (userManager: `systemd --user`, whose environ is never readable: a
// gateway or a terminal it starts is the person's), at pid 1, and where
// /proc is absent (another OS).
func (s *Service) inSession(pid int) bool {
	engines := map[int]bool{}
	for _, x := range s.all() {
		x.mu.Lock()
		eng := x.eng
		x.mu.Unlock()
		if p, ok := eng.(pider); ok && p.PID() > 0 {
			engines[p.PID()] = true
		}
	}
	in, why := inSessionWalk(pid, engines)
	if why != "" {
		log.Printf("dund: caller pid %d: %s: taken as inside a session", pid, why)
	}
	return in
}

// inSessionWalk is inSession's walk from pid; why is set when it failed
// closed.
func inSessionWalk(pid int, engines map[int]bool) (in bool, why string) {
	if _, err := os.Stat(procRoot); err != nil {
		return false, "" // no /proc here: it cannot tell
	}
	uid := os.Getuid()
	for i := 0; pid > 1 && i < 64; i++ {
		if engines[pid] {
			return true, ""
		}
		if u, ok := procUID(pid); ok && u != uid {
			return false, "" // another user's process: no session runs as it
		}
		if userManager(pid, uid) {
			return false, "" // this uid's service manager: the person's units and logins start under it
		}
		env, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/environ")
		if err != nil {
			return true, fmt.Sprintf("the environment of pid %d, in its ancestry, cannot be read (%v)", pid, err)
		}
		for _, kv := range bytes.Split(env, []byte{0}) {
			for _, k := range sessionEnvKeys {
				if bytes.HasPrefix(kv, k) && len(kv) > len(k) {
					return true, ""
				}
			}
		}
		pid = parentPID(pid)
	}
	return false, ""
}

// procUID is pid's real uid, from /proc/<pid>/status (readable whoever
// owns the process, and whether or not it is dumpable); ok false when it
// does not read.
func procUID(pid int) (uid int, ok bool) {
	b, err := os.ReadFile(procRoot + "/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, found := strings.CutPrefix(line, "Uid:"); found {
			f := strings.Fields(rest)
			if len(f) == 0 {
				return 0, false
			}
			u, err := strconv.Atoi(f[0])
			return u, err == nil
		}
	}
	return 0, false
}

// userManager reports whether pid is uid's service manager, the
// `systemd --user` that pid 1 starts as user@<uid>.service. systemd makes
// it non-dumpable, so its environ never reads: without this every unit and
// desktop program of the person's (dun-acp as a user unit, a terminal)
// would read as inside a session. It is told by more than its name: its
// parent is pid 1, its cgroup is user@<uid>.service's init.scope, and its
// exe is a root-owned file named systemd, started with --user. The exe
// link of a non-dumpable process does not read either; then its
// command line's first word is that file. A same-uid process can fake
// these (systemd-run --user starts one under the real manager anyway): a
// same-uid gap, isolation's to close (docs/security.md).
func userManager(pid, uid int) bool {
	dir := procRoot + "/" + strconv.Itoa(pid)
	if parentPID(pid) != 1 {
		return false
	}
	cg, err := os.ReadFile(dir + "/cgroup")
	want := "/user.slice/user-" + strconv.Itoa(uid) + ".slice/user@" + strconv.Itoa(uid) + ".service/init.scope"
	if err != nil || !slices.ContainsFunc(strings.Split(strings.TrimSpace(string(cg)), "\n"), func(l string) bool {
		f := strings.SplitN(l, ":", 3) // id:controllers:path
		return len(f) == 3 && f[2] == want
	}) {
		return false
	}
	cmd, err := os.ReadFile(dir + "/cmdline")
	if err != nil {
		return false
	}
	args := strings.Split(strings.TrimRight(string(cmd), "\x00"), "\x00")
	if !slices.Contains(args[1:], "--user") {
		return false
	}
	exe, err := os.Readlink(dir + "/exe")
	if err != nil {
		exe = args[0] // non-dumpable: its exe link does not read
	}
	return filepath.IsAbs(exe) && filepath.Base(exe) == "systemd" && rootOwned(exe)
}

// rootOwned reports whether path is a regular file root owns (tests
// replace it).
var rootOwned = func(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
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
