package gencache

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/mcpx/schema"
)

func load(t *testing.T, name string) []*schema.Doc {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "testdata", "tools", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	docs, err := schema.ParseToolsList(raw)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func mkDocs(t *testing.T, desc string) []*schema.Doc {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"tools": []any{map[string]any{
		"name": "echo", "description": desc,
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"msg": map[string]any{"type": "string"}}},
	}}})
	docs, err := schema.ParseToolsList(raw)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func TestHitMiss(t *testing.T) {
	c := &Cache{Root: t.TempDir()}
	docs := load(t, "everything")
	b1, err := c.Get("every-thing", Python, docs)
	if err != nil {
		t.Fatal(err)
	}
	if b1.Import != "dun_mcp.servers.every_thing" || !strings.HasSuffix(b1.Path, "every_thing.py") || b1.Generator != Generator || b1.ToolsHash != schema.ToolsHash(docs) {
		t.Fatalf("%+v", b1)
	}
	fi, _ := os.Stat(b1.Path)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	di, _ := os.Stat(filepath.Dir(b1.Path))
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", di.Mode())
	}
	// Hit: tamper the file; Get must not regenerate.
	if err := os.WriteFile(b1.Path, []byte("sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	b2, err := c.Get("every-thing", Python, docs)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(b2.Path); string(got) != "sentinel" {
		t.Fatal("regenerated on a hit")
	}
	// Other lang and changed tools miss.
	bt, err := c.Get("every-thing", TS, docs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(bt.Path, ".js") || len(bt.Files) != 2 || bt.Import != "@iodesystems/dun-mcp/servers/every-thing.js" {
		t.Fatalf("%+v", bt)
	}
	b3, _ := c.Get("every-thing", Python, load(t, "raglit"))
	if filepath.Dir(b3.Path) == filepath.Dir(b1.Path) {
		t.Fatal("different tools share a dir")
	}
	// A missing file under a marker is a miss.
	os.Remove(bt.Files[0])
	if bt2, err := c.Get("every-thing", TS, docs); err != nil || len(bt2.Files) != 2 {
		t.Fatal(err)
	}
	if _, err := os.Stat(bt.Files[0]); err != nil {
		t.Fatal("not regenerated")
	}
	if _, err := c.Get("x", "ruby", docs); err == nil {
		t.Fatal("bad lang accepted")
	}
}

func TestGeneratorBump(t *testing.T) {
	root := t.TempDir()
	docs := load(t, "raglit")
	a, _ := (&Cache{Root: root, Generator: "g1"}).Get("s", Python, docs)
	b, _ := (&Cache{Root: root, Generator: "g2"}).Get("s", Python, docs)
	if a.Path == b.Path || b.Generator != "g2" {
		t.Fatalf("%s %s", a.Path, b.Path)
	}
	if got, _ := os.ReadFile(b.Path); !strings.Contains(string(got), "generator g2") {
		t.Fatal("header lacks generator")
	}
}

func TestConcurrentGet(t *testing.T) {
	c := &Cache{Root: t.TempDir()}
	docs := load(t, "everything")
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lang := Python
			if i%2 == 1 {
				lang = TS
			}
			b, err := c.Get("s", lang, docs)
			if err != nil {
				errs <- err
				return
			}
			for _, f := range b.Files {
				if d, err := os.ReadFile(f); err != nil || len(d) == 0 {
					errs <- fmt.Errorf("bad file %s: %v", f, err)
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	des, _ := os.ReadDir(filepath.Join(c.Root, Python, c.key("s", schema.ToolsHash(docs))))
	for _, de := range des {
		if strings.HasPrefix(de.Name(), ".tmp-") {
			t.Errorf("leftover %s", de.Name())
		}
	}
}

func TestInvalidate(t *testing.T) {
	c := &Cache{Root: t.TempDir()}
	docs := load(t, "raglit")
	a, _ := c.Get("a", Python, docs)
	b, _ := c.Get("b", Python, docs)
	c.Get("a", TS, docs)
	if err := c.Invalidate("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.Path); err == nil {
		t.Fatal("a kept")
	}
	if _, err := os.Stat(b.Path); err != nil {
		t.Fatal("b removed")
	}
	if _, err := os.Stat(filepath.Join(c.Root, TS)); err == nil {
		if es, _ := os.ReadDir(filepath.Join(c.Root, TS)); len(es) != 0 {
			t.Fatal("ts key dir left")
		}
	}
}

func TestPrune(t *testing.T) {
	c := &Cache{Root: t.TempDir(), Keep: 2}
	var bs []*Binding
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 5; i++ {
		b, err := c.Get("s", Python, mkDocs(t, fmt.Sprint("v", i)))
		if err != nil {
			t.Fatal(err)
		}
		ok := strings.TrimSuffix(b.Path, ".py") + ".ok"
		ts := base.Add(time.Duration(i) * time.Minute)
		os.Chtimes(ok, ts, ts)
		bs = append(bs, b)
	}
	other, _ := c.Get("o", Python, mkDocs(t, "v0"))
	if err := c.Prune([]Ref{{"s", Python, bs[0].ToolsHash}}); err != nil {
		t.Fatal(err)
	}
	exists := func(b *Binding) bool { _, err := os.Stat(b.Path); return err == nil }
	want := []bool{true, false, false, true, true} // pinned 0, newest 3 and 4
	for i, b := range bs {
		if exists(b) != want[i] {
			t.Errorf("v%d exists=%v want %v", i, exists(b), want[i])
		}
	}
	if !exists(other) {
		t.Error("other server's module pruned")
	}
	if err := (&Cache{Root: filepath.Join(t.TempDir(), "none")}).Prune(nil); err != nil {
		t.Fatal(err)
	}
}

func TestLink(t *testing.T) {
	c := &Cache{Root: t.TempDir()}
	lib := t.TempDir()
	e := []Entry{{"alpha", mkDocs(t, "a")}, {"beta-2", mkDocs(t, "b")}}
	if _, err := c.Link(lib, Python, e); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Link(lib, TS, e[:1]); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"python/dun_mcp/servers/__init__.py", "python/dun_mcp/servers/alpha.py", "python/dun_mcp/servers/beta_2.py",
		"node/@iodesystems/dun-mcp/servers/alpha.js", "node/@iodesystems/dun-mcp/servers/alpha.d.ts"} {
		if _, err := os.Stat(filepath.Join(lib, p)); err != nil {
			t.Error(err)
		}
	}
	// Re-link with fewer servers drops the removed one.
	if _, err := c.Link(lib, Python, e[:1]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(lib, "python/dun_mcp/servers/beta_2.py")); err == nil {
		t.Error("stale module kept")
	}
	// Copies survive Invalidate.
	c.Invalidate("alpha")
	if _, err := os.Stat(filepath.Join(lib, "python/dun_mcp/servers/alpha.py")); err != nil {
		t.Error("link lost")
	}
	if _, err := c.Link(lib, Python, []Entry{{"a-b", nil}, {"a_b", nil}}); err == nil {
		t.Error("collision accepted")
	}
}

// Two sessions share the cache: one's server changes (Invalidate) while
// the other links the same module. The link never fails on a file the
// invalidate removed under it (aw4 i_1mb61mbj85hmyvytfrhwtn: "open
// .../fake.js: no such file or directory").
func TestLinkWhileInvalidated(t *testing.T) {
	t.Parallel()
	c := &Cache{Root: t.TempDir()}
	e := []Entry{{"fake", mkDocs(t, "a")}}
	const links, rounds = 4, 15
	stop := make(chan struct{})
	var inv sync.WaitGroup
	inv.Add(1)
	go func() {
		defer inv.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = c.Invalidate("fake")
			}
		}
	}()
	var wg sync.WaitGroup
	errs := make(chan error, links*rounds)
	for i := 0; i < links; i++ {
		lib := t.TempDir()
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				for _, lang := range []string{TS, Python} {
					if _, err := c.Link(lib, lang, e); err != nil {
						errs <- fmt.Errorf("%s round %d: %w", lang, r, err)
					}
				}
			}
		}()
	}
	wg.Wait()
	close(stop)
	inv.Wait()
	close(errs)
	n := 0
	for err := range errs {
		if n++; n <= 3 {
			t.Error(err)
		}
	}
	if n > 0 {
		t.Errorf("%d of %d links failed", n, links*rounds*2)
	}
}

