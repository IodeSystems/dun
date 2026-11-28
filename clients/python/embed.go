// Package python embeds the dun_mcp Python runtime (clients/python).
package python

import "embed"

// FS holds the dun_mcp package: dun_mcp/*.py, dun_mcp/servers/*.py, pyproject.toml.
//
//go:embed dun_mcp/*.py dun_mcp/servers/*.py pyproject.toml
var FS embed.FS
