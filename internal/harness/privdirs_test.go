package harness

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Every dir the harness saves into under the temp dir is in the private
// root, and one pre-made world-writable (another user's, or one left open)
// is refused: nothing is written there. Through each dir's own maker.
func TestPrivateTmpDirs_RefuseAWorldWritableOne(t *testing.T) {
	tmp, err := os.MkdirTemp("", "pdt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(tmp) })
	t.Setenv("TMPDIR", tmp)
	t.Setenv("XDG_RUNTIME_DIR", "")
	root := filepath.Join(tmp, "dun-"+strconv.Itoa(os.Getuid()))
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	sf := filepath.Join(t.TempDir(), "20261229-120000.jsonl")
	mem := &Harness{} // an in-memory session: bg in the temp root
	dirs := []struct {
		name, pre string
		mk        func() string
	}{
		{"isolation tmp", filepath.Join(root, "20261229-120000"), func() string { return MkIsoTmp(sf) }},
		{"child isolation tmp", filepath.Join(root, "20261229-120000", "child-2"), func() string {
			return MkIsoTmp(filepath.Join(filepath.Dir(sf), "20261229-120000.sub2.jsonl"))
		}},
		{"jobs", filepath.Join(root, "jobs"), func() string { d, _ := MkJobsDir(sf); return d }},
		{"bg", filepath.Join(root, "bg"), mem.bgLogDir},
		{"plans", filepath.Join(root, "plans"), func() string { return (&Harness{}).planDir() }},
		{"stdin", filepath.Join(root, "stdin"), func() string { p, _ := mkStdinFIFO(); return p }},
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Dir(d.pre), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(d.pre, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(d.pre, 0o777); err != nil {
			t.Fatal(err)
		}
		if got := d.mk(); strings.HasPrefix(got, d.pre) {
			t.Errorf("%s: used a 0777 dir: %s", d.name, got)
		}
		if err := os.Chmod(d.pre, 0o700); err != nil {
			t.Fatal(err)
		}
		if got := d.mk(); got == "" || !strings.HasPrefix(got, root+"/") {
			t.Errorf("%s: %q, want a path under %s", d.name, got, root)
		}
	}
	// The root itself pre-made 0777: none is made.
	if err := os.Chmod(root, 0o777); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0o700)
	if d, _ := MkJobsDir(filepath.Join(filepath.Dir(sf), "20261229-120001.jsonl")); d != "" || MkIsoTmp(filepath.Join(filepath.Dir(sf), "20261229-120001.jsonl")) != "" {
		t.Error("a dir made in a 0777 root")
	}
}

// With $XDG_RUNTIME_DIR set only the socket goes there: the isolation tmp
// (job output) stays in the temp root, and the socket's dir is gone after
// Close.
func TestCtlSocket_InXDGRuntimeDir(t *testing.T) {
	x, err := os.MkdirTemp("", "xdg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(x) })
	t.Setenv("XDG_RUNTIME_DIR", x)
	h, _ := harness(t)
	id := h.SessionID()
	if want := filepath.Join(x, "dun", id, "ctl.sock"); h.control.sock != want {
		t.Fatalf("socket %s, want %s", h.control.sock, want)
	}
	if tmp := h.isoTmp(); strings.HasPrefix(tmp, x) || tmp == "" {
		t.Errorf("isolation tmp %q in the runtime dir", tmp)
	}
	h.Close()
	if _, err := os.Stat(filepath.Join(x, "dun", id)); !os.IsNotExist(err) {
		t.Errorf("socket dir left: %v", err)
	}
}
