package harness

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	filetools "github.com/iodesystems/agentkit/files"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/proto"
)

type fsCall struct{ op, path, content string }

// editorFSRig is withEditorFS over a real toolset in a temp dir, the
// editor faked: buf is its buffer text by path, fail its error.
func editorFSRig(t *testing.T, mode string) (call func(name string, args map[string]any) string, calls *[]fsCall, buf map[string]string, fail *error, dir string) {
	t.Helper()
	t.Setenv("DUN_HOME", t.TempDir())
	dir, _ = filepath.EvalSymlinks(t.TempDir())
	ft, err := filetools.New(filetools.Config{Root: dir, OverwriteUnread: true})
	if err != nil {
		t.Fatal(err)
	}
	buf = map[string]string{}
	calls = &[]fsCall{}
	fail = new(error)
	h := &Harness{cfg: Config{Workspace: dir}}
	h.cfg.EditorFS = func(_ context.Context, op, path, content string) (string, error) {
		*calls = append(*calls, fsCall{op, path, content})
		if *fail != nil {
			return "", *fail
		}
		if op == "read" {
			if b, ok := buf[path]; ok {
				return b, nil
			}
			b, _ := os.ReadFile(path)
			return string(b), nil
		}
		return "", nil
	}
	h.SetEditorOffer(proto.EditorOffer{Cwd: dir, ReadText: true, WriteText: true})
	h.editor.sess.FS = mode
	d := withEditorFS(func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		return ft.Dispatch(ctx, tc.Function.Name, tc.Function.Arguments), nil
	}, h, ft)
	call = func(name string, args map[string]any) string {
		b, _ := json.Marshal(args)
		var tc llm.ToolCall
		tc.Function.Name, tc.Function.Arguments = ft.Name(name), string(b)
		out, err := d(context.Background(), tc)
		if err != nil {
			t.Fatal(err)
		}
		return out.Text
	}
	return
}

func TestEditorFSRead(t *testing.T) {
	call, calls, buf, fail, dir := editorFSRig(t, "both")
	a := filepath.Join(dir, "a.go")
	os.WriteFile(a, []byte("package a\nfunc A() {}\n"), 0o644)
	// The same text in the editor: the disk's result as it is.
	if out := call(filetools.Read, map[string]any{"path": "a.go"}); !strings.Contains(out, "2\tfunc A() {}") || strings.Contains(out, "editor") {
		t.Errorf("same: %s", out)
	}
	// Unsaved changes: the editor's text, said to be.
	buf[a] = "package a\nfunc A() {}\nfunc B() {}\n"
	out := call(filetools.Read, map[string]any{"path": "a.go", "offset": 2})
	if !strings.Contains(out, "a.go: lines 2-3 of 3") || !strings.Contains(out, "3\tfunc B() {}") || !strings.Contains(out, "changes not saved to disk") {
		t.Errorf("buffer: %s", out)
	}
	// A grep reads the disk.
	n := len(*calls)
	call(filetools.Read, map[string]any{"path": "a.go", "grep": "func"})
	if len(*calls) != n {
		t.Error("a grep went to the editor")
	}
	// The editor fails: the disk, with a note.
	*fail = errors.New("the editor did not answer in 10s")
	if out := call(filetools.Read, map[string]any{"path": "a.go"}); !strings.Contains(out, "2\tfunc A() {}") || !strings.Contains(out, "not read (the editor did not answer in 10s): this is the file on disk") {
		t.Errorf("fail: %s", out)
	}
}

func TestEditorFSWrite(t *testing.T) {
	call, calls, _, fail, dir := editorFSRig(t, "write")
	a := filepath.Join(dir, "a.go")
	out := call(filetools.Write, map[string]any{"path": "a.go", "content": "package a\n"})
	if b, _ := os.ReadFile(a); string(b) != "package a\n" {
		t.Fatalf("disk %q: %s", b, out)
	}
	if len(*calls) != 1 || (*calls)[0] != (fsCall{"write", a, "package a\n"}) {
		t.Errorf("calls %+v", *calls)
	}
	// write mode: reads are the disk's.
	call(filetools.Read, map[string]any{"path": "a.go"})
	if len(*calls) != 1 {
		t.Errorf("a read went to the editor: %+v", *calls)
	}
	// An edit sends the whole new text; a failure leaves the disk's write.
	*fail = errors.New("buffer is read-only")
	out = call(filetools.Edit, map[string]any{"path": "a.go", "old": "package a", "new": "package b"})
	if b, _ := os.ReadFile(a); string(b) != "package b\n" || !strings.Contains(out, "not sent this write (buffer is read-only): the file is written on disk") {
		t.Errorf("edit: %q %s", b, out)
	}
	// A refused write is not sent.
	n := len(*calls)
	call(filetools.Edit, map[string]any{"path": "a.go", "old": "nope", "new": "x"})
	if len(*calls) != n {
		t.Error("a failed edit went to the editor")
	}
}

// Off (the default), or a path outside the editor's workspace: the disk.
func TestEditorFSScope(t *testing.T) {
	call, calls, _, _, dir := editorFSRig(t, "")
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("x\n"), 0o644)
	call(filetools.Read, map[string]any{"path": "a.go"})
	call(filetools.Write, map[string]any{"path": "b.go", "content": "y\n"})
	if len(*calls) != 0 {
		t.Errorf("off: %+v", *calls)
	}
	if !inEditor("/w", "/w/a/b") || inEditor("/w", "/wx/a") || inEditor("/w", "/a") || !inEditor("/w", "/w") {
		t.Error("inEditor")
	}
}

func TestEditorFSCmd(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	h := &Harness{cfg: Config{Workspace: t.TempDir(), EditorFS: func(context.Context, string, string, string) (string, error) { return "", nil }}}
	h.SetEditorOffer(proto.EditorOffer{Cwd: "/w", ReadText: true})
	if v := h.EditorView(); !strings.Contains(v, "fs read   offered     dun's read: the disk (off, default) · /mcp map fs read") || !strings.Contains(v, "fs write  not offered dun's write: the disk") {
		t.Errorf("view:\n%s", v)
	}
	out := h.EditorMapCmd(context.Background(), "map", []string{"fs", "both", "--global"})
	if !strings.Contains(out, "dun's read: through the editor (both, global)") {
		t.Errorf("map: %s", out)
	}
	if r, w, _ := h.editorFSOn(); !r || w {
		t.Errorf("on: read %v write %v (write not offered)", r, w)
	}
	h.EditorMapCmd(context.Background(), "unmap", []string{"fs"})
	if r, _, _ := h.editorFSOn(); r {
		t.Error("unmapped at session, still on")
	}
	if out := h.EditorMapCmd(context.Background(), "map", []string{"fs", "sideways"}); !strings.HasPrefix(out, "usage:") {
		t.Errorf("bad: %s", out)
	}
}
