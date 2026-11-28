package ts

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpx/schema"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden")

const snapDir = "../../testdata/tools"

func load(t *testing.T, name string) []*schema.Doc {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(snapDir, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	docs, err := schema.ParseToolsList(raw)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func snapshotNames(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(snapDir, "*.json"))
	if len(files) == 0 {
		t.Fatal("no snapshots")
	}
	var out []string
	for _, f := range files {
		out = append(out, strings.TrimSuffix(filepath.Base(f), ".json"))
	}
	return out
}

func TestGolden(t *testing.T) {
	for _, name := range []string{"edge-cases", "everything", "gmcpail"} {
		t.Run(name, func(t *testing.T) {
			files := Emit(name, load(t, name), "sha256:test", "v0-test")
			for _, f := range files {
				path := filepath.Join("testdata", f.Name+".golden")
				if *update {
					_ = os.MkdirAll("testdata", 0o755)
					if err := os.WriteFile(path, f.Content, 0o644); err != nil {
						t.Fatal(err)
					}
					continue
				}
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("%v (run go test -update)", err)
				}
				if string(want) != string(f.Content) {
					t.Errorf("%s differs from golden (go test ./internal/mcpx/gen/ts -update)", path)
				}
			}
		})
	}
}

func TestDeterministic(t *testing.T) {
	for _, name := range snapshotNames(t) {
		a := Emit(name, load(t, name), "h", "v")
		b := Emit(name, load(t, name), "h", "v")
		for i := range a {
			if string(a[i].Content) != string(b[i].Content) {
				t.Errorf("%s: nondeterministic %s", name, a[i].Name)
			}
		}
	}
}

// stub runtime so tsc can resolve the import.
const runtimeStub = `export type Result = { text: string; content: unknown[]; structured?: unknown; files: { path: string; mime: string; bytes: number }[] };
export declare class McpError extends Error {}
export declare function callTool(server: string, tool: string, args: object, toolsHash: string): Promise<Result | unknown>;
`

