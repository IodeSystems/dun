package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// NoExec (dun --no-exec; the gateway's session review): the session is
// offered no exec tool, its system prompt has no exec rule, and a call to
// exec, by any of its names, that would write in the tree writes nothing.
// The same call without NoExec writes the file: the check can fail. With
// the tree read only (/file mode . read), the file tools refuse to write
// as well, and reading still works.
func TestNoExecWritesNothing(t *testing.T) {
	parallel(t)
	testHome(t)
	testUserHome(t)
	run := func(noExec bool) (*Harness, string) {
		ws := t.TempDir()
		if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg := Config{Workspace: ws, Servers: []mcpserver.Server{}, Client: &scriptRunner{}, Exec: &HostShell{Dir: ws},
			SessionFile: testSessionFile(t, t.TempDir()), SettleDelay: -1, NoExec: noExec}
		h, err := Start(context.Background(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(h.Close)
		return h, ws
	}
	call := func(h *Harness, name string, args map[string]any) string {
		b, _ := json.Marshal(args)
		var tc llm.ToolCall
		tc.Function.Name, tc.Function.Arguments = name, string(b)
		out, err := h.Session.Dispatch(context.Background(), tc)
		if err != nil {
			return "error: " + err.Error()
		}
		return out.Text
	}

	h, ws := run(false)
	call(h, "bash", map[string]any{"command": "echo x > wrote.txt"})
	if _, err := os.Stat(filepath.Join(ws, "wrote.txt")); err != nil {
		t.Fatalf("with exec, the write did not happen: %v", err)
	}

	h, ws = run(true)
	for _, d := range h.Session.Tools {
		if d.Function.Name == "bash" || d.Function.Name == "exec" {
			t.Fatalf("NoExec offers %s", d.Function.Name)
		}
	}
	if strings.Contains(h.Session.System, execDirRule("bash", h.cfg.Exec)) {
		t.Fatal("NoExec's system prompt has the exec rule")
	}
	for _, name := range []string{"bash", "exec", "shell", "run", "terminal"} {
		out := call(h, name, map[string]any{"command": "echo x > wrote-" + name + ".txt"})
		if _, err := os.Stat(filepath.Join(ws, "wrote-"+name+".txt")); !os.IsNotExist(err) {
			t.Fatalf("%s wrote in the tree under NoExec: %q", name, out)
		}
		if out != noExecReply {
			t.Errorf("%s: the reply %q, want it to say there is no exec", name, out)
		}
	}
	if _, err := h.SetPathMode(".", mcpserver.ScopeSession, "read"); err != nil {
		t.Fatal(err)
	}
	out := call(h, "write", map[string]any{"path": "b.txt", "content": "no\n"})
	if _, err := os.Stat(filepath.Join(ws, "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("a file tool wrote in the read-only tree: %q", out)
	}
	if out := call(h, "read", map[string]any{"path": "a.txt"}); !strings.Contains(out, "hello") {
		t.Fatalf("the read: %q", out)
	}
}