func TestPythonImportable(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	c := &Cache{Root: t.TempDir()}
	lib := t.TempDir()
	if _, err := c.Link(lib, Python, []Entry{{"every-thing", load(t, "everything")}, {"rag", load(t, "raglit")}}); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(lib, "python", "dun_mcp")
	os.WriteFile(filepath.Join(pkg, "__init__.py"), nil, 0o600)
	os.WriteFile(filepath.Join(pkg, "_runtime.py"), []byte("class McpError(Exception): pass\nclass Result: pass\ndef call_tool(*a, **k): return ('called', a, k)\n"), 0o600)
	cmd := exec.Command(py, "-I", "-c", "import sys; sys.path.insert(0, sys.argv[1]); import dun_mcp.servers.every_thing as m, dun_mcp.servers.rag; print(m.SERVER, m.TOOLS_HASH)", filepath.Join(lib, "python"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	} else if !strings.HasPrefix(string(out), "every-thing ") {
		t.Fatalf("%s", out)
	}
}

func TestNodeImportable(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	c := &Cache{Root: t.TempDir()}
	lib := t.TempDir()
	if _, err := c.Link(lib, TS, []Entry{{"every-thing", load(t, "everything")}}); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(lib, "node", "@iodesystems", "dun-mcp")
	os.WriteFile(filepath.Join(pkg, "package.json"), []byte(`{"name":"@iodesystems/dun-mcp","type":"module","exports":{"./runtime":"./runtime.js","./servers/*":"./servers/*"}}`), 0o600)
	os.WriteFile(filepath.Join(pkg, "runtime.js"), []byte("export class McpError extends Error {}\nexport async function callTool(){ return 1 }\n"), 0o600)
	root := t.TempDir()
	if err := os.Symlink(filepath.Join(lib, "node"), filepath.Join(root, "node_modules")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "main.mjs"), []byte("import * as m from '@iodesystems/dun-mcp/servers/every-thing.js'; console.log(Object.keys(m).length > 1)\n"), 0o600)
	cmd := exec.Command(node, "main.mjs")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "true" {
		t.Fatalf("%v\n%s", err, out)
	}
}

