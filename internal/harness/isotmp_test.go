package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

func isoHarness(t *testing.T) (*Harness, string) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("XDG_RUNTIME_DIR", "")
	sf := filepath.Join(t.TempDir(), "sessions", "20261106-220000.jsonl")
	if err := os.MkdirAll(filepath.Dir(sf), 0o700); err != nil {
		t.Fatal(err)
	}
	return &Harness{cfg: Config{SessionFile: sf}}, tmp
}

// One dir per session in the private temp root; a child under its parent's.
func TestIsoTmpDir(t *testing.T) {
	t.Setenv("TMPDIR", "/x")
	t.Setenv("XDG_RUNTIME_DIR", "")
	run := "/x/dun-" + strconv.Itoa(os.Getuid())
	if got := IsoTmpDir("/s/20261106-1.jsonl"); got != run+"/20261106-1" {
		t.Errorf("root: %s", got)
	}
	if got := IsoTmpDir("/s/20261106-1.sub3.jsonl"); got != run+"/20261106-1/child-3" {
		t.Errorf("child: %s", got)
	}
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/7") // sockets only: job output stays in the temp dir
	if got := IsoTmpDir("/s/20261106-1.jsonl"); got != run+"/20261106-1" {
		t.Errorf("xdg: %s", got)
	}
	if IsoTmpDir("") != "" {
		t.Error("an in-memory session has no isolation tmp")
	}
}

// A clipped result is written to both places, and the model is given the
// isolation tmp's path.
func TestSpillExec_WritesBothGivesTmpPath(t *testing.T) {
	h, tmp := isoHarness(t)
	p := h.spillExec("ls", "big output")
	if !strings.HasPrefix(p, filepath.Join(tmp, "dun-"+strconv.Itoa(os.Getuid()), "20261106-220000")+"/") {
		t.Fatalf("path is not in the isolation tmp: %s", p)
	}
	for _, f := range []string{p, filepath.Join(h.bgLogDir(), filepath.Base(p))} {
		b, err := os.ReadFile(f)
		if err != nil || !strings.Contains(string(b), "big output") {
			t.Errorf("%s: %q %v", f, b, err)
		}
	}
}

// /tmp wiped (a reboot): the isolation comes up with its saved files back,
// and one that is still there is not touched.
func TestRestoreIsoTmp_AfterWipe(t *testing.T) {
	h, _ := isoHarness(t)
	gone := h.spillExec("a", "first")
	kept := h.spillExec("b", "second")
	if err := os.WriteFile(kept, []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	h.restoreIsoTmp()
	if b, _ := os.ReadFile(gone); !strings.Contains(string(b), "first") {
		t.Errorf("not restored: %q", b)
	}
	if b, _ := os.ReadFile(kept); string(b) != "live" {
		t.Errorf("an existing file was overwritten: %q", b)
	}
}

// --docker sees the isolation tmp at the same path, read-only.
func TestDockerExec_MountsIsoTmpAtItsPath(t *testing.T) {
	parallel(t)
	args := DockerExec{Dir: "/w", Image: "i", TmpDir: "/tmp/dun-x"}.runArgs("n", "true")
	if !slices.Contains(args, "/tmp/dun-x:/tmp/dun-x:ro") {
		t.Errorf("no same-path mount: %v", args)
	}
	// The socket's dir in $XDG_RUNTIME_DIR too, so $DUN_CTL reaches it.
	args = DockerExec{Dir: "/w", Image: "i", TmpDir: "/tmp/dun-x", SockDir: "/run/user/7/dun/x"}.runArgs("n", "true")
	if !slices.Contains(args, "/run/user/7/dun/x:/run/user/7/dun/x:ro") {
		t.Errorf("no socket dir mount: %v", args)
	}
	if slices.ContainsFunc(DockerExec{Dir: "/w", Image: "i"}.runArgs("n", "true"), func(a string) bool {
		return strings.HasPrefix(a, "/tmp/dun-")
	}) {
		t.Error("mounted a tmp with none set")
	}
}

// The two live failures read_saved was fixed for, now through file_read on
// the saved file, the way the model reaches it (the session's dispatcher):
// grep for a match in the middle of one huge line returned the line clipped
// to its ends, without the match; tail:100 of a three-line file returned the
// whole 98,000-character blob.
func TestSavedOutput_ReadWithFileRead(t *testing.T) {
	testHome(t)
	testTmp(t)
	ws := t.TempDir()
	sf := filepath.Join(t.TempDir(), "20261106-230000.jsonl")
	h, err := Start(context.Background(), Config{Workspace: ws, SessionFile: sf, Servers: []mcpserver.Server{}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	blob := "BEGIN" + strings.Repeat("payload-", 12000) + "SECRET=abc123" + strings.Repeat("payload-", 12000) + "END"
	path := h.spillExec("gen.sh", blob)
	if !strings.HasPrefix(path, IsoTmpDir(sf)) {
		t.Fatalf("not in the isolation tmp: %s", path)
	}
	read := func(args string) string {
		var tc llm.ToolCall
		tc.Function.Name, tc.Function.Arguments = "file_read", args
		out, err := h.Session.Dispatch(context.Background(), tc)
		if err != nil || strings.HasPrefix(out.Text, "ERROR") {
			t.Fatalf("file_read %s: %v %s", args, err, out.Text)
		}
		return out.Text
	}
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	if g := read(`{"path":` + q(path) + `,"grep":"SECRET=[a-f0-9]+"}`); !strings.Contains(g, "SECRET=abc123") || !strings.Contains(g, "at=") {
		t.Errorf("grep lost the match: %s", g)
	}
	if tail := read(`{"path":` + q(path) + `,"offset":-100}`); len(tail) > 70*1024 {
		t.Errorf("a tail read returned %d bytes: unbounded", len(tail))
	}
	if p := read(`{"path":` + q(path) + `,"at":0}`); !strings.Contains(p, "next page at=") {
		t.Errorf("at does not page: %.200s", p)
	}
}
