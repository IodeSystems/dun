package dund

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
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
