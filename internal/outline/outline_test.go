package outline

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden")

func render(t *testing.T, name string, src []byte, layers ...*Rules) (*Tree, string) {
	t.Helper()
	tr := Parse(name, src, "")
	return tr, Render(tr, Resolve(append([]*Rules{&Builtin}, layers...), name, tr.Format))
}

// TestGolden: every testdata/sample.* has its outline in sample.*.golden
// (go test ./internal/outline -update rewrites them).
func TestGolden(t *testing.T) {
	files, _ := filepath.Glob("testdata/sample.*")
	for _, f := range files {
		if strings.HasSuffix(f, ".golden") {
			continue
		}
		t.Run(filepath.Base(f), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			tr, got := render(t, filepath.Base(f), src)
			if tr.Format == "text" && !strings.HasSuffix(f, ".txt") {
				t.Errorf("%s fell back to text: %s", f, tr.Note)
			}
			if *update {
				_ = os.WriteFile(f+".golden", []byte(got+"\n"), 0o644)
				return
			}
			want, _ := os.ReadFile(f + ".golden")
			if got+"\n" != string(want) {
				t.Errorf("outline of %s:\n%s\nwant:\n%s", f, got, want)
			}
		})
	}
}

// Every node's byte range is inside the file and its lines match its bytes.
func TestRangesConsistent(t *testing.T) {
	files, _ := filepath.Glob("testdata/sample.*")
	for _, f := range files {
		if strings.HasSuffix(f, ".golden") {
			continue
		}
		src, _ := os.ReadFile(f)
		tr := Parse(f, src, "")
		ls := newLines(src)
		tr.walk(func(n *Node, _ int) {
			if n.From < 0 || n.To > len(src) || n.From >= n.To {
				t.Errorf("%s %s: bytes %d-%d of %d", f, n.ID, n.From, n.To, len(src))
				return
			}
			if ls.lineOf(n.From) != n.Start || ls.lineOf(n.To-1) != n.End {
				t.Errorf("%s %s: lines %d-%d, bytes on %d-%d", f, n.ID, n.Start, n.End, ls.lineOf(n.From), ls.lineOf(n.To-1))
			}
		})
	}
}

func goFuncs(n int) []byte {
	var b strings.Builder
	b.WriteString("package p\n\n")
	for i := range n {
		if i%5 == 4 {
			fmt.Fprintf(&b, "type T%d int\n\n", i)
		} else {
			fmt.Fprintf(&b, "func F%d() {}\n\n", i)
		}
	}
	return []byte(b.String())
}

// Carl's case: 34 direct children are summarized.
func TestSummaryOf34(t *testing.T) {
	_, got := render(t, "p.go", goFuncs(34))
	lines := strings.Split(got, "\n")
	if len(lines) != 1+20+1 {
		t.Fatalf("want header, 20 nodes, a summary; got %d lines:\n%s", len(lines), got)
	}
	want := "… 14 more: 12 func, 2 type (lines 43-69)"
	if lines[len(lines)-1] != want {
		t.Errorf("summary %q, want %q", lines[len(lines)-1], want)
	}
	// 30 is not summarized.
	if _, got := render(t, "p.go", goFuncs(30)); strings.Contains(got, "more:") {
		t.Errorf("30 children summarized:\n%s", got)
	}
}

func TestCollapseSingle(t *testing.T) {
	src := []byte(`{"a": {"b": {"c": {"d": 1, "e": 2}}}, "z": 0}`)
	_, got := render(t, "x.json", src)
	if !strings.Contains(got, "\n$.a.b.c  object") || strings.Contains(got, "\n$.a  object") {
		t.Errorf("a/b/c not collapsed:\n%s", got)
	}
	off := false
	_, got = render(t, "x.json", src, &Rules{Default: Rule{CollapseSingle: &off}})
	if !strings.Contains(got, "\n$.a  object") {
		t.Errorf("collapse off still collapsed:\n%s", got)
	}
	// collapseMax bounds the chain.
	one := 1
	_, got = render(t, "x.json", src, &Rules{Default: Rule{CollapseMax: &one}})
	if !strings.Contains(got, "\n$.a.b  object") {
		t.Errorf("collapseMax 1:\n%s", got)
	}
}

func TestDepthAndLineBudget(t *testing.T) {
	src := []byte("# A\n## B\n### C\n#### D\n## E\n")
	one := 1
	_, got := render(t, "x.md", src, &Rules{Default: Rule{MaxDepth: &one}})
	if !strings.Contains(got, "# A  1-5 27B (+2)") {
		t.Errorf("depth 1:\n%s", got)
	}
	// 100 sections of 3 subsections each: 400 lines at depth 2, so depth 1.
	var b strings.Builder
	for i := range 100 {
		fmt.Fprintf(&b, "## S%d\n### a\n### b\n### c\n", i)
	}
	many := 500
	_, got = render(t, "x.md", []byte(b.String()), &Rules{Default: Rule{MaxChildren: &many, ShowChildren: &many}})
	if !strings.Contains(got, "1 of 2 levels (line budget 200)") || strings.Contains(got, "### a") {
		t.Errorf("budget:\n%s", got[:min(len(got), 400)])
	}
}