// PruneAtMost prunes once per interval per root.
func TestPruneAtMost(t *testing.T) {
	c := &Cache{Root: t.TempDir(), Keep: 1}
	get := func(v string) *Binding {
		b, err := c.Get("s", Python, mkDocs(t, v))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	exists := func(b *Binding) bool { _, err := os.Stat(b.Path); return err == nil }
	a := get("a")
	old := time.Now().Add(-time.Hour)
	os.Chtimes(strings.TrimSuffix(a.Path, ".py")+".ok", old, old)
	get("b")
	if err := c.PruneAtMost(time.Hour, nil); err != nil || exists(a) {
		t.Fatalf("first prune: %v, a kept %v", err, exists(a))
	}
	a = get("a")
	os.Chtimes(strings.TrimSuffix(a.Path, ".py")+".ok", old, old)
	if err := c.PruneAtMost(time.Hour, nil); err != nil || !exists(a) {
		t.Errorf("second prune within the hour ran: %v", err)
	}
}

// Servers "a-b" and "a_b" share a module name; with the same tools each
// still gets a module that names itself, not the other.
func TestKeyHasServer(t *testing.T) {
	c := &Cache{Root: t.TempDir()}
	for _, lang := range []string{Python, TS} {
		docs := mkDocs(t, "v0")
		x, err := c.Get("a-b", lang, docs)
		if err != nil {
			t.Fatal(err)
		}
		y, err := c.Get("a_b", lang, docs)
		if err != nil {
			t.Fatal(err)
		}
		if x.Path == y.Path {
			t.Fatalf("%s: one module for both: %s", lang, x.Path)
		}
		for _, b := range []*Binding{x, y} {
			src, _ := os.ReadFile(b.Path)
			if !strings.Contains(string(src), `"`+b.Server+`"`) {
				t.Errorf("%s: %s's module does not name it:\n%s", lang, b.Server, src)
			}
		}
	}
}
