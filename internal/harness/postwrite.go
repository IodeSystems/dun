package harness

import (
	"context"
	"strings"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// postWriteDiag runs the post-edit diagnostic check for a file a lean write
// just left on disk. It asks the bundled code server first (fetchDiag),
// which answers with the file's diagnostics when a child LSP covers it, and
// falls back to a cheap parser (cheapDiag: gofmt -e, py_compile, node
// --check) where one exists. It returns "" when the file is clean, when no
// check applies to the language, when the server is not running, or when
// the check fails or times out — the write result already says the write
// succeeded, and diagnostics are a bonus line, never a reason to fail it.
//
// The bound is leanDiagTimeout: it runs after the write has already landed,
// so a slow check never delays the result.
func (h *Harness) postWriteDiag(ctx context.Context, path, content string) string {
	if h.mgr != nil || h.ownMgr != nil {
		if s := fetchDiag(ctx, h.mgrFor(mcpserver.ServerCode), path, content); s != "" {
			return s
		}
	}
	cctx, cancel := context.WithTimeout(ctx, leanDiagTimeout)
	defer cancel()
	lines := cheapDiag(cctx, path)
	if len(lines) == 0 {
		return ""
	}
	return "diagnostics:\n  " + strings.Join(lines, "\n  ")
}