func TestRulesPrecedence(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home.json")
	ws := filepath.Join(dir, "ws.json")
	_ = os.WriteFile(home, []byte(`{"default": {"maxChildren": 5, "showChildren": 2, "maxLines": 50},
		"formats": {"go": {"maxDepth": 1}}}`), 0o644)
	_ = os.WriteFile(ws, []byte(`{"formats": {"go": {"showChildren": 3}},
		"globs": [{"glob": "gen/**", "exclude": ["type"]}, {"glob": "*.tmpl", "format": "html"}]}`), 0o644)
	h, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	w, err := Load(ws)
	if err != nil {
		t.Fatal(err)
	}
	layers := []*Rules{&Builtin, h, w}
	s := Resolve(layers, "a/p.go", "go")
	if s.MaxChildren != 5 || s.ShowChildren != 3 || s.MaxDepth != 1 || s.MaxLines != 50 || s.CollapseSingle {
		t.Errorf("a/p.go: %+v", s)
	}
	if s := Resolve(layers, "gen/x/p.go", "go"); len(s.Exclude) != 1 {
		t.Errorf("gen glob: %+v", s)
	}
	if s := Resolve(layers, "a/p.md", "markdown"); s.ShowChildren != 2 || s.MaxDepth != 6 {
		t.Errorf("markdown: %+v", s)
	}
	if f := FormatFor(layers, "web/page.tmpl"); f != "html" {
		t.Errorf("format for .tmpl: %q", f)
	}
	tr := Parse("gen/p.go", goFuncs(10), "")
	got := Render(tr, Resolve(layers, "gen/p.go", "go"))
	if strings.Contains(got, "type T") || !strings.Contains(got, "… 5 more: 5 func") {
		t.Errorf("rules not applied:\n%s", got)
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"syntax":  "{\n\"default\": {\n}}}",
		"unknown": `{"default": {"maxKids": 3}}`,
		"format":  `{"formats": {"rust": {}}}`,
		"glob":    `{"globs": [{"format": "go"}]}`,
	} {
		f := filepath.Join(dir, name+".json")
		_ = os.WriteFile(f, []byte(body), 0o644)
		if r, err := Load(f); err == nil || r != nil || !strings.Contains(err.Error(), f) {
			t.Errorf("%s: %v, %v", name, r, err)
		}
	}
	if r, err := Load(filepath.Join(dir, "none.json")); r != nil || err != nil {
		t.Errorf("missing file: %v %v", r, err)
	}
}

func TestFindAndReplace(t *testing.T) {
	src, _ := os.ReadFile("testdata/sample.go")
	tr := Parse("sample.go", src, "")
	n, err := tr.Find("func (*Box) Len")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(src[n.From:n.To]); got != "func (b *Box) Len() int {\n\treturn len(b.Items)\n}\n" {
		t.Errorf("node text %q", got)
	}
	out := Replace(src, n, "func (b *Box) Len() int { return 0 }")
	tr2 := Parse("sample.go", out, "")
	n2, err := tr2.Find("func (*Box) Len")
	if err != nil || string(out[n2.From:n2.To]) != "func (b *Box) Len() int { return 0 }\n" {
		t.Errorf("after replace: %v %q", err, out)
	}
	// A unique last segment finds the node; an ambiguous one lists them.
	if n, err := tr.Find("Items"); err != nil || n.ID != "type Box/Items" {
		t.Errorf("suffix: %v %v", n, err)
	}
	_, err = tr.Find("func Lenn")
	if err == nil || !strings.Contains(err.Error(), "closest:") || !strings.Contains(err.Error(), "func (*Box) Len") {
		t.Errorf("unknown id: %v", err)
	}
	js := Parse("x.json", []byte(`{"deps": [{"name": "a"}]}`), "")
	if n, err := js.Find("deps[0].name"); err != nil || n.ID != "$.deps[0].name" {
		t.Errorf("json without $: %v %v", n, err)
	}
	if n, _ := js.Find("$.deps[0].name"); string(Replace([]byte(`{"deps": [{"name": "a"}]}`), n, `"name": "b"`)) != `{"deps": [{"name": "b"}]}` {
		t.Errorf("json replace")
	}
}

