package mcpserver

import (
	"os"
	"sync"
)

// Built-in servers (MG, built-in registration): dun's own MCP servers,
// poly-lsp, raglit and structure, are each one Builtin registered in one table
// (builtins). Whatever dun does differently for a built-in it asks the
// Builtin: its fixed instance (scope.go, the /mcp table), its server for a
// workspace (DefaultServers), whether a start probes its binary for the
// index protocol, and what a start adds to its argv (harness startServer).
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
	// ProbesIndex reports whether a start asks the server's binary which
	// of the index protocol it takes (harness IndexProtocol), whatever the
	// binary is named.
	ProbesIndex() bool
	// StartArgs is what a start adds to the argv, from what the session
	// offers (host).
	StartArgs(host StartHost) []string
}

// StartHost is what a session offers a built-in's start.
type StartHost interface {
	// LSPSwitches are the /lsp language switches as flags, nil when the
	// binary about to start does not take them or no scope switches a
	// language.
	LSPSwitches() []string
	// PlanFile is the session's plan file ($DUN_PLAN), "" for none.
	PlanFile() string
}

var (
	builtinMu sync.RWMutex
	builtins  []Builtin // in registration order: DefaultServers' order
)

func init() {
	RegisterBuiltin(polyLSP{})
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

func (bundledBuiltin) ProbesIndex() bool            { return false }
func (bundledBuiltin) StartArgs(StartHost) []string { return nil }

// polyLSP is poly-lsp-mcp, /lsp.
type polyLSP struct{ bundledBuiltin }

func (polyLSP) ID() string { return ServerCode }

// Instance: the engine starts a poly-lsp-mcp proxy per session; with
// --daemon the proxies share one daemon, which holds one index and one LSP
// fleet per root ({{workspace}}).
func (polyLSP) Instance() (string, string) {
	return InstanceWorkspace, "its daemon keeps one index per workspace"
}

func (polyLSP) Server(workspace, raglitHome string) Server {
	return bundledServerFor(ServerCode, workspace, raglitHome)
}

// ProbesIndex: poly-lsp builds its index after the handshake, and takes the
// project's excludes and budget when its build knows them.
func (polyLSP) ProbesIndex() bool { return true }

// StartArgs: the /lsp language switches, to a build that takes them.
func (polyLSP) StartArgs(host StartHost) []string { return host.LSPSwitches() }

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

func (structureServer) ProbesIndex() bool { return false }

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
