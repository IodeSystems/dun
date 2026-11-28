package python

import (
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpx/schema"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden.py")

const testGen = "test-1"

func snapshots(t *testing.T) map[string][]*schema.Doc {
	t.Helper()
	files, err := filepath.Glob("../../testdata/tools/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no snapshots: %v", err)
	}
	out := map[string][]*schema.Doc{}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		docs, err := schema.ParseToolsList(raw)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		out[strings.TrimSuffix(filepath.Base(f), ".json")] = docs
	}
	return out
}

func TestGolden(t *testing.T) {
	snaps := snapshots(t)
	for _, name := range []string{"edge-cases", "everything", "raglit"} {
		t.Run(name, func(t *testing.T) {
			got := Emit(name, snaps[name], testGen)
			path := filepath.Join("testdata", name+".golden.py")
			if *update {
				if err := os.MkdirAll("testdata", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run go test -update)", err)
			}
			if string(got) != string(want) {
				t.Errorf("%s differs (go test ./internal/mcpx/gen/python -update)", path)
			}
		})
	}
}

func TestDeterministic(t *testing.T) {
	for name, docs := range snapshots(t) {
		a := Emit(name, docs, testGen)
		b := Emit(name, docs, testGen)
		if string(a) != string(b) {
			t.Errorf("%s: output differs between runs", name)
		}
	}
}

func TestHeader(t *testing.T) {
	out := string(Emit("s", nil, "v\nx"))
	first := strings.SplitN(out, "\n", 2)[0]
	if first != "# generated — do not edit · tools-hash "+schema.ToolsHash(nil)+" · generator v?x" {
		t.Errorf("header %q", first)
	}
}

