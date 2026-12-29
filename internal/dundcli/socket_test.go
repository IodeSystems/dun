package dundcli

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/ctl"
)

// Every socket under DUN_HOME falls back to the runtime dir when the path
// would be too long to bind, and dund's own name is unchanged by the
// generalisation.
func TestSocketFileFallsBackForALongHome(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1")
	short := "/h"
	if got := SocketFile(short, "launcher"); got != "/h/launcher.sock" {
		t.Errorf("short home: %s", got)
	}
	long := "/" + strings.Repeat("d", 120)
	got := SocketFile(long, "launcher")
	if filepath.Dir(got) != "/run/user/1" || !strings.HasPrefix(filepath.Base(got), "launcher-") || len(got) > maxSocketPath() {
		t.Errorf("long home: %s", got)
	}
	if Socket(long) == got || !strings.HasPrefix(filepath.Base(Socket(long)), "dund-") {
		t.Errorf("dund and the launcher must not share a socket: %s", Socket(long))
	}
}

// With no $XDG_RUNTIME_DIR a long home's socket is in this user's private
// <temp>/dun-<uid>, never the shared temp dir; a client finds a pre-v0.27
// server's in the temp dir when only that one is there.
func TestSocketFile_LongHomeNoRuntimeDir(t *testing.T) {
	tmp, err := os.MkdirTemp("", "dcs-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", tmp)
	long := "/" + strings.Repeat("d", 120)
	want := ctl.HomeSocket(long, "dund")
	if filepath.Dir(want) != ctl.TmpRoot() {
		t.Fatalf("bind path %s, want in %s", want, ctl.TmpRoot())
	}
	if got := Socket(long); got != want {
		t.Errorf("no server: %s, want %s", got, want)
	}
	old := ctl.HomeSocketPaths(long, "dund")[1]
	if filepath.Dir(old) != tmp {
		t.Fatalf("legacy path %s", old)
	}
	ln, err := net.Listen("unix", old)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if got := Socket(long); got != old {
		t.Errorf("an old server's socket not found: %s", got)
	}
	if err := ctl.MkHomeSocketDir(want); err != nil {
		t.Fatal(err)
	}
	ln2, err := net.Listen("unix", want)
	if err != nil {
		t.Fatal(err)
	}
	defer ln2.Close()
	if got := Socket(long); got != want {
		t.Errorf("the new server's socket not first: %s", got)
	}
}
