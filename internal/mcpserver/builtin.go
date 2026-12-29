package mcpserver

import (
	"os"
	"sync"
)

// Built-in servers (MG, built-in registration): dun's own MCP servers,
// raglit and structure, are each one Builtin registered in one table
// (builtins). Whatever dun does differently for a built-in it asks the
// Builtin: its fixed instance (scope.go, the /mcp table), its server for a
// workspace (DefaultServers), and what a start adds to its argv (harness
// startServer).
// Neither the start path nor the scope code compares a server id with a
// built-in's.

// Builtin is one of dun's own servers.
type Builtin interface {
	// ID is the server's id, canonical (CanonicalID).
	ID() string
	// Instance is the server's fixed instance and why it is fixed: the
	// instance switch (Spec.Instance) is refused for a built-in, and the
	// /mcp table shows this value, marked built-in.
	Instance() (instance, why string)
	// Server is the server for workspace: its command, argv and env, the
	// placeholders expanded.
	Server(workspace, raglitHome string) Server
	// StartArgs is what a start adds to the argv, from what the session
	// offers (host).
	StartArgs(host StartHost) []string
}

// StartHost is what a session offers a built-in's start.
type StartHost interface {
	// PlanFile is the session's plan file ($DUN_PLAN), "" for none.
	PlanFile() string
}

var (
	builtinMu sync.RWMutex
	builtins  []Builtin // in registration order: DefaultServers' order
)

func init() {
	RegisterBuiltin(raglitServer{})
	RegisterBuiltin(structureServer{})
}

// RegisterBuiltin adds b to the built-ins, or replaces the one of its id.
// The returned func takes it out again (a test's built-in).
func RegisterBuiltin(b Builtin) (unregister func()) {
	builtinMu.Lock()
	defer builtinMu.Unlock()
	replaced := -1
	for i, o := range builtins {
		if o.ID() == b.ID() {
			builtins[i], replaced = b, i
		}
	}
	if replaced < 0 {
		builtins = append(builtins, b)
	}
	return func() {
		builtinMu.Lock()
		defer builtinMu.Unlock()
		for i, o := range builtins {
			if o == b {
				builtins = append(builtins[:i:i], builtins[i+1:]...)
				return
			}
		}
	}
}

// LookupBuiltin is the built-in whose server is id (a pre-rename id read as
// its current one), ok=false for a server that is not built in.
func LookupBuiltin(id string) (Builtin, bool) {
	id = CanonicalID(id)
	builtinMu.RLock()
	defer builtinMu.RUnlock()
	for _, b := range builtins {
		if b.ID() == id {
			return b, true
		}
	}
	return nil, false
}

// Builtins are the registered built-ins, in registration order.
func Builtins() []Builtin {
	builtinMu.RLock()
	defer builtinMu.RUnlock()
	return append([]Builtin(nil), builtins...)
}

// IsBuiltin reports whether id is one of dun's own servers.
func IsBuiltin(id string) bool {
	_, ok := LookupBuiltin(id)
	return ok
}

// BuiltinInstance is id's fixed instance and why, ok=false for a server
// that is not built in.
func BuiltinInstance(id string) (instance, why string, ok bool) {
	b, ok := LookupBuiltin(id)
	if !ok {
		return "", "", false
	}
	instance, why = b.Instance()
	return instance, why, true
}

// bundledBuiltin is a built-in whose server is a bundled extension's
// (examples/extensions/<id>/extension.json, extension.go).
type bundledBuiltin struct{}

func bundledServerFor(id, workspace, raglitHome string) Server {
	e, _ := bundledExt(id)
	return bundledServer(e, workspace, raglitHome)
}

func (bundledBuiltin) StartArgs(StartHost) []string { return nil }

// raglitServer is raglit, /rag.
type raglitServer struct{ bundledBuiltin }

func (raglitServer) ID() string { return ServerDocs }

// Instance: `raglit serve` is a thin per-session client of the one
// per-user raglit daemon, which holds every project's index.
func (raglitServer) Instance() (string, string) {
	return InstanceShared, "every session's raglit is a client of one raglit daemon"
}

func (raglitServer) Server(workspace, raglitHome string) Server {
	return bundledServerFor(ServerDocs, workspace, raglitHome)
}

// ServerStructure is `dun mcp structure`: Markdown, JSON, YAML and TOML
// files by address (internal/structdoc, docs/structure-mcp.md).
const ServerStructure = "structure"

// structureServer is dun's own `dun mcp structure`, rooted at the
// workspace. Like the other built-ins it is off until switched on (/mcp on
// structure, or auto for a project).
type structureServer struct{}

func (structureServer) ID() string { return ServerStructure }

// Instance: each session's own, since it checks edits of that session's
// plan file.
func (structureServer) Instance() (string, string) {
	return InstanceSession, "it checks edits of its session's plan file"
}

func (structureServer) Server(workspace, _ string) Server {
	return Server{ID: ServerStructure, Command: dunExecutable(), Args: []string{"mcp", "structure", "--root", workspace},
		Description: "Markdown, JSON, YAML and TOML files by address: outline, read and edit one node"}
}

// StartArgs: the session's plan file, whose edits plansvc checks.
func (structureServer) StartArgs(host StartHost) []string {
	if p := host.PlanFile(); p != "" {
		return []string{"--plan", p}
	}
	return nil
}

// dunExecutable is this dun's binary, "dun" (on PATH) when it cannot say.
func dunExecutable() string {
	if exe, err := os.Executable(); err == nil {
		return exe
	}
	return "dun"
}
