package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A node read, changed and written back by its id, round trips; the rest
// of the file is as it was.
func Test_WriteNode(t *testing.T) {
	parallel(t)
	h, ws := harness(t)
	src := outlineGoFile(3)
	_ = os.WriteFile(filepath.Join(ws, "p.go"), []byte(src), 0o644)
	fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true})
	out := fileCall(t, h, "write", map[string]any{"path": "p.go", "node": "func F1", "content": "func F1() int { return 100 }"})
	if strings.HasPrefix(out, "ERROR") {
		t.Fatalf("write node: %s", out)
	}
	b, _ := os.ReadFile(filepath.Join(ws, "p.go"))
	want := strings.Replace(src, "// F1 is a func.\nfunc F1() int {\n\treturn 1\n}\n", "func F1() int { return 100 }\n", 1)
	if string(b) != want {
		t.Errorf("after write:\n%s\nwant:\n%s", b, want)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": "p.go", "node": "func F1"}); !strings.Contains(out, "return 100") || strings.Contains(out, "F2") {
		t.Errorf("read back: %s", out)
	}
	// JSON: a member's bytes, key included, comma left.
	_ = os.WriteFile(filepath.Join(ws, "c.json"), []byte("{\n  \"a\": 1,\n  \"b\": {\"x\": 2}\n}\n"), 0o644)
	fileCall(t, h, "read", map[string]any{"path": "c.json"})
	if out := fileCall(t, h, "write", map[string]any{"path": "c.json", "node": "$.b.x", "content": `"x": [3]`}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("json node: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "c.json")); string(b) != "{\n  \"a\": 1,\n  \"b\": {\"x\": [3]}\n}\n" {
		t.Errorf("json after: %q", b)
	}
	// Unknown id: the closest.
	if out := fileCall(t, h, "write", map[string]any{"path": "p.go", "node": "func F9", "content": "x"}); !strings.Contains(out, "closest:") {
		t.Errorf("unknown node: %s", out)
	}
	if out := fileCall(t, h, "write", map[string]any{"path": "p.go", "node": "func F0"}); !strings.Contains(out, "node needs content") {
		t.Errorf("no content: %s", out)
	}
}

// A Markdown node: its heading's id, or as section, a slug.
func Test_WriteNodeMarkdown(t *testing.T) {
	parallel(t)
	h, ws := harness(t)
	md := "# Doc\n\n## Setup steps\n\nold body\n\n## Other\n\nkeep\n"
	fileCall(t, h, "write", map[string]any{"path": "r.md", "content": md})
	if out := fileCall(t, h, "write", map[string]any{"path": "r.md", "node": "# Doc/## Setup steps", "content": "## Setup\n\nnew\n"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("md node: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "r.md")); string(b) != "# Doc\n\n## Setup\n\nnew\n\n## Other\n\nkeep\n" {
		t.Errorf("after: %q", b)
	}
	// A slug is a section id: the heading stays.
	if out := fileCall(t, h, "write", map[string]any{"path": "r.md", "node": "other", "content": "changed"}); strings.HasPrefix(out, "ERROR") {
		t.Fatalf("slug node: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "r.md")); !strings.HasSuffix(string(b), "## Other\nchanged\n") {
		t.Errorf("after slug: %q", b)
	}
}
