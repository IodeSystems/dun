package harness

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const sessionIDChildEnv = "DUN_TEST_SESSIONID_CHILD" // "<TMPDIR> <workspace dir> <unix seconds>"

// Processes making ids in one second, each in its own workspace, get
// distinct ids: the claim is in the user's private temp root, not the workspace
// (before 2026-12-29 a dun in workspace B and a dund spawn in A got the
// same id, and so one socket dir). Each child is this test binary.
func TestNewSessionID_TwoProcessesOneSecond(t *testing.T) {
	if v := os.Getenv(sessionIDChildEnv); v != "" {
		f := strings.Fields(v)
		var sec int64
		fmt.Sscan(f[2], &sec)
		t.Setenv("TMPDIR", f[0]) // TestMain set one of this process's own
		id, err := NewSessionID(f[1], time.Unix(sec, 0), nil)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println("ID=" + id)
		return
	}
	parallel(t)
	run, err := os.MkdirTemp("", "sid-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(run) })
	now := time.Now().Unix()
	const n = 6
	cmds := make([]*exec.Cmd, n)
	outs := make([]*strings.Builder, n)
	for i := range cmds {
		ws := filepath.Join(t.TempDir(), "sessions")
		c := exec.Command(os.Args[0], "-test.run=^TestNewSessionID_TwoProcessesOneSecond$", "-test.count=1")
		c.Env = append(os.Environ(), fmt.Sprintf("%s=%s %s %d", sessionIDChildEnv, run, ws, now))
		outs[i] = &strings.Builder{}
		c.Stdout, c.Stderr = outs[i], outs[i]
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		cmds[i] = c
	}
	var ids []string
	for i, c := range cmds {
		if err := c.Wait(); err != nil {
			t.Fatalf("child %d: %v\n%s", i, err, outs[i])
		}
		_, after, ok := strings.Cut(outs[i].String(), "ID=")
		if !ok {
			t.Fatalf("child %d said no id:\n%s", i, outs[i])
		}
		ids = append(ids, strings.Fields(after)[0])
	}
	slices.Sort(ids)
	if len(slices.Compact(slices.Clone(ids))) != n {
		t.Fatalf("ids repeat: %v", ids)
	}
	base := time.Unix(now, 0).Format("20060102-150405")
	if ids[0] != base {
		t.Errorf("first id %q, want the bare %q", ids[0], base)
	}
	for _, id := range ids {
		if fi, err := os.Lstat(filepath.Join(run, "dun-"+strconv.Itoa(os.Getuid()), id)); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: no 0700 session dir: %v", id, err)
		}
	}
}

// A transcript left in the workspace (the temp dir cleared by a reboot)
// still takes its id; a skipped id is passed over.
func TestNewSessionID_WorkspaceAndSkip(t *testing.T) {
	run, err := os.MkdirTemp("", "sid-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(run) })
	t.Setenv("TMPDIR", run)
	ws := t.TempDir()
	now := time.Date(2026, 12, 29, 10, 15, 0, 0, time.Local)
	if err := os.WriteFile(filepath.Join(ws, "20261229-101500.jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := NewSessionID(ws, now, func(id string) bool { return id == "20261229-101500-2" })
	if err != nil || id != "20261229-101500-3" {
		t.Fatalf("%s %v", id, err)
	}
	if _, err := os.Stat(filepath.Join(run, "dun-"+strconv.Itoa(os.Getuid()), "20261229-101500")); err == nil {
		t.Error("the claim of a workspace-taken id was left behind")
	}
}
