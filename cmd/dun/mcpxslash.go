package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/mcpx/argv"
	"github.com/iodesystems/dun/internal/mcpx/protocol"
	"github.com/iodesystems/dun/internal/mcpx/render"
	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// /mcpx: a tool called by hand, its result as the caller reads it
// (docs/mcpx.md "By hand"). Server dun is dun's own tools (bash, read,
// write), run through the model's dispatch chain (harness/byhand.go); any
// other is an MCP server of the session, through its mcpx server, as `dun
// mcp call` from the session's bash. The flags are `dun mcp call`'s
// (internal/mcpx/argv): from the tool's input schema, checked against it.
// The call is not the model's: not in the conversation, not in the
// transcript; the answer is the result, shown in the asking client's pager.

// mcpxDun is dun's own tools' server name in /mcpx.
const mcpxDun = "dun"

// mcpxCallTimeout bounds an MCP server's call (mcp.call's default).
const mcpxCallTimeout = 2 * time.Minute

const mcpxUsage = "usage: /mcpx --list | /mcpx <server> [--list] | /mcpx <server> <tool> [--help] [--k=v | --k v | --json '{…}'] — " +
	"server dun is dun's own tools (bash, read, write); a value is typed by the tool's schema"

// mcpxEngine is what /mcpx needs of the harness.
type mcpxEngine interface {
	HandTools() []llm.ToolDef
	CallByHand(ctx context.Context, tool string, args json.RawMessage) (llm.ToolResult, bool, error)
	MCPX(ctx context.Context, method string, params, out any) error
}

// mcpxSlash carries out /mcpx with rest, the line after the command word
// as typed. The answer is the text the pager shows.
func mcpxSlash(ctx context.Context, h mcpxEngine, rest string) string {
	a, err := splitArgs(rest)
	if err != nil {
		return "mcpx: " + err.Error() + "\n" + mcpxUsage
	}
	switch {
	case len(a) == 0 || a[0] == "--help" || a[0] == "-h":
		return mcpxUsage
	case a[0] == "--list":
		return mcpxListAll(ctx, h)
	case len(a) == 1 || len(a) == 2 && a[1] == "--list":
		return mcpxListServer(ctx, h, a[0])
	}
	return mcpxCall(ctx, h, a[0], a[1], a[2:])
}

