package tui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The TUI's screen dump, trace and perf files go in this user's private
// <temp>/dun-<uid>; one pre-made world-writable is refused, never written
// through (another user's link there would be).
func TestDumpPath_PrivateTempRoot(t *testing.T) {
	tmp, err := os.MkdirTemp("", "tdp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	t.Setenv("TMPDIR", tmp)
	t.Setenv("DUN_DUMP_FILE", "")
	root := filepath.Join(tmp, "dun-"+strconv.Itoa(os.Getuid()))
	if p := dumpPath(); p != filepath.Join(root, "screen.txt") {
		t.Fatalf("dump path %s", p)
	}
	if err := os.Chmod(root, 0o777); err != nil {
		t.Fatal(err)
	}
	if p := dumpPath(); p != "" {
		t.Errorf("a 0777 root used: %s", p)
	}
	f := &frameStats{}
	if w := f.slowWarning(); strings.Contains(w, root) {
		t.Errorf("perf dump in a 0777 root: %s", w)
	}
}
