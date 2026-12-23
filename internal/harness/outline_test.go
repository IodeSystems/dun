package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

func outlineGoFile(n int) string {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range n {
		fmt.Fprintf(&b, "// F%d is a func.\nfunc F%d() int {\n\treturn %d\n}\n\n", i, i, i)
	}
	return b.String()
}

func Test_ReadOutline(t *testing.T) {
	parallel(t)
	h, ws := harness(t)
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
	// Outside the workspace, not added: read's refusal.
	if out := fileCall(t, h, "read", map[string]any{"path": "/etc/hostname", "outline": true}); !strings.HasPrefix(out, "ERROR:") ||
		!strings.Contains(out, "outside this workspace") {
		t.Errorf("outside: %s", out)
	}
}

// outline, node and a directory's ls work wherever a plain read does: a
// directory the person added, one added file (not its neighbour), the
// session's tmp dir.
func Test_OutlineWhereReadIs(t *testing.T) {
	parallel(t)
	h, _ := harness(t)
	added := t.TempDir()
	_ = os.WriteFile(filepath.Join(added, "p.go"), []byte(outlineGoFile(3)), 0o644)
	if _, err := h.AddPath(added, mcpserver.ScopeSession, PathOptions{NoIndex: true}); err != nil {
		t.Fatal(err)
	}
	pg := filepath.Join(added, "p.go")
	if out := fileCall(t, h, "read", map[string]any{"path": pg, "outline": true}); !strings.Contains(out, "func F0  3-6 ") {
		t.Errorf("added dir, outline:\n%s", out)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": pg, "node": "func F1"}); !strings.Contains(out, "func F1() int {") || strings.Contains(out, "F2") {
		t.Errorf("added dir, node:\n%s", out)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": added}); !strings.Contains(out, "p.go") || strings.HasPrefix(out, "ERROR") {
		t.Errorf("added dir, ls:\n%s", out)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": added, "outline": true}); !strings.Contains(out, "p.go") || strings.HasPrefix(out, "ERROR") {
		t.Errorf("added dir, outline:\n%s", out)
	}

	files := t.TempDir()
	one, other := filepath.Join(files, "one.go"), filepath.Join(files, "other.go")
	_ = os.WriteFile(one, []byte(outlineGoFile(2)), 0o644)
	_ = os.WriteFile(other, []byte(outlineGoFile(2)), 0o644)
	if _, err := h.AddPath(one, mcpserver.ScopeSession, PathOptions{NoIndex: true}); err != nil {
		t.Fatal(err)
	}
	if out := fileCall(t, h, "read", map[string]any{"path": one, "outline": true}); !strings.Contains(out, "func F1  ") {
		t.Errorf("added file, outline:\n%s", out)
	}
	plain := fileCall(t, h, "read", map[string]any{"path": other})
	if out := fileCall(t, h, "read", map[string]any{"path": other, "outline": true}); !strings.HasPrefix(plain, "ERROR") || !strings.HasPrefix(out, "ERROR") {
		t.Errorf("an added file's neighbour: read %q, outline %q", plain, out)
	}

	tmp := h.isoTmp()
	if tmp == "" {
		t.Fatal("no isolation tmp")
	}
	tf := filepath.Join(tmp, "saved.go")
	_ = os.WriteFile(tf, []byte(outlineGoFile(2)), 0o644)
	if out := fileCall(t, h, "read", map[string]any{"path": tf, "outline": true}); !strings.Contains(out, "func F0  3-6 ") {
		t.Errorf("tmp, outline:\n%s", out)
	}
}

func Test_ReadOutlineDir(t *testing.T) {
	parallel(t)
	h, ws := harness(t)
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

func Test_OutlineRules(t *testing.T) {
	h, ws := harness(t)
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
func Test_OutlineRulesNotWritten(t *testing.T) {
	parallel(t)
	h, ws := harness(t)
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

// A task container: no git, no .gitignore. node_modules is one line;
// read by its own path, it lists.
func Test_DirSkipList(t *testing.T) {
	parallel(t)
	h, ws := harness(t)
	put := func(f string) {
		_ = os.MkdirAll(filepath.Join(ws, filepath.Dir(f)), 0o755)
		_ = os.WriteFile(filepath.Join(ws, f), []byte("xx\n"), 0o644)
	}
	put("src/app.js")
	for i := range 30 {
		put(fmt.Sprintf("node_modules/pkg%d/index.js", i))
	}
	put("node_modules/pkg0/lib/deep/x.js")
	put("env/lib.py") // env without pyvenv.cfg is not a virtualenv
	put("cachey/CACHEDIR.TAG")
	want := "node_modules/  skipped (dependencies): 32 dirs, 31 files, 93B — read it by path to list"
	for _, outline := range []bool{true, false} {
		out := fileCall(t, h, "read", map[string]any{"path": ".", "outline": outline})
		if !strings.Contains(out, "\n"+want) || strings.Contains(out, "index.js") || !strings.Contains(out, "\nenv/") ||
			!strings.Contains(out, "\ncachey/  skipped (cache)") {
			t.Errorf("outline %v:\n%s", outline, out)
		}
	}
	out := fileCall(t, h, "read", map[string]any{"path": "node_modules"})
	if !strings.HasPrefix(out, "node_modules/: 30 dirs, 0 files") || !strings.Contains(out, "\npkg0/  2 files 6B") {
		t.Errorf("ls node_modules:\n%s", out)
	}
	out = fileCall(t, h, "read", map[string]any{"path": "node_modules", "outline": true})
	if !strings.Contains(out, "\nnode_modules/pkg0/  6B 2 files (+2)") || strings.Contains(out, "\n  ") {
		t.Errorf("outline node_modules, one level:\n%s", out)
	}
	// The rules file's skipDirs: remove node_modules, add src.
	_ = os.MkdirAll(filepath.Join(ws, ".dun"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, ".dun", rulesFile), []byte(`{"skipDirs": {"add": ["src"], "remove": ["node_modules"]}}`), 0o644)
	out = fileCall(t, h, "read", map[string]any{"path": "./"})
	if !strings.Contains(out, "\nsrc/  skipped (rules): 0 dirs, 1 files") || !strings.Contains(out, "\nnode_modules/  31 files") {
		t.Errorf("skipDirs override:\n%s", out)
	}
}

func Test_OutlineGrep(t *testing.T) {
	parallel(t)
	h, ws := harness(t)
	_ = os.MkdirAll(filepath.Join(ws, "sub"), 0o755)
	_ = os.WriteFile(filepath.Join(ws, "p.go"), []byte(outlineGoFile(10)), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "sub", "q.go"), []byte("package q\n\nfunc Z() int {\n\treturn 4\n}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "sub", "n.txt"), []byte("return nothing\nreturn 4\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ws, "other.go"), []byte("package o\n"), 0o644)

	// Directory: files with matches, counts, parent dirs; others left out.
	out := fileCall(t, h, "read", map[string]any{"path": ".", "outline": true, "grep": "return 4"})
	if !strings.Contains(out, "sub/q.go") || !strings.Contains(out, "sub/n.txt") || !strings.Contains(out, "p.go") ||
		!strings.Contains(out, "(1)") || strings.Contains(out, "other.go") || !strings.Contains(out, "matches in 3 files") {
		t.Errorf("dir grep:\n%s", out)
	}
	// glob narrows.
	out = fileCall(t, h, "read", map[string]any{"path": ".", "outline": true, "grep": "return 4", "glob": "*.txt"})
	if !strings.Contains(out, "n.txt") || strings.Contains(out, "q.go") || strings.Contains(out, "p.go") {
		t.Errorf("dir grep glob:\n%s", out)
	}
	// No match: plain words.
	out = fileCall(t, h, "read", map[string]any{"path": ".", "outline": true, "grep": "zzzqqq"})
	if !strings.Contains(out, "no matches for grep \"zzzqqq\"") || strings.Contains(out, "p.go") {
		t.Errorf("dir no match:\n%s", out)
	}
	// Invalid regexp: literal, said so.
	out = fileCall(t, h, "read", map[string]any{"path": ".", "outline": true, "grep": "Z() int ("})
	if !strings.Contains(out, "no matches") || !strings.Contains(out, "searched literally") {
		t.Errorf("literal:\n%s", out)
	}

	// File: parts with matches, lines under them.
	out = fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true, "grep": "return [37]"})
	if !strings.Contains(out, "func F3") || !strings.Contains(out, "func F7") || strings.Contains(out, "func F4") ||
		!strings.Contains(out, "L20: \treturn 3") || !strings.Contains(out, "L40: \treturn 7") || !strings.Contains(out, "2 matches") {
		t.Errorf("file grep:\n%s", out)
	}
	// context.
	out = fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true, "grep": "return 3", "context": 1})
	if !strings.Contains(out, "L19- func F3() int {") || !strings.Contains(out, "L21- }") {
		t.Errorf("context:\n%s", out)
	}
	// ignore_case.
	out = fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true, "grep": "RETURN 3", "ignore_case": true})
	if !strings.Contains(out, "func F3") {
		t.Errorf("ignore_case:\n%s", out)
	}
	// node + grep: the sub-outline filtered.
	out = fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true, "node": "func F3", "grep": "return"})
	if !strings.Contains(out, "L20:") || strings.Contains(out, "L40:") {
		t.Errorf("node grep:\n%s", out)
	}
	out = fileCall(t, h, "read", map[string]any{"path": "p.go", "outline": true, "grep": "zzz"})
	if !strings.Contains(out, "no matches") {
		t.Errorf("file no match:\n%s", out)
	}
}
