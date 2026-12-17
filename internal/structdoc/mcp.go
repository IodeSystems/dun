package structdoc

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The MCP surface, once, so every host mounts the same definitions: `dun
// mcp structure` on stdio, and a gateway's built-in server. A host lists
// Tools, gives Instructions, and sends a tools/call to Call.

// Instructions are the server's instructions to the client.
const Instructions = "Markdown, JSON, YAML and TOML files by address: <file>#<path>, e.g. plan.md#Steps.'4 Draft the reply' or a.json#items[2].name.\n" +
	"doc_outline first: it lists each node's address, kind and lines, and the file's base.\n" +
	"Then doc_read or doc_edit a node by its address, passing that base; an edit that breaks the format or is refused leaves the file unchanged."

// Tool is one MCP tool definition, as tools/list carries it.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type param struct {
	name, typ, desc string
	required        bool
}

var addressParam = param{"address", "string", "<file>#<path>; the file alone is the whole document", true}

var toolSpecs = []struct {
	name, desc string
	params     []param
}{
	{"doc_outline", "Outline a Markdown, JSON, YAML or TOML file, or one node of it: each node's address, kind, lines and a one-line summary, depth levels down. Its base guards a later doc_edit.",
		[]param{addressParam, {"depth", "integer", "levels below the address to list (default 2; 0: all)", false}}},
	{"doc_read", "Read one node whole by its address: a section with its subsections, a key with its value, a code block.",
		[]param{addressParam}},
	{"doc_edit", "Edit one node by its address. op: replace (default; text, or old_text to new_text matching once in the node), delete, before or after (text as its sibling), append (text as its last child). " +
		"Bytes outside the node are kept. Refused, the file unchanged: a broken format, a validator's problem, or a change since base.",
		[]param{addressParam,
			{"op", "string", "replace, delete, before, after or append", false},
			{"text", "string", "the node's new text, or the text to put in; as doc_read shows a node (a key with its value, a section with its heading)", false},
			{"old_text", "string", "replace: text in the node, exactly once", false},
			{"new_text", "string", "replace: what old_text becomes", false},
			{"base", "string", "the base doc_outline or doc_read gave", false}}},
}

// Tools are the MCP tool definitions.
func Tools() []Tool {
	out := make([]Tool, 0, len(toolSpecs))
	for _, t := range toolSpecs {
		props := map[string]any{}
		var req []string
		for _, p := range t.params {
			props[p.name] = map[string]any{"type": p.typ, "description": p.desc}
			if p.required {
				req = append(req, p.name)
			}
		}
		b, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": req})
		out = append(out, Tool{Name: t.name, Description: t.desc, InputSchema: b})
	}
	return out
}

// ToolNames are the tools' names.
func ToolNames() []string {
	out := make([]string, len(toolSpecs))
	for i, t := range toolSpecs {
		out[i] = t.name
	}
	return out
}

// ErrNoTool is Call's error for a name that is not one of Tools.
var ErrNoTool = errors.New("no such tool")

type callArgs struct {
	Address string `json:"address"`
	Depth   *int   `json:"depth"`
	Op      string `json:"op"`
	Text    string `json:"text"`
	OldText string `json:"old_text"`
	NewText string `json:"new_text"`
	Base    string `json:"base"`
}

// Call runs tool name with args (its JSON arguments).
func (d *Docs) Call(name string, args json.RawMessage) (string, error) {
	var a callArgs
	if len(args) > 0 && string(args) != "null" {
		if err := json.Unmarshal(args, &a); err != nil {
			return "", fmt.Errorf("%s: arguments: %w", name, err)
		}
	}
	a.Address = strings.TrimSpace(a.Address)
	switch name {
	case "doc_outline":
		depth := 2
		if a.Depth != nil {
			depth = *a.Depth
		}
		return d.Outline(a.Address, depth)
	case "doc_read":
		return d.Read(a.Address)
	case "doc_edit":
		return d.Edit(EditArgs{Address: a.Address, Base: strings.TrimSpace(a.Base),
			Edit: Edit{Op: strings.ToLower(strings.TrimSpace(a.Op)), Text: a.Text, OldText: a.OldText, NewText: a.NewText}})
	}
	return "", fmt.Errorf("%w: %s (%s)", ErrNoTool, name, strings.Join(ToolNames(), ", "))
}