// dunDocs are dun's tools as schema docs, as an MCP server's are.
func dunDocs(h mcpxEngine) ([]*schema.Doc, error) {
	var docs []*schema.Doc
	for _, d := range h.HandTools() {
		in, err := json.Marshal(d.Function.Parameters)
		if err != nil {
			return nil, err
		}
		doc, err := schema.FromTool(protocol.Tool{Name: d.Function.Name, Description: d.Function.Description, InputSchema: in})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Function.Name, err)
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

// serverDocs are server's tools and the ones switched off (an MCP
// server's tools/list starts it).
func serverDocs(ctx context.Context, h mcpxEngine, server string) ([]*schema.Doc, []string, error) {
	if server == mcpxDun {
		docs, err := dunDocs(h)
		return docs, nil, err
	}
	var r protocol.ToolsResult
	if err := h.MCPX(ctx, protocol.MethodTools, protocol.ToolsParams{Server: server}, &r); err != nil {
		return nil, nil, err
	}
	docs, err := schema.FromTools(r)
	return docs, r.Off, err
}

func docVals(docs []*schema.Doc) []schema.Doc {
	out := make([]schema.Doc, len(docs))
	for i, d := range docs {
		out[i] = *d
	}
	return out
}

// mcpxListServer is one server's tools, a line each.
func mcpxListServer(ctx context.Context, h mcpxEngine, server string) string {
	docs, off, err := serverDocs(ctx, h, server)
	if err != nil {
		return "mcpx: " + server + ": " + err.Error()
	}
	out := strings.Replace(argv.HelpServer(server, docVals(docs)), server+" <tool>", "/mcpx "+server+" <tool>", 1)
	if len(off) > 0 {
		out += "off: " + strings.Join(off, ", ") + "\n"
	}
	return strings.TrimRight(out, "\n")
}

// mcpxListAll is every server's tools: dun's, then each MCP server's in id
// order. A server not running is its state line; listing it alone starts
// it.
func mcpxListAll(ctx context.Context, h mcpxEngine) string {
	parts := []string{mcpxListServer(ctx, h, mcpxDun)}
	var r protocol.ServersResult
	if err := h.MCPX(ctx, protocol.MethodServers, protocol.ServersParams{}, &r); err != nil {
		return strings.Join(append(parts, "mcp servers: "+err.Error()), "\n\n")
	}
	for _, s := range r.Servers {
		if s.ID == mcpxDun {
			parts = append(parts, s.ID+": an MCP server named dun; /mcpx dun is dun's own tools, so this one is not callable here")
			continue
		}
		if s.State != protocol.StateRunning {
			line := s.ID + ": " + s.State
			if s.Error != "" {
				line += " (" + s.Error + ")"
			}
			if s.State == protocol.StateStopped {
				line += " — /mcpx " + s.ID + " starts it and lists its tools"
			}
			parts = append(parts, line)
			continue
		}
		parts = append(parts, mcpxListServer(ctx, h, s.ID))
	}
	return strings.Join(parts, "\n\n")
}

// mcpxCall runs server's tool with the flags a.
func mcpxCall(ctx context.Context, h mcpxEngine, server, tool string, a []string) string {
	docs, off, err := serverDocs(ctx, h, server)
	if err != nil {
		return "mcpx: " + server + ": " + err.Error()
	}
	i := slices.IndexFunc(docs, func(d *schema.Doc) bool { return d.Name == tool })
	if i < 0 {
		if slices.Contains(off, tool) {
			return "mcpx: " + server + "." + tool + " is switched off (/mcp toggle " + server + " " + tool + " on)"
		}
		return "mcpx: " + server + " has no tool " + fmt.Sprintf("%q", tool) + "\n\n" + mcpxListServer(ctx, h, server)
	}
	doc := docs[i]
	opts := argv.Options{Cmd: "/mcpx " + server + " " + tool}
	p, err := argv.ParseWith(*doc, a, nil, opts)
	if errors.Is(err, argv.ErrHelp) {
		return strings.TrimRight(argv.HelpWith(*doc, opts), "\n")
	}
	if err != nil {
		var ue *argv.UsageError
		msg := err.Error()
		if errors.As(err, &ue) {
			msg = ue.Msg
		}
		return "mcpx: " + msg + "\n\n" + strings.TrimRight(argv.HelpWith(*doc, opts), "\n")
	}
	head := "/mcpx " + server + " " + tool + " " + string(p.Args)
	if server == mcpxDun {
		return head + "\n" + dunResult(h.CallByHand(ctx, tool, p.Args))
	}
	cctx, cancel := context.WithTimeout(ctx, mcpxCallTimeout)
	defer cancel()
	var res protocol.CallResult
	if err := h.MCPX(cctx, protocol.MethodCall, protocol.CallParams{Server: server, Tool: tool, Args: p.Args, Hash: doc.Hash}, &res); err != nil {
		return head + "\n[failed] " + err.Error()
	}
	return head + "\n" + mcpResult(tool, res)
}

// dunResult is a dun tool's result: a flags line, then the text the model
// reads.
func dunResult(out llm.ToolResult, failed bool, err error) string {
	var flags []string
	if failed {
		flags = append(flags, "error")
	}
	if err != nil {
		flags = append(flags, "dispatch error: "+err.Error())
	}
	if len(out.Parts) > 0 {
		kinds := map[string]int{}
		var order []string
		for _, p := range out.Parts {
			if kinds[p.Type] == 0 {
				order = append(order, p.Type)
			}
			kinds[p.Type]++
		}
		var m []string
		for _, k := range order {
			m = append(m, fmt.Sprintf("%d %s", kinds[k], k))
		}
		flags = append(flags, "media: "+strings.Join(m, ", "))
	}
	return flagLine(flags) + out.Text
}

// mcpResult is an MCP tool's result as `dun mcp call` prints it: a flags
// line, then its text; images and other files are written and named.
func mcpResult(tool string, res protocol.CallResult) string {
	var flags []string
	if res.IsError {
		flags = append(flags, "error")
	}
	if res.Stale {
		flags = append(flags, "schema changed since it was read; the call ran")
	}
	o, err := render.Render(res, render.Options{Tool: tool, OutDir: filepath.Join(os.TempDir(), "dun-mcp")})
	if err != nil {
		return flagLine(append(flags, "render: "+err.Error()))
	}
	for _, f := range o.Files {
		flags = append(flags, fmt.Sprintf("file %s %s %dB", f.Path, f.Mime, f.Bytes))
	}
	text := o.Stdout // a tool's error text is on stderr, as dun mcp call prints it
	if o.Stdout != "" && o.Stderr != "" {
		text += "\n[stderr]\n"
	}
	text += o.Stderr
	return flagLine(flags) + text
}

func flagLine(flags []string) string {
	if len(flags) == 0 {
		return "[ok]\n"
	}
	return "[" + strings.Join(flags, "] [") + "]\n"
}

// splitArgs splits a line as a shell does words: blanks separate, single
// quotes keep everything, in double quotes a backslash escapes only " and
// a backslash, outside quotes it keeps the next character.
func splitArgs(s string) ([]string, error) {
	var out []string
	var b strings.Builder
	in, quote, esc := false, rune(0), false
	for _, r := range s {
		switch {
		case esc:
			if quote == '"' && r != '"' && r != '\\' {
				b.WriteRune('\\') // in double quotes, \ escapes only " and \
			}
			b.WriteRune(r)
			esc = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				b.WriteRune(r)
			}
		case quote == '"':
			switch r {
			case '"':
				quote = 0
			case '\\':
				esc = true
			default:
				b.WriteRune(r)
			}
		case r == '\\':
			esc, in = true, true
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if in {
				out = append(out, b.String())
				b.Reset()
				in = false
			}
		default:
			b.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed %c quote", quote)
	}
	if esc {
		b.WriteRune('\\')
	}
	if in {
		out = append(out, b.String())
	}
	return out, nil
}
