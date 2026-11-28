// Package jsclient embeds the @iodesystems/dun-mcp runtime.
package jsclient

import "embed"

// FS holds the package files (not servers/: the session links those).
//
//go:embed package.json runtime.js runtime.d.ts index.js index.d.ts register.mjs hooks.mjs README.md
var FS embed.FS