func TestDuplicateIDs(t *testing.T) {
	tr := Parse("x.md", []byte("## A\n## A\n## A\n"), "")
	var ids []string
	tr.walk(func(n *Node, _ int) { ids = append(ids, n.ID) })
	if strings.Join(ids, ",") != "## A,## A~2,## A~3" {
		t.Errorf("ids %v", ids)
	}
}

func TestBadInputFallsBack(t *testing.T) {
	tr := Parse("x.json", []byte("{\"a\": 1,\n\n\"b\" 2}\n"), "")
	if tr.Format != "text" || !strings.Contains(tr.Note, "json did not parse (line 3") {
		t.Errorf("format %s note %q", tr.Format, tr.Note)
	}
	if tr := Parse("x.txt", []byte("one line\n"), ""); tr.Note != "no structure found" {
		t.Errorf("one block: %q", tr.Note)
	}
}

func TestDir(t *testing.T) {
	var es []Entry
	for i := range 34 {
		es = append(es, Entry{Rel: fmt.Sprintf("internal/pkg/f%02d.go", i), Size: 100})
	}
	es = append(es, Entry{Rel: "README.md", Size: 50}, Entry{Rel: "cmd/dun/main.go", Size: 10}, Entry{Rel: "docs/a.md", Size: 5}, Entry{Rel: "docs/b.txt", Size: 5})
	tr := Dir(".", es)
	got := Render(tr, Resolve([]*Rules{&Builtin}, ".", "dir"))
	for _, want := range []string{
		"./: directory, 38 files, 3.4K",
		"\ncmd/dun/main.go  10B",         // a chain of one child is one line
		"\ninternal/pkg/  3.3K 34 files", // internal/ has one child
		"\n  internal/pkg/f00.go  100B",
		"\n  … 14 more: 14 go",
		"\ndocs/  10B 2 files",
		"\nREADME.md  50B",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("dir outline lacks %q:\n%s", want, got)
		}
	}
	if n, err := tr.Find("internal/pkg/f03.go"); err != nil || n.Size != 100 {
		t.Errorf("find file: %v %v", n, err)
	}
}

func TestList(t *testing.T) {
	var es []Entry
	for i := range 32 {
		es = append(es, Entry{Rel: fmt.Sprintf("f%02d.go", i), Size: 10})
	}
	es = append(es, Entry{Rel: "sub/a.go", Size: 5}, Entry{Rel: "sub/deep/b.go", Size: 5}, Entry{Rel: "z/c.md", Size: 1})
	got := List(Dir("pkg", es), Resolve([]*Rules{&Builtin}, "pkg", "dir"))
	want := "pkg/: 2 dirs, 32 files (35 files under it, 331B)\nsub/  2 files 10B\nz/  1 file 1B\n"
	if !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "\nf17.go  10B\n… 14 more: 0 dirs, 14 files") {
		t.Errorf("list:\n%s", got)
	}
}

// The budget is breadth first: every top-level entry shows before any
// deeper level, and a level of many alike files is summarized at any depth.
func TestDirBudgetBreadthFirst(t *testing.T) {
	var es []Entry
	for i := range 25 {
		for j := range 12 {
			es = append(es, Entry{Rel: fmt.Sprintf("d%02d/s%02d/f.go", i, j), Size: 1})
		}
	}
	for i := range 400 {
		es = append(es, Entry{Rel: fmt.Sprintf("web/dist2/gen/m%03d.js", i), Size: 1})
	}
	got := Render(Dir(".", es), Resolve([]*Rules{&Builtin}, ".", "dir"))
	lines := strings.Split(got, "\n")
	if len(lines) > 201 || !strings.Contains(got, "\nd24/") || !strings.Contains(got, "\nweb/dist2/gen/") {
		t.Fatalf("%d lines:\n%s", len(lines), got)
	}
	if !strings.Contains(got, "levels (line budget 200)") || strings.Contains(got, "/f.go") {
		t.Errorf("deeper levels not dropped first:\n%s", got)
	}
	// 400 .js at depth 3 when shown: summarized.
	got = Render(Dir("web", es[300:]), Resolve([]*Rules{&Builtin}, "web", "dir"))
	if !strings.Contains(got, "… 380 more: 380 js") {
		t.Errorf("deep summary:\n%s", got)
	}
}

func TestSkipReason(t *testing.T) {
	s := Resolve([]*Rules{&Builtin}, ".", "dir")
	none := func(string) bool { return false }
	for name, want := range map[string]string{"node_modules": "dependencies", "x.egg-info": "generated", "env": "", "target": "", "src": ""} {
		if got := s.SkipReason(name, none); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if got := s.SkipReason("target", func(f string) bool { return f == "../Cargo.toml" }); got != "build output" {
		t.Errorf("target beside Cargo.toml: %q", got)
	}
}