func TestIdent(t *testing.T) {
	for in, want := range map[string]string{
		"a-b": "a_b", "x.y": "x_y", "123x": "_123x", "class": "class_", "from": "from_",
		"type": "type_", "str": "str_", "": "__", "naïve": "na_ve", "ok": "ok", "extra": "extra_",
	} {
		if got := ident(in); got != want {
			t.Errorf("ident(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPyStr(t *testing.T) {
	for in, want := range map[string]string{
		`a"b`:        `"a\"b"`,
		`"""`:        `"\"\"\""`,
		"a\\b":       `"a\\b"`,
		"x\u2028y":   "\"x\\u2028y\"",
		"x\x00y":     "\"x\\x00y\"",
		"l1\nl2":     `"l1\nl2"`,
		"\u202e":     "\"\\u202e\"",
		"\U0001f600": "\"\U0001f600\"",
	} {
		if got := pyStr(in); got != want {
			t.Errorf("pyStr(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestCollisions(t *testing.T) {
	docs := mustDocs(t, `{"tools":[
	 {"name":"a-b","inputSchema":{"type":"object","properties":{"x-y":{"type":"string"},"x.y":{"type":"string"},"x_y":{"type":"string"},"extra":{"type":"string"}}}},
	 {"name":"a.b","inputSchema":{"type":"object"}},
	 {"name":"a_b","inputSchema":{"type":"object"}}]}`)
	out := string(Emit("s", docs, testGen))
	for _, w := range []string{"def a_b(*, x_y: ", "x_y_2: ", "x_y_3: ", "extra_: ", "def a_b_2(", "def a_b_3("} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in\n%s", w, out)
		}
	}
	if !strings.Contains(out, `_args["x-y"] = x_y`) || !strings.Contains(out, `_args["x.y"] = x_y_2`) {
		t.Errorf("wire names not preserved:\n%s", out)
	}
}

func mustDocs(t *testing.T, raw string) []*schema.Doc {
	t.Helper()
	docs, err := schema.ParseToolsList([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func python(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	return p
}

// stub writes a fake dun_mcp runtime into dir.
func stub(t *testing.T, dir string) {
	t.Helper()
	pkg := filepath.Join(dir, "dun_mcp")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(pkg, "__init__.py"), "")
	write(t, filepath.Join(pkg, "_runtime.py"), `
class McpError(Exception): pass
class Result(dict): pass
def call_tool(server, tool, args, tools_hash, typed=False):
    return {"server": server, "tool": tool, "args": args, "hash": tools_hash}
`)
}

func write(t *testing.T, path, s string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// loadScript imports the module at argv[1] (runtime stub dir argv[2]) and
// resolves every function's type hints.
const loadScript = `
import ast, importlib.util, inspect, sys, typing
path, stubdir = sys.argv[1], sys.argv[2]
src = open(path, encoding="utf-8").read()
ast.parse(src)
sys.path.insert(0, stubdir)
spec = importlib.util.spec_from_file_location("gen_mod", path)
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)
n = 0
for name, fn in vars(m).items():
    if inspect.isfunction(fn) and fn.__module__ == "gen_mod":
        typing.get_type_hints(fn)
        n += 1
print(n)
`

func TestSnapshotsCompileAndImport(t *testing.T) {
	py := python(t)
	dir := t.TempDir()
	stub(t, dir)
	write(t, filepath.Join(dir, "load.py"), loadScript)
	for name, docs := range snapshots(t) {
		t.Run(name, func(t *testing.T) {
			mod := filepath.Join(dir, strings.ReplaceAll(name, "-", "_")+".py")
			write(t, mod, string(Emit(name, docs, testGen)))
			for _, args := range [][]string{
				{"-I", "-m", "py_compile", mod},
				{"-I", "-c", "import ast,sys; ast.parse(open(sys.argv[1],encoding='utf-8').read())", mod},
				{"-I", filepath.Join(dir, "load.py"), mod, dir},
			} {
				if out, err := exec.Command(py, args...).CombinedOutput(); err != nil {
					t.Fatalf("python3 %v: %v\n%s", args, err, out)
				}
			}
			if mypy, err := exec.LookPath("mypy"); err == nil {
				cmd := exec.Command(mypy, "--ignore-missing-imports", "--no-error-summary", mod)
				cmd.Dir = dir
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("mypy: %v\n%s", err, out)
				}
			}
		})
	}
}

// TestInjection feeds hostile server text through the emitter and checks,
// by running the module, that it stays data.
func TestInjection(t *testing.T) {
	py := python(t)
	dir := t.TempDir()
	stub(t, dir)
	marker := filepath.Join(dir, "PWNED")
	evil := []string{
		`"""` + "\nimport os; os.mkdir(" + `"` + marker + `")` + "\n" + `"""`,
		"\n__import__('os').mkdir('" + marker + "')",
		"'); import os; os.mkdir('" + marker + "'); #",
		"a\u2028import os; os.mkdir('" + marker + "')\u2029b\u0085c\x0bd\x0ce\rf",
		"nul\x00byte \\ backslash \\\"\"\" end\\",
		"\u202e rtl",
	}
	var tools []map[string]any
	for i, ev := range evil {
		tools = append(tools, map[string]any{
			"name":        ev,
			"description": ev,
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					ev: map[string]any{
						"description": ev,
						"default":     ev,
						"enum":        []any{ev, "plain"},
					},
					"other": map[string]any{"type": "object", "title": ev, "properties": map[string]any{
						ev: map[string]any{"enum": []any{ev}},
					}},
				},
				"required": []any{ev},
			},
			"outputSchema": map[string]any{"type": "object", "properties": map[string]any{ev: map[string]any{"type": "string"}}},
			"x":            i,
		})
	}
	raw := mustJSON(t, map[string]any{"tools": tools})
	docs := mustDocs(t, raw)
	// Server name is hostile too.
	srv := evil[2]
	out := Emit(srv, docs, testGen)
	mod := filepath.Join(dir, "inj.py")
	write(t, mod, string(out))

	// Every non-ASCII-printable or line-break rune must be escaped.
	for _, r := range string(out) {
		if r == '\u2028' || r == '\u2029' || r == '\u0085' || r == 0 || r == '\x0b' || r == '\x0c' || r == '\r' || r == '\u202e' {
			t.Errorf("raw %U in output", r)
		}
	}
	if strings.Contains(string(out), "\n__import__") {
		t.Errorf("raw line starting with injected code")
	}

	check := `
import importlib.util, sys, json, inspect, typing
path, stubdir, marker = sys.argv[1:4]
sys.path.insert(0, stubdir)
spec = importlib.util.spec_from_file_location("inj", path)
m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m)
import os
assert not os.path.exists(marker), "injected code ran"
fns = [f for f in vars(m).values() if inspect.isfunction(f) and f.__module__ == "inj"]
assert len(fns) == 6, len(fns)
want = json.loads(sys.argv[4])
assert m.SERVER == want[2], repr(m.SERVER)
for fn, ev in zip(fns, want):
    typing.get_type_hints(fn)
    doc = inspect.getdoc(fn)  # dedented on every version (3.13+ dedents __doc__ itself)
    assert ev in doc or ev.strip() in doc, (fn.__name__, ev)
    r = fn(**{ev_id: "v" for ev_id in [p for p in inspect.signature(fn).parameters if p not in ("extra",)][:1]})
    assert r["tool"] == ev, (r["tool"], ev)
    assert list(r["args"].keys())[0] == ev, r["args"]
assert not os.path.exists(marker), "injected code ran"
`
	evJSON := mustJSON(t, evil)
	if outb, err := exec.Command(py, "-I", "-c", check, mod, dir, marker, evJSON).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s\n--- module ---\n%s", err, outb, out)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := jsonMarshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func jsonMarshal(v any) ([]byte, error) { return json.Marshal(v) }
