package leanplan

import (
	"strings"
	"testing"

	"github.com/iodesystems/agentkit/taskgraph"
)

func TestLintStep(t *testing.T) {
	for _, c := range []struct {
		name, dw, want string
		files          string
	}{
		{"none", "", "no done when", ""},
		{"prose with command", "go test ./parser passes", "write `go test ./parser` in backticks", ""},
		{"prose make", "make -C /app test passes", "write `make -C /app test` in backticks", ""},
		{"prose only", "the parser handles empty input", "prose only", ""},
		{"vague", "the converted code works", "vague", ""},
		{"exist test -f", "`test -f out.txt`", "tests only that something exists", ""},
		{"exist ls", "`ls dist/`", "tests only that something exists", ""},
		{"exist bracket", "`[ -e a.out ]`", "tests only that something exists", ""},
		{"marker", "`grep -q PASS result.txt`", "marker word", ""},
		{"self attested", "`cat report.md`", "writes itself", "report.md"},
		{"good", "`go test ./parser` passes", "", ""},
		{"good grep of source", "`grep -c Foo src/a.go`", "", ""},
	} {
		n := &taskgraph.Node{ID: "1", Title: "t", DoneWhen: c.dw}
		if c.files != "" {
			SetMeta(n, MetaFiles, c.files)
		}
		got := strings.Join(LintStep(n), "\n")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q: got %q, want %q", c.name, c.dw, got, c.want)
		}
	}
}

func TestLint_SkipsClosed(t *testing.T) {
	g := &taskgraph.Graph{Nodes: []*taskgraph.Node{
		{ID: "1", Title: "a", DoneWhen: "it works", Status: taskgraph.Done},
		{ID: "2", Title: "b", DoneWhen: "it works"},
	}}
	out := Lint(g)
	if len(out) != 1 || !strings.HasPrefix(out[0], "step 2: ") {
		t.Errorf("%q", out)
	}
}
