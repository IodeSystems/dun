package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
)

// Post-edit diagnostics for the lean write (docs/notes/poly-lsp-plain-file-
// diagnostics.md). The bundled code server's only fresh per-file diagnostics
// surface is the node_edit response: the poly-lsp-mcp://diagnostics resource
// is a workspace-wide snapshot of what the child LSPs have ALREADY published,
// so for a just-written file it is stale, and it has no per-file freshness.
// A file the server does not cover gets a parse-only answer (no diagnostics,
// no validated), which reads as "no diagnostic line" — as it should.

// leanDiagMaxLines caps how many diagnostic lines ride the write result:
// enough for a broken edit to be seen in the same round, short enough to
// never out-weigh the edit itself.
const leanDiagMaxLines = 5

// leanDiagTimeout bounds the whole check. It runs after the write has
// already landed and the result is otherwise complete, so a slow or hung
// server never delays the model — the cap and the timeout both end in "no
// diagnostic line". A test swaps it to a short constant.
var leanDiagTimeout = 3 * time.Second

type fetchDiagClient interface {
	CallTool(ctx context.Context, serverID, toolName string, args map[string]any) (string, error)
}

// fetchDiag asks the bundled code server for the diagnostics of the file a
// successful write just left on disk, and returns them as short lines. It
// returns "" when the file is clean, when the server does not cover it
// (parse-only, no diagnostics), when the server is not running, or when the
// check fails or times out — the write result already says the write
// succeeded, and diagnostics are a bonus line, never a reason to fail it.
//
// How it asks: a node_edit of the file with its CURRENT content as both old
// and new. An existing file with an empty oldText is refused by poly-lsp
// (ambiguous — it would match at every offset), and a real edit is what this
// node is not; but a no-op edit is the response that carries the fresh
// diagnostics, and applying the same content back is a no-op on disk.
func fetchDiag(ctx context.Context, c fetchDiagClient, file, content string) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, leanDiagTimeout)
	defer cancel()
	res, err := c.CallTool(cctx, mcpserver.ServerCode, "node_edit", map[string]any{
		"node":    file,
		"oldText": content,
		"newText": content,
	})
	if err != nil {
		return "" // the server is not running, or the call failed: no line
	}
	var v struct {
		Diagnostics []struct {
			File      string `json:"file"`
			Severity  string `json:"severity"`
			Code      string `json:"code"`
			Message   string `json:"message"`
			StartLine int    `json:"startLine"`
		} `json:"diagnostics"`
		ValidationSkipped bool `json:"validationSkipped"`
	}
	if json.Unmarshal([]byte(res), &v) != nil {
		return "" // not a node_edit JSON answer (an error, a diff): no line
	}
	if v.ValidationSkipped {
		return "" // no child LSP served the check: nothing to say
	}
	var lines []string
	for _, d := range v.Diagnostics {
		if d.Severity == "error" {
			lines = append(lines, fmt.Sprintf("%s:%d: %s", d.File, d.StartLine, d.Message))
		}
	}
	if len(lines) == 0 {
		return "" // clean, or parse-only (no child LSP for the language)
	}
	if len(lines) > leanDiagMaxLines {
		rest := len(lines) - leanDiagMaxLines
		lines = lines[:leanDiagMaxLines]
		lines = append(lines, fmt.Sprintf("… %d more", rest))
	}
	return "diagnostics:\n  " + strings.Join(lines, "\n  ")
}
