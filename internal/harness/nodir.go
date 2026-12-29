package harness

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// dun --no-dir (USER 2026-10-27): a session attached to no directory, to
// talk with dun, its skills and its MCP tools. It runs in one directory dun
// keeps for these sessions ($DUN_HOME/nodir, NoDirWorkspace), which is not a
// project: no rules, no file tools, no poly-lsp, raglit without the workspace,
// and no MCP server whose command names the workspace or the project. exec
// runs there; --continue and --resume find these
// sessions there as any workspace's.

// NoDirWorkspace is where --no-dir sessions run, made if missing.
func NoDirWorkspace() (string, error) {
	d := filepath.Join(DunHome(), "nodir")
	return d, os.MkdirAll(d, 0o700)
}

// withoutDirServers is servers less those that need a directory, for a
// --no-dir session; servers as they are otherwise.
func withoutDirServers(servers []mcpserver.Server, cfg Config) []mcpserver.Server {
	if cfg.NoTools {
		return nil // --no-tools: no server starts (see also noToolsSystem)
	}
	if cfg.MCPServers != nil { // the grant's servers only (grant.go); dund refuses the rest at mcp_share too
		servers = slices.DeleteFunc(slices.Clone(servers), func(s mcpserver.Server) bool { return !serverIn(cfg.MCPServers, s.ID) })
	}
	return servers
}

// noDirSystem is the system prompt's note for a --no-dir session.
const noDirSystem = "\n\nThis session is not attached to a project directory: there are no project files to read " +
	"or change, and no code or document index. Answer from what you know, the tools you have, and what the user " +
	"tells or pastes; commands run in a scratch directory."
