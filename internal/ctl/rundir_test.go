package ctl

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// shortTmp is a temp dir with a short path, for socket paths under
// MaxSockPath: t.TempDir is under a dir named for the test.
func shortTmp(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "ctlr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

// Each private dir is made 0700; one made first by anyone else, writable
// by others, or a link is refused with the reason, never used: the roots,
// and every dir dun makes under TmpRoot (TmpDir's names, the session dir,
// the socket dir).
func TestPrivateDir_RefusesWhatIsNotPrivate(t *testing.T) {
	x := shortTmp(t)
	t.Setenv("TMPDIR", x)
	t.Setenv("XDG_RUNTIME_DIR", "")
	root := TmpRoot()
	d, err := TmpDir()
	if err != nil || d != root || root != filepath.Join(x, "dun-"+strconv.Itoa(os.Getuid())) {
		t.Fatalf("%s %v", d, err)
	}
	if fi, _ := os.Lstat(d); fi.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", fi.Mode())
	}
	const id = "20261229-101500"
	subs := map[string]func() (string, error){
		"jobs":   func() (string, error) { return TmpDir("jobs", id) },
		"plans":  func() (string, error) { return TmpDir("plans") },
		"bg":     func() (string, error) { return TmpDir("bg") },
		"mcp":    func() (string, error) { return TmpDir("mcp") },
		"stdin":  func() (string, error) { return TmpDir("stdin") },
		"acp":    func() (string, error) { return TmpDir("acp", "bin") }, // and acp/instructions, the gateway's
		id:       func() (string, error) { return OpenSessionDir(id) },
		"socket": func() (string, error) { return MkSockDir(id + "x") },
	}
	for name, mk := range subs {
		pre := filepath.Join(root, name)
		if name == "socket" {
			pre = SockDir(id + "x")
		}
		if err := os.Mkdir(pre, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(pre, 0o777); err != nil { // past the umask
			t.Fatal(err)
		}
		if _, err := mk(); err == nil || !strings.Contains(err.Error(), "not 0700") {
			t.Errorf("%s: a pre-made 0777 dir: %v", name, err)
		}
		if err := os.Remove(pre); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(x, pre); err != nil {
			t.Fatal(err)
		}
		if _, err := mk(); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Errorf("%s: a pre-made link: %v", name, err)
		}
		if err := os.Remove(pre); err != nil {
			t.Fatal(err)
		}
	}
	// The root itself, world-writable as a pre-made /tmp/dun-<uid> would be:
	// nothing is made in it.
	if err := os.Chmod(root, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := TmpDir("jobs", "y"); err == nil || !strings.Contains(err.Error(), "not 0700") {
		t.Errorf("a 0777 root: %v", err)
	}
	if _, err := ClaimSessionDir("20261229-101501"); err == nil {
		t.Error("a session claimed in a 0777 root")
	}
	if _, err := os.Stat(filepath.Join(root, "20261229-101501")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a session dir was made in it: %v", err)
	}
	// $XDG_RUNTIME_DIR/dun: the same checks.
	t.Setenv("XDG_RUNTIME_DIR", x)
	if err := os.Mkdir(filepath.Join(x, "dun"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := MkSockDir(id); err == nil || !strings.Contains(err.Error(), "not 0700") {
		t.Errorf("a 0755 $XDG_RUNTIME_DIR/dun: %v", err)
	}
	if _, err := TmpDir("q", "../x"); err == nil {
		t.Error("a path in a name")
	}
}

// Only the socket goes in $XDG_RUNTIME_DIR: the session dir (job output)
// stays in the temp root.
func TestSockDir_XDGOnlyForSockets(t *testing.T) {
	x := shortTmp(t)
	t.Setenv("TMPDIR", x)
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/7")
	if SessionDir("a.sub2") != filepath.Join(TmpRoot(), "a") || SockDir("a") != "/run/user/7/dun/a" {
		t.Errorf("%s %s", SessionDir("a.sub2"), SockDir("a"))
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	if SockDir("a") != SessionDir("a") {
		t.Errorf("no xdg: %s", SockDir("a"))
	}
}

// A dir another user owns is refused (root's, for a test that cannot
// chown).
func TestCheckPrivateDir_ForeignOwner(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root owns /")
	}
	if err := CheckPrivateDir("/"); err == nil || !strings.Contains(err.Error(), "another user") {
		t.Errorf("/: %v", err)
	}
	if err := checkSockDir("/"); err == nil || !strings.Contains(err.Error(), "another user") {
		t.Errorf("listen in /: %v", err)
	}
}

// Claiming a session dir is exclusive; opening one is not.
func TestClaimSessionDir(t *testing.T) {
	t.Setenv("TMPDIR", shortTmp(t))
	d, err := ClaimSessionDir("20261229-101500")
	if err != nil || d != SessionDir("20261229-101500.sub2") {
		t.Fatalf("%s %v", d, err)
	}
	if _, err := ClaimSessionDir("20261229-101500"); !errors.Is(err, os.ErrExist) {
		t.Errorf("a second claim: %v", err)
	}
	if o, err := OpenSessionDir("20261229-101500"); err != nil || o != d {
		t.Errorf("open: %s %v", o, err)
	}
}

// Listen never takes a live server's socket: the second Listen on its
// path fails, and the first still answers. A stale socket is replaced.
func TestListen_LeavesALiveSocket(t *testing.T) {
	d := shortTmp(t)
	p := filepath.Join(d, "ctl.sock")
	a, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if b, err := Listen(p); err == nil || !strings.Contains(err.Error(), "live server") {
		if b != nil {
			b.Close()
		}
		t.Fatalf("a second Listen: %v", err)
	}
	c, err := net.Dial("unix", p)
	if err != nil {
		t.Fatalf("the first server lost its socket: %v", err)
	}
	c.Close()

	// A stale one (its server gone, the file left): replaced.
	q := filepath.Join(d, "stale.sock")
	ln, err := net.Listen("unix", q)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	s, err := Listen(q)
	if err != nil {
		t.Fatalf("a stale socket: %v", err)
	}
	s.Close()

	// Not a socket: left alone.
	f := filepath.Join(d, "file")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(f); err == nil {
		t.Error("listened over a regular file")
	}
	if _, err := os.Stat(f); err != nil {
		t.Errorf("the file was removed: %v", err)
	}
}

// Close removes only its own socket: one another server bound at the
// path since stays.
func TestClose_LeavesAnotherServersSocket(t *testing.T) {
	p := filepath.Join(shortTmp(t), "ctl.sock")
	a, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	b, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	a.Close()
	c, err := net.Dial("unix", p)
	if err != nil {
		t.Fatalf("a's Close removed b's socket: %v", err)
	}
	c.Close()
}

// Listen refuses a dir others can write: they could swap the socket.
func TestListen_RefusesAWritableDir(t *testing.T) {
	d := shortTmp(t)
	if err := os.Chmod(d, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(filepath.Join(d, "ctl.sock")); err == nil || !strings.Contains(err.Error(), "writable by others") {
		t.Errorf("%v", err)
	}
}

// A session socket fits MaxSockPath (macOS's 104) for a temp dir of up to
// MaxRunBase bytes, the longest id and a 10-digit uid; macOS's
// /var/folders/xx/<28 chars>/T (46) is under it. Bound for real at that
// length.
func TestSockPath_LongTempDir(t *testing.T) {
	if MaxRunBase < len("/var/folders/xx/yyyyyyyyyyyyyyyyyyyyyyyyyyyy/T") {
		t.Fatalf("MaxRunBase %d is under macOS's temp dir", MaxRunBase)
	}
	const id = "20261229-101502-k3x9qa7m" // a device-made id, the longest
	base := shortTmp(t)
	long := base + "/" + strings.Repeat("t", MaxRunBase-len(base)-1)
	if len(long) != MaxRunBase {
		t.Fatalf("base %d", len(long))
	}
	if err := os.Mkdir(long, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", long)
	p := SockPaths(id, "/h")[0]
	worst := len(p) - len(strconv.Itoa(os.Getuid())) + len("4294967295")
	if len(p) > MaxSockPath || worst > MaxSockPath {
		t.Fatalf("%s: %d bytes (%d with a 10-digit uid), over %d", p, len(p), worst, MaxSockPath)
	}
	if _, err := MkSockDir(id); err != nil {
		t.Fatal(err)
	}
	s, err := Listen(p)
	if err != nil {
		t.Fatalf("listen at %d bytes: %v", len(p), err)
	}
	s.Close()
}
