package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/planfile"
	"github.com/iodesystems/dun/internal/plansvc"
	"github.com/iodesystems/dun/internal/structdoc"
)

// `dun mcp structure`: Markdown, JSON, YAML and TOML files by address, as
// an MCP server on stdio (docs/structure-mcp.md; Carl 2026-12-17: "a
// structure mCP (sort of a light weight polylsp thing)"). The tools are
// internal/structdoc's; this is their stdio host.

const mcpStructureHelp = `dun mcp structure — structured documents by address, an MCP server on stdin/stdout

Tools (Markdown, JSON, YAML, TOML; addresses are <file>#<path>):

  doc_outline   each node's address, kind, lines and summary, to a depth
  doc_read      one node whole
  doc_edit      replace, old_text/new_text, delete, before, after, append;
                parsed again and validated before an atomic write

  plan.md#Steps.'4 Draft the reply'   a heading chain (a unique heading alone works)
  a.json#items[2].name                a key path

Files are confined to --root, after symlinks; the plan file is the one
exception. With --plan (default $DUN_PLAN) an edit of the plan file, also
addressed as $DUN_PLAN, must pass dun's plan check (docs/plan-format.md).

Flags:

  --root DIR    the files it may read and edit (default: the current directory)
  --plan FILE   the session's plan file (default: $DUN_PLAN)
  -h, --help    this text
`

func mcpStructureCmd(args []string, in io.Reader, out, errw io.Writer) int {
	root, plan := ".", os.Getenv("DUN_PLAN")
	for i := 0; i < len(args); i++ {
		a := args[i]
		val := func() (string, bool) {
			if k, v, ok := strings.Cut(a, "="); ok && (k == "--root" || k == "--plan") {
				return v, true
			}
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch {
		case a == "-h" || a == "--help" || a == "help":
			fmt.Fprint(out, mcpStructureHelp)
			return 0
		case a == "--root" || strings.HasPrefix(a, "--root="):
			v, ok := val()
			if !ok {
				fmt.Fprintf(errw, "dun mcp structure: --root needs a directory\n\n%s", mcpStructureHelp)
				return 2
			}
			root = v
		case a == "--plan" || strings.HasPrefix(a, "--plan="):
			v, ok := val()
			if !ok {
				fmt.Fprintf(errw, "dun mcp structure: --plan needs a file\n\n%s", mcpStructureHelp)
				return 2
			}
			plan = v
		default:
			fmt.Fprintf(errw, "dun mcp structure: no flag %q\n\n%s", a, mcpStructureHelp)
			return 2
		}
	}
	docs, err := structureDocs(root, plan)
	if err != nil {
		fmt.Fprintln(errw, "dun mcp structure:", err)
		return 1
	}
	if err := serveStructure(docs, in, out); err != nil {
		fmt.Fprintln(errw, "dun mcp structure:", err)
		return 1
	}
	return 0
}

// structureDocs is the documents under root, with the plan file (when
// there is one) allowed and checked by plansvc's validator.
func structureDocs(root, plan string) (*structdoc.Docs, error) {
	docs, err := structdoc.New(root)
	if err != nil {
		return nil, err
	}
	if plan == "" {
		return docs, nil
	}
	real, err := docs.Allow("$DUN_PLAN", plan)
	if err != nil {
		// A session's plan file is written at its start; one not there yet
		// is no reason to serve nothing.
		return docs, nil
	}
	docs.Register(func(p string) bool { return p == real }, &plansvc.DocValidator{
		Sidecar: plansvc.SidecarOf(real),
		Runner:  plansvc.ShellRunner(root),
		Guard:   plansvc.Guard(planRoot(real)),
	})
	return docs, nil
}

// planRoot is the root step of the plan at path, read when asked: the
// store's when it is kept, else the plan file's own text. The root rule
// refuses closing it on the agent's account alone (root.go).
func planRoot(path string) func(string) string {
	sidecar := plansvc.SidecarOf(path)
	return func(string) string {
		if sidecar != "" {
			if d, ok := plansvc.ReadFile(sidecar); ok {
				return plansvc.RootStep(&d.Graph)
			}
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return ""
		}
		g, _, probs := planfile.ParsePreamble(string(b))
		if g == nil || len(probs) > 0 {
			return ""
		}
		return plansvc.RootStep(g)
	}
}

// serveStructure answers MCP's JSON-RPC, a message a line, until in ends.
func serveStructure(docs *structdoc.Docs, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var m rpcMsg
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": nil, "error": rpcErr{-32700, "parse error: " + err.Error()}})
			continue
		}
		if len(m.ID) == 0 {
			continue // a notification
		}
		res, rerr := structureHandle(docs, m)
		if rerr != nil {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": rerr})
			continue
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": res})
	}
	return sc.Err()
}

func structureHandle(docs *structdoc.Docs, m rpcMsg) (any, *rpcErr) {
	switch m.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(m.Params, &p)
		v := p.ProtocolVersion
		if v == "" {
			v = "2025-06-18"
		}
		return map[string]any{
			"protocolVersion": v,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "dun-structure", "version": buildinfo.Version},
			"instructions":    structdoc.Instructions,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": structdoc.Tools()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return nil, &rpcErr{-32602, err.Error()}
		}
		text, err := docs.Call(p.Name, p.Arguments)
		if err != nil {
			return map[string]any{"isError": true, "content": []map[string]any{{"type": "text", "text": err.Error()}}}, nil
		}
		return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}, nil
	}
	return nil, &rpcErr{-32601, "no method " + m.Method}
}
