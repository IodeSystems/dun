package schema

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite testdata/*.golden")

// snapshots are the tools/list results under internal/mcpx/testdata/tools:
// real servers captured over stdio, plus edge-cases.json (hand-written).
func snapshots(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../testdata/tools/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no snapshots: %v", err)
	}
	return files
}

// fallbacks counts fallback Any nodes reachable from a schema.
func fallbacks(s *Schema) int {
	if s == nil {
		return 0
	}
	n := countFallback(s.Root)
	for _, d := range s.Defs {
		n += countFallback(d)
	}
	return n
}

func countFallback(n Node) int {
	c := 0
	if Fallback(n) {
		c++
	}
	switch n := n.(type) {
	case *Array:
		c += countFallback(n.Items)
	case *Object:
		for _, p := range n.Props {
			c += countFallback(p.Node)
		}
		if n.Additional != nil {
			c += countFallback(n.Additional)
		}
	case *Map:
		if n.Keys != nil {
			c += countFallback(n.Keys)
		}
		c += countFallback(n.Values)
	case *Union:
		for _, v := range n.Variants {
			c += countFallback(v)
		}
	}
	return c
}

func TestGolden(t *testing.T) {
	for _, f := range snapshots(t) {
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			docs, err := ParseToolsList(raw)
			if err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			withFallback, nodes := 0, 0
			for _, d := range docs {
				n := fallbacks(d.Input) + fallbacks(d.Output)
				nodes += n
				if n > 0 {
					withFallback++
				}
			}
			fmt.Fprintf(&b, "# %d tools, %d with a fallback, %d fallback nodes\n", len(docs), withFallback, nodes)
			for _, d := range docs {
				b.WriteString("\n")
				b.WriteString(DumpDoc(d))
			}
			got := b.String()
			path := filepath.Join("testdata", name+".golden")
			if *update {
				if err := os.MkdirAll("testdata", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v (run go test -update)", err)
			}
			if got != string(want) {
				t.Errorf("%s differs from golden (go test ./internal/mcpx/schema -update to rewrite)\n%s", path, firstDiff(string(want), got))
			}
		})
	}
}

// TestRealSnapshotsNoFallback pins the measured fallback rate on the real
// server snapshots: zero today. A new snapshot with fallbacks should be a
// deliberate change to this test.
func TestRealSnapshotsNoFallback(t *testing.T) {
	tools, bad := 0, 0
	for _, f := range snapshots(t) {
		if filepath.Base(f) == "edge-cases.json" {
			continue
		}
		raw, _ := os.ReadFile(f)
		docs, err := ParseToolsList(raw)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range docs {
			tools++
			if fallbacks(d.Input)+fallbacks(d.Output) > 0 {
				bad++
				t.Errorf("%s/%s falls back: %v", filepath.Base(f), d.Name, d.Warnings)
			}
		}
	}
	t.Logf("real snapshots: %d tools, %d with a fallback", tools, bad)
}

func firstDiff(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) || i < len(bl); i++ {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			return fmt.Sprintf("line %d:\n- %s\n+ %s", i+1, x, y)
		}
	}
	return ""
}
