package harness

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// kitBuiltin is a built-in the start path has never heard of: registered
// through the interface alone (MG, built-in registration).
type kitBuiltin struct{}

func (kitBuiltin) ID() string                                  { return "kitlsp" }
func (kitBuiltin) Instance() (string, string)                  { return mcpserver.InstanceSession, "a test's" }
func (kitBuiltin) Server(workspace, _ string) mcpserver.Server { return mcpserver.Server{ID: "kitlsp"} }
func (kitBuiltin) ProbesIndex() bool                           { return true }
func (kitBuiltin) StartArgs(host mcpserver.StartHost) []string {
	return append(host.LSPSwitches(), "--from-builtin")
}

// A built-in's start asks the built-in interface: a server registered
// only through it has its binary probed for the index protocol (though
// not named poly-lsp-mcp) and its start args appended, with no id of its
// own anywhere in the start path. Not parallel: the registration is
// process-wide.
func TestBuiltin_StartGoesThroughInterface(t *testing.T) {
	defer mcpserver.RegisterBuiltin(kitBuiltin{})()
	testHome(t)
	ws := t.TempDir()
	cmd, log := fakeBin(t, "kit-mcp", "poly-lsp", fakeIndexEnv+"=ready", fakeDaemonEnv+"=anyroot")
	ctx := context.Background()
	h, err := Start(ctx, Config{Workspace: ws, Client: &scriptRunner{},
		Servers: []mcpserver.Server{{ID: "kitlsp", Command: cmd, Args: []string{"mcp", "--root", ws}, Autostart: true}}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.WaitServers(ctx)
	a := argLines(log)
	if len(a) != 1 {
		t.Fatalf("spawns: %q\n%s", a, strings.Join(fakeLog(log), "\n"))
	}
	// --daemon is what the probe found in the binary's help.
	if !strings.Contains(a[0], " --daemon") {
		t.Errorf("the built-in's binary was not probed for the index protocol (no --daemon): %q", a[0])
	}
	if !strings.Contains(a[0], " --from-builtin") {
		t.Errorf("the built-in's start args are not in the argv: %q", a[0])
	}
	if in, _, ok := mcpserver.BuiltinInstance("kitlsp"); !ok || in != mcpserver.InstanceSession {
		t.Errorf("the fixed instance is not the built-in's: %q %v", in, ok)
	}
}

// The structure built-in (dun mcp structure) starts with the session's
// plan file, whose edits it checks (structureServer.StartArgs).
func TestBuiltin_StructureStartsWithThePlanFile(t *testing.T) {
	parallel(t)
	testHome(t)
	ws := t.TempDir()
	cmd, log := fakeBin(t, "dun", "poly-lsp", fakeIndexEnv+"=ready") // =ready: it logs its args
	ctx := context.Background()
	h, err := Start(ctx, Config{Workspace: ws, Client: &scriptRunner{},
		Servers: []mcpserver.Server{{ID: mcpserver.ServerStructure, Command: cmd, Args: []string{"mcp", "structure", "--root", ws}, Autostart: true}}})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.WaitServers(ctx)
	a := argLines(log)
	if len(a) != 1 || !strings.HasSuffix(a[0], "mcp structure --root "+ws+" --plan "+h.planPath()) {
		t.Fatalf("spawns: %q", a)
	}
	if got := (startHost{h: h}).PlanFile(); got != h.planPath() {
		t.Errorf("PlanFile %q", got)
	}
}

// The start path compares no server ids: what it does differently for a
// built-in it asks the built-in interface (mcpserver/builtin.go). A ratchet
// on the source: no `.ID ==` / `!=`, and no built-in id or id-keyed
// predicate, in the functions a start runs through.
func TestStartPath_ComparesNoServerIDs(t *testing.T) {
	parallel(t)
	startPath := map[string][]string{
		"servers_runtime.go": {"startServer"},
		"indexstate.go":      {"asksIndex", "speaksIndex"},
	}
	idNames := []string{"ServerCode", "ServerDocs", "IsBuiltin", "BuiltinInstance"}
	for file, funcs := range startPath {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || !slices.Contains(funcs, fn.Name.Name) {
				continue
			}
			found[fn.Name.Name] = true
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.BinaryExpr:
					if n.Op != token.EQL && n.Op != token.NEQ {
						break
					}
					for _, side := range []ast.Expr{n.X, n.Y} {
						if sel, ok := side.(*ast.SelectorExpr); ok && sel.Sel.Name == "ID" {
							t.Errorf("%s: %s compares a server id", fset.Position(n.Pos()), fn.Name.Name)
						}
					}
				case *ast.SelectorExpr:
					if x, ok := n.X.(*ast.Ident); ok && x.Name == "mcpserver" && slices.Contains(idNames, n.Sel.Name) {
						t.Errorf("%s: %s names mcpserver.%s", fset.Position(n.Pos()), fn.Name.Name, n.Sel.Name)
					}
				}
				return true
			})
		}
		for _, fn := range funcs {
			if !found[fn] {
				t.Errorf("%s: no func %s (moved? update this ratchet)", file, fn)
			}
		}
	}
}
