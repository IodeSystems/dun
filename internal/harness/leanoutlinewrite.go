package harness

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/iodesystems/agentkit/agent"
	filetools "github.com/iodesystems/agentkit/files"
	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/outline"
)

// Lean write's node (docs/outline.md): a part of a file replaced by its id
// from read outline.

// leanNodeWriteDef is write's definition with node.
func leanNodeWriteDef(td llm.ToolDef) llm.ToolDef {
	params, _ := td.Function.Parameters.(map[string]any)
	props, _ := params["properties"].(map[string]any)
	if props == nil {
		return td
	}
	np := make(map[string]any, len(props)+1)
	for k, v := range props {
		np[k] = v
	}
	np["node"] = map[string]any{"type": "string", "description": "A part's id from read outline: content replaces it."}
	pc := make(map[string]any, len(params))
	for k, v := range params {
		pc[k] = v
	}
	pc["properties"] = np
	td.Function.Parameters = pc
	return td
}

// withLeanNodeWrite runs write with node as write of the whole file with
// that part replaced, so the plan file's check and the edits record see an
// ordinary write. A Markdown file's node may also be a section id (a plan
// step's id, a heading's slug): that is write's section.
func withLeanNodeWrite(inner agent.ToolDispatcher, h *Harness, ft *filetools.Toolset) agent.ToolDispatcher {
	return func(ctx context.Context, tc llm.ToolCall) (llm.ToolResult, error) {
		if tc.Function.Name != leanWrite {
			return inner(ctx, tc)
		}
		var a struct {
			leanWriteArgs
			Node *string `json:"node"`
		}
		if json.Unmarshal([]byte(tc.Function.Arguments), &a) != nil || a.Node == nil {
			return inner(ctx, tc)
		}
		switch {
		case a.Old != nil || a.New != nil || a.Section != nil:
			return llm.TextResult("ERROR: write: node goes with content alone, not with old/new or section"), nil
		case a.Content == nil:
			return llm.TextResult("ERROR: write: node needs content: the part's new text"), nil
		}
		f, err := outlineOpen(ft, a.Path)
		if err == nil && f.dir {
			err = fmt.Errorf("%s is a directory", a.Path)
		}
		if err != nil {
			return llm.TextResult("ERROR: write: " + err.Error()), nil
		}
		layers, _ := outlineRules(h.Workspace())
		tree := outlineTree(a.Path, f, layers)
		n, ferr := tree.Find(*a.Node)
		var args []byte
		switch {
		case ferr == nil:
			args, _ = json.Marshal(map[string]any{"path": a.Path, "content": string(outline.Replace(f.src, n, *a.Content))})
		case tree.Format == "markdown":
			if _, serr := replaceSection(string(f.src), *a.Node, *a.Content); serr != nil {
				return llm.TextResult("ERROR: write: " + ferr.Error()), nil
			}
			args, _ = json.Marshal(map[string]any{"path": a.Path, "section": *a.Node, "content": *a.Content})
		default:
			return llm.TextResult("ERROR: write: " + ferr.Error()), nil
		}
		tc.Function.Arguments = string(args)
		return inner(ctx, tc)
	}
}
