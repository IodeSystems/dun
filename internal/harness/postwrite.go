package harness

import (
	"context"
	"strings"
	"time"
)

// postWriteDiag runs the post-edit diagnostic check for a file a write
// just left on disk: a cheap parser (cheapDiag: gofmt -e, py_compile, node
// --check) where one exists. It returns "" when the file is clean, when no
// check applies to the language, or when the check fails or times out —
// the write result already says the write succeeded, and diagnostics are a
// bonus line, never a reason to fail it.
//
// The bound is diagTimeout: it runs after the write has already landed,
// so a slow check never delays the result.
func (h *Harness) postWriteDiag(ctx context.Context, path, content string) string {
	cctx, cancel := context.WithTimeout(ctx, diagTimeout)
	defer cancel()
	lines := cheapDiag(cctx, path)
	if len(lines) == 0 {
		return ""
	}
	return "diagnostics:\n  " + strings.Join(lines, "\n  ")
}

// diagTimeout bounds the whole check. A test swaps it to a short constant.
var diagTimeout = 3 * time.Second
