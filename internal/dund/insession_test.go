package dund

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// inSession fails closed: a process of this uid in the caller's ancestry
// whose environment cannot be read (a tool that made itself non-dumpable)
// reads as inside a session. Another uid's process (sshd, a login) ends
// the walk, so the person's own terminal and desk are still the person's.
func TestInSessionFailsClosed(t *testing.T) {
	me := strconv.Itoa(os.Getuid())
	proc := t.TempDir()
	mk := func(pid, ppid, uid string, env *string) {
		dir := filepath.Join(proc, pid)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "stat"), []byte(pid+" (x) S "+ppid+" 0"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "status"), []byte("Name:\tx\nUid:\t"+uid+"\t"+uid+"\t"+uid+"\t"+uid+"\n"), 0o644)
		if env != nil {
			_ = os.WriteFile(filepath.Join(dir, "environ"), []byte(*env), 0o600)
		}
	}
	plain := "PATH=/bin\x00"
	mk("10", "1", "0", nil)    // sshd: root's, its environ unread
	mk("11", "10", me, &plain) // the person's shell under it
	mk("12", "11", me, &plain) // the person's dunctl: accepted
	mk("20", "1", me, &plain)  // a terminal emulator
	mk("21", "20", me, &plain) // the person's client: accepted
	mk("30", "1", me, &plain)  // an engine of dund's
	mk("31", "30", me, &plain) // its tool: in a session
	mk("40", "1", me, &plain)  //
	mk("41", "40", me, &plain) // made itself non-dumpable: its environ unreadable
	mk("42", "41", me, &plain) // the caller under it: refused
	mk("50", "1", me, nil)     // no environ at all
	mk("51", "50", me, &plain) // the caller under it: refused
	if err := os.Chmod(filepath.Join(proc, "41", "environ"), 0); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() == 0 {
		t.Skip("root reads a mode-0 file")
	}
	old := procRoot
	procRoot = proc
	t.Cleanup(func() { procRoot = old })
	engines := map[int]bool{30: true}
	for _, c := range []struct {
		pid  int
		in   bool
		fail string // the pid the reason names ("": none)
	}{
		{12, false, ""},
		{21, false, ""},
		{31, true, ""},
		{42, true, "pid 41,"},
		{51, true, "pid 50,"},
	} {
		in, why := inSessionWalk(c.pid, engines)
		if in != c.in || (why == "") != (c.fail == "") || !strings.Contains(why, c.fail) {
			t.Errorf("pid %d: in %v, why %q", c.pid, in, why)
		}
	}
	// No /proc at all (another OS): it cannot tell.
	procRoot = filepath.Join(proc, "absent")
	if in, _ := inSessionWalk(42, engines); in {
		t.Error("with no /proc, a caller was taken as in a session")
	}
}

// The walk ends at this uid's service manager (`systemd --user`), whose
// environ never reads: the person's gateway as a user unit (Carl's
// dun-acp-beta.service) and the programs of their desktop are the
// person's, and approve. A process that only looks like it (a name, a
// cgroup, a flag, an exe it does not have) still fails closed.
func TestInSessionEndsAtTheUserManager(t *testing.T) {
	me := os.Getuid()
	uid := strconv.Itoa(me)
	scope := "0::/user.slice/user-" + uid + ".slice/user@" + uid + ".service/init.scope\n"
	app := "0::/user.slice/user-" + uid + ".slice/user@" + uid + ".service/app.slice/dun-acp-beta.service\n"
	proc := t.TempDir()
	mk := func(pid, ppid, cgroup, cmdline string, env bool) {
		dir := filepath.Join(proc, pid)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "stat"), []byte(pid+" (systemd) S "+ppid+" 0"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "status"), []byte("Name:\tsystemd\nUid:\t"+uid+"\t"+uid+"\t"+uid+"\t"+uid+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "cgroup"), []byte(cgroup), 0o644)
		_ = os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644)
		if env {
			_ = os.WriteFile(filepath.Join(dir, "environ"), []byte("PATH=/bin\x00"), 0o600)
		}
	}
	manager := "/usr/lib/systemd/systemd\x00--user\x00"
	mk("60", "1", scope, manager, false)                         // the user manager: its environ unread
	mk("61", "60", app, "/usr/bin/dun-acp\x00", true)            // the gateway, a user unit: approves
	mk("70", "1", app, manager, false)                           // the manager's words, a unit's cgroup
	mk("71", "70", app, "x\x00", true)                           //
	mk("80", "1", scope, "/usr/lib/systemd/systemd\x00", false)  // no --user
	mk("81", "80", app, "x\x00", true)                           //
	mk("90", "1", scope, "/home/u/systemd\x00--user\x00", false) // its exe not root's
	mk("91", "90", app, "x\x00", true)                           //
	mk("95", "61", scope, manager, false)                        // its parent not pid 1
	mk("96", "95", app, "x\x00", true)                           //
	old, oldRoot := procRoot, rootOwned
	procRoot = proc
	rootOwned = func(p string) bool { return p == "/usr/lib/systemd/systemd" }
	t.Cleanup(func() { procRoot, rootOwned = old, oldRoot })
	for _, c := range []struct {
		pid int
		in  bool
	}{{61, false}, {71, true}, {81, true}, {91, true}, {96, true}} {
		if in, why := inSessionWalk(c.pid, nil); in != c.in {
			t.Errorf("pid %d: in %v (%s)", c.pid, in, why)
		}
	}

	// The gateway's approval of a proposal, end to end.
	sp := &fakeSpawner{}
	svc, err := New(t.TempDir(), sp)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	ws := t.TempDir()
	a1, _ := svc.Create(alice, ws, nil, "")
	from, _ := svc.Get(alice, a1)
	writePlan(t, ws, a1, "blocked")
	id := askOn(t, svc, from, proto.StepAsk{Step: "1", Kind: proto.AskApprove, Question: "reply in #eng", Use: "reply in #eng", Artifacts: []proto.Artifact{{Name: "reply", Text: "hi"}}})
	yes := true
	if _, err := svc.PlanAnswerFrom(alice, 71, proto.PlanAnswer{ID: id, Approve: &yes}); !errors.Is(err, errInSession) {
		t.Fatalf("under a look-alike: %v", err)
	}
	if _, err := svc.PlanAnswerFrom(alice, 61, proto.PlanAnswer{ID: id, Approve: &yes}); err != nil {
		t.Fatalf("the gateway under the user manager: %v", err)
	}
}
