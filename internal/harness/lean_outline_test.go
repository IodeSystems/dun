package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func outlineGoFile(n int) string {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range n {
		fmt.Fprintf(&b, "// F%d is a func.\nfunc F%d() int {\n\treturn %d\n}\n\n", i, i, i)
	}
	return b.String()
}

func TestLean_ReadOutline(t *testing.T) {
	h, ws := leanHarness(t)
	_ = os.WriteFile(filepath.Join(ws, "p.go"), []byte(outlineGoFile(34)), 0o644)

	out := fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true})
	if !strings.HasPrefix(out, "p.go: go, 172 lines") || !strings.Contains(out, "\nfunc F0  3-6 ") ||
		!strings.Contains(out, "\n… 14 more: 14 func (lines 103-171)") {
		t.Errorf("outline:\n%s", out)
	}
	// A node read is the ranged read of its lines.
	out = fileCall(t, h, "read", map[string]any{"path": "p.go", "node": "func F2"})
	if !strings.HasPrefix(out, "p.go: lines 13-16 of 172") || !strings.Contains(out, "func F2() int {") || strings.Contains(out, "F3") {
		t.Errorf("node read:\n%s", out)
	}
	out = fileCall(t, h, "read", map[string]any{"path": "p.go", "node": "func F2x"})
	if !strings.HasPrefix(out, "ERROR: read: no node \"func F2x\"") || !strings.Contains(out, "closest: func F2") {
		t.Errorf("unknown node: %s", out)
	}
	// outline with offset/limit: the parts in those lines.
	out = fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true, "offset": 103, "limit": 12})
	if !strings.Contains(out, "\nfunc F20  ") || !strings.Contains(out, "\nfunc F22  ") || strings.Contains(out, "F19 ") || strings.Contains(out, "F23 ") {
		t.Errorf("windowed outline:\n%s", out)
	}
	// outline false is a plain read.
	if out := fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": false}); !strings.Contains(out, "return 33") {
		t.Errorf("outline false: %s", out[:min(len(out), 200)])
	}
	// Outside the workspace: refused.
	if out := fileCall(t, h, "read", map[string]any{"path": "/etc/hostname", "outline": true}); !strings.HasPrefix(out, "ERROR: read:") {
		t.Errorf("outside: %s", out)
	}
}

func TestLean_ReadOutlineDir(t *testing.T) {
	h, ws := leanHarness(t)
	for _, f := range []string{"a/b/c/deep.go", "a/b/c/deeper.go", "docs/x.md", "top.txt", "ignored/junk.txt"} {
		_ = os.MkdirAll(filepath.Join(ws, filepath.Dir(f)), 0o755)
		_ = os.WriteFile(filepath.Join(ws, f), []byte("x\n"), 0o644)
	}
	_ = os.WriteFile(filepath.Join(ws, ".gitignore"), []byte("ignored/\n.dun/\n"), 0o644)
	out := fileCall(t, h, "read", map[string]any{"path": ".", "outline": true})
	for _, want := range []string{"\na/b/c/  4B 2 files", "\n  a/b/c/deep.go  2B", "\ndocs/x.md  2B", "\ntop.txt  2B"} {
		if !strings.Contains(out, want) {
			t.Errorf("dir outline lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "junk") {
		t.Errorf(".gitignore not honored:\n%s", out)
	}
	// Without outline: one level, as ls.
	out = fileCall(t, h, "read", map[string]any{"path": "."})
	if !strings.HasPrefix(out, "./: 2 dirs, 2 files (5 files under it, 23B)\na/  2 files 4B\ndocs/  1 file 2B\n.gitignore  15B\ntop.txt  2B") || strings.Contains(out, "ignored") {
		t.Errorf("ls:\n%s", out)
	}
	// glob is file_read's.
	if out := fileCall(t, h, "read", map[string]any{"path": ".", "glob": "*.go"}); !strings.Contains(out, "a/b/c/deep.go") {
		t.Errorf("glob: %s", out)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": "a", "node": "x"}); !strings.Contains(out, "is a directory") {
		t.Errorf("node on a dir: %s", out)
	}
}

func TestLean_OutlineRules(t *testing.T) {
	h, ws := leanHarness(t)
	_ = os.WriteFile(filepath.Join(ws, "p.go"), []byte(outlineGoFile(12)), 0o644)
	// Home: summarize past 5; the workspace: show 3. The workspace wins
	// where both say.
	_ = os.WriteFile(filepath.Join(os.Getenv("DUN_HOME"), rulesFile), []byte(`{"default": {"maxChildren": 5, "showChildren": 2}}`), 0o644)
	_ = os.MkdirAll(filepath.Join(ws, ".dun"), 0o755)
	wsRules := filepath.Join(ws, ".dun", rulesFile)
	_ = os.WriteFile(wsRules, []byte(`{"formats": {"go": {"showChildren": 3}}}`), 0o644)
	out := fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true})
	if !strings.Contains(out, "\nfunc F2  ") || strings.Contains(out, "\nfunc F3  ") || !strings.Contains(out, "… 9 more: 9 func") {
		t.Errorf("rules:\n%s", out)
	}
	// An invalid workspace file: said once, the home layer still applies.
	_ = os.WriteFile(wsRules, []byte(`{"formats": {"go": {"showKids": 3}}}`), 0o644)
	out = fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true})
	if !strings.Contains(out, "[rules file not used: "+wsRules) || !strings.Contains(out, "showKids") || !strings.Contains(out, "… 10 more") {
		t.Errorf("invalid rules:\n%s", out)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": "./p.go", "outline": true}); strings.Contains(out, "rules file not used") || !strings.Contains(out, "… 10 more") {
		t.Errorf("said twice:\n%s", out)
	}
}

// dun never creates the rules file.
func TestLean_OutlineRulesNotWritten(t *testing.T) {
	h, ws := leanHarness(t)
	_ = os.WriteFile(filepath.Join(ws, "a.md"), []byte("# A\n"), 0o644)
	fileCall(t, h, "read", map[string]any{"path": "a.md", "outline": true})
	if _, err := os.Stat(filepath.Join(ws, ".dun", rulesFile)); err == nil {
		t.Errorf("dun wrote %s", rulesFile)
	}
	defs := fmt.Sprint(h.Session.Tools)
	if !strings.Contains(defs, "outline") || !strings.Contains(defs, "A part's id from outline") {
		t.Errorf("read def lacks outline/node: %s", defs)
	}
}