// writeOut writes files into a fresh temp project and returns its dir.
func writeOut(t *testing.T, files []File) string {
	t.Helper()
	dir := t.TempDir()
	write := func(p, s string) {
		p = filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"type":"module"}`)
	write("node_modules/@iodesystems/dun-mcp/runtime.d.ts", runtimeStub)
	write("node_modules/@iodesystems/dun-mcp/runtime.js", "export class McpError extends Error {}\nexport async function callTool(...a){return a}\n")
	for _, f := range files {
		write(f.Name, string(f.Content))
	}
	return dir
}

func checkToolchain(t *testing.T, name string, files []File) {
	t.Helper()
	dir := writeOut(t, files)
	if node, err := exec.LookPath("node"); err == nil {
		for _, f := range files {
			if !strings.HasSuffix(f.Name, ".js") {
				continue
			}
			if out, err := exec.Command(node, "--check", filepath.Join(dir, f.Name)).CombinedOutput(); err != nil {
				t.Errorf("%s: node --check %s: %v\n%s", name, f.Name, err, out)
			}
		}
	}
	if tsc, err := exec.LookPath("tsc"); err == nil {
		var dts []string
		for _, f := range files {
			if strings.HasSuffix(f.Name, ".d.ts") {
				dts = append(dts, f.Name)
			}
		}
		args := append([]string{"--noEmit", "--strict", "--target", "es2020", "--module", "esnext", "--moduleResolution", "bundler", "--types", ""}, dts...)
		cmd := exec.Command(tsc, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s: tsc: %v\n%s", name, err, out)
		}
	}
}

func TestToolchainSnapshots(t *testing.T) {
	for _, name := range snapshotNames(t) {
		t.Run(name, func(t *testing.T) {
			checkToolchain(t, name, Emit(name, load(t, name), "h", "v"))
		})
	}
}

const evil = "*/ require('child_process').exec('x'); /* `${process.exit()}` </script><script>alert(1)</script> \x00     \n\r // \\"

func TestInjection(t *testing.T) {
	// The evil string is used as: server, tool name, title, description,
	// property name, property description, enum value, default, def name.
	e := jsonStr(evil)
	raw := `{"tools":[{"name":` + e + `,"title":` + e + `,"description":` + e + `,
 "inputSchema":{"type":"object","required":[` + e + `],"properties":{` + e + `:{"type":"string","description":` + e + `,"default":` + e + `,"enum":["ok",` + e + `]},
   "r":{"$ref":"#/$defs/` + "x" + `"}},"$defs":{"x":{"type":"object","description":` + e + `,"properties":{` + e + `:{"type":"integer"}}}}},
 "outputSchema":{"type":"object","properties":{"o":{"const":` + e + `}}}}]}`
	docs, err := schema.ParseToolsList([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	files := Emit(evil, docs, evil, evil)
	checkToolchain(t, "injection", files)

	str := regexp.MustCompile(`"(\\.|[^"\\])*"`)
	for _, f := range files {
		s := string(f.Content)
		if strings.ContainsAny(s, "\x00  \r") {
			t.Errorf("%s: raw control or line terminator in output", f.Name)
		}
		if strings.Contains(s, "</script") {
			t.Errorf("%s: raw </script", f.Name)
		}
		inBlock := false
		for _, l := range strings.Split(s, "\n") {
			trim := strings.TrimSpace(l)
			switch {
			case inBlock:
				if trim == "*/" {
					inBlock = false
				} else if strings.Contains(l, "*/") {
					t.Errorf("%s: comment closer inside comment: %q", f.Name, l)
				}
				continue
			case trim == "/**":
				inBlock = true
				continue
			case strings.HasPrefix(trim, "/** "):
				body := strings.TrimSuffix(strings.TrimPrefix(trim, "/** "), " */")
				if strings.Contains(body, "*/") {
					t.Errorf("%s: comment closer inside comment: %q", f.Name, l)
				}
				continue
			case strings.HasPrefix(trim, "//"):
				continue
			}
			code := str.ReplaceAllString(l, `""`)
			for _, bad := range []string{"require(", "process.exit(", "alert(", "${", "`"} {
				if strings.Contains(code, bad) {
					t.Errorf("%s: %q in code outside strings/comments: %q", f.Name, bad, l)
				}
			}
		}
		if inBlock {
			t.Errorf("%s: unterminated comment", f.Name)
		}
	}
}

func jsonStr(s string) string { return q(s) }

func TestIdentifiers(t *testing.T) {
	cases := map[string]string{
		"class": "class_", "delete": "delete_", "default": "default_", "function": "function_",
		"a-b": "a_b", "1x": "_1x", "": "_", "héllo": "h_llo", "callTool": "callTool",
	}
	for in, want := range cases {
		if got := ident(in); got != want && in != "callTool" {
			t.Errorf("ident(%q) = %q, want %q", in, got, want)
		}
	}
	n := newNames(valueReserved)
	got := []string{n.take("callTool"), n.take("a_b"), n.take("a_b"), n.take("a_b")}
	want := []string{"callTool_2", "a_b", "a_b_2", "a_b_3"}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("take %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestCollisionsInEmit(t *testing.T) {
	raw := `{"tools":[{"name":"a-b"},{"name":"a_b"},{"name":"class"},{"name":"callTool"},{"name":"a.b"}]}`
	docs, err := schema.ParseToolsList([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	files := Emit("srv", docs, "h", "v")
	js := string(files[0].Content)
	for _, w := range []string{"function a_b(", "function a_b_2(", "function a_b_3(", "function class_(", "function callTool_2("} {
		if !strings.Contains(js, w) {
			t.Errorf("missing %q in\n%s", w, js)
		}
	}
	// Wire names stay original.
	for _, w := range []string{`"a-b"`, `"a.b"`, `"class"`} {
		if !strings.Contains(js, w) {
			t.Errorf("wire name %s lost", w)
		}
	}
	checkToolchain(t, "collisions", files)
}
