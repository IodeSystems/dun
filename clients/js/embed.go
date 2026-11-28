// Package jsclient embeds the @iodesystems/dun-mcp runtime.
package jsclient

import "embed"

// FS holds package.json, runtime.js, index.js and their .d.ts files.
//
//go:embed package.json runtime.js runtime.d.ts index.js index.d.ts README.md
var FS embed.FS
