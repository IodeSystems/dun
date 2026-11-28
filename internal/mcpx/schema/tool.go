package schema

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/iodesystems/dun/internal/mcpx/protocol"
)

// Doc is one MCP tool in IR form: what argv and the Python and TS
// emitters all take. ParseTool (an MCP tools/list entry) and FromTool (an
// mcp.tools entry) are the two ways to make one; both set Hash.
type Doc struct {
	Name        string
	Title       string
	Description string
	Input       *Schema
	// Output is nil when the tool has no outputSchema.
	Output *Schema
	// Annotations is the tool's raw "annotations" object (hints), if any.
	Annotations json.RawMessage
	// Warnings carry paths prefixed with inputSchema or outputSchema.
	Warnings []Warning
	// Hash is the tool hash (protocol.ToolHash) of the tool as the server
	// sent it: what a binding sends as mcp.call's hash.
	Hash string

	wire protocol.HashInput // the server's fields, for ToolsHash
}

// ToolsHash is the tools hash (protocol.ToolsHash) of docs: the one a
// generated module's header names. Docs made by ParseTool or FromTool
// always hash; another Doc hashes as its name and description only.
func ToolsHash(docs []*Doc) string {
	ins := make([]protocol.HashInput, len(docs))
	for i, d := range docs {
		ins[i] = d.wire
		if ins[i].Name == "" {
			ins[i] = protocol.HashInput{Name: d.Name, Description: d.Description}
		}
	}
	h, err := protocol.ToolsHash(ins)
	if err != nil { // only a schema that is not JSON; parsed docs have none
		return ""
	}
	return h
}

// FromTool makes a Doc from an mcp.tools entry. A Hash the server sent
// must be the one the tool's fields hash to.
func FromTool(t protocol.Tool) (*Doc, error) {
	d, err := newDoc(t.Name, t.Title, t.Description, t.InputSchema, t.OutputSchema, t.Annotations)
	if err != nil {
		return nil, err
	}
	if t.Hash != "" && t.Hash != d.Hash {
		return nil, fmt.Errorf("tool %q: hash %s, its fields hash to %s", t.Name, t.Hash, d.Hash)
	}
	return d, nil
}

// FromTools makes the Docs of an mcp.tools result, in its order. Its
// tools_hash must be the Docs' ToolsHash.
func FromTools(r protocol.ToolsResult) ([]*Doc, error) {
	docs := make([]*Doc, 0, len(r.Tools))
	for _, t := range r.Tools {
		d, err := FromTool(t)
		if err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	if h := ToolsHash(docs); r.ToolsHash != "" && r.ToolsHash != h {
		return nil, fmt.Errorf("server %q: tools_hash %s, its tools hash to %s", r.Server, r.ToolsHash, h)
	}
	return docs, nil
}

type wireTool struct {
	Name         string          `json:"name"`
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	OutputSchema json.RawMessage `json:"outputSchema"`
	Annotations  json.RawMessage `json:"annotations"`
}

// ParseTool parses one tool object from a tools/list result. A missing
// inputSchema is an open object.
func ParseTool(raw json.RawMessage) (*Doc, error) {
	var t wireTool
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, fmt.Errorf("tool: %w", err)
	}
	return newDoc(t.Name, t.Title, t.Description, t.InputSchema, t.OutputSchema, t.Annotations)
}

func newDoc(name, title, description string, inputSchema, outputSchema, annotations json.RawMessage) (*Doc, error) {
	if name == "" {
		return nil, fmt.Errorf("tool: no name")
	}
	d := &Doc{Name: name, Title: title, Description: description, Annotations: annotations,
		wire: protocol.HashInput{Name: name, Description: description, InputSchema: inputSchema, OutputSchema: outputSchema}}
	var err error
	if d.Hash, err = protocol.ToolHash(d.wire); err != nil {
		return nil, err
	}
	in := inputSchema
	if len(in) == 0 || string(in) == "null" {
		in = json.RawMessage(`{"type":"object"}`)
	}
	var ws []Warning
	d.Input, ws = Parse(in)
	d.Warnings = append(d.Warnings, prefix("inputSchema", ws)...)
	if len(outputSchema) > 0 && string(outputSchema) != "null" {
		d.Output, ws = Parse(outputSchema)
		d.Warnings = append(d.Warnings, prefix("outputSchema", ws)...)
	}
	return d, nil
}

// ParseToolsList parses a tools/list result ({"tools": [...]}).
func ParseToolsList(raw json.RawMessage) ([]*Doc, error) {
	var r struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("tools/list: %w", err)
	}
	docs := make([]*Doc, 0, len(r.Tools))
	for i, t := range r.Tools {
		d, err := ParseTool(t)
		if err != nil {
			return nil, fmt.Errorf("tools[%d]: %w", i, err)
		}
		docs = append(docs, d)
	}
	return docs, nil
}

func prefix(p string, ws []Warning) []Warning {
	out := make([]Warning, len(ws))
	for i, w := range ws {
		out[i] = Warning{Path: p + w.Path, Reason: w.Reason}
	}
	return out
}

// DumpDoc renders a Doc as stable text: the tool header, then input and
// output schemas, then warnings.
func DumpDoc(d *Doc) string {
	var b strings.Builder
	fmt.Fprintf(&b, "tool %q\n", d.Name)
	if d.Title != "" {
		fmt.Fprintf(&b, "  title %q\n", d.Title)
	}
	if d.Description != "" {
		fmt.Fprintf(&b, "  description %q\n", d.Description)
	}
	b.WriteString("input:\n")
	b.WriteString(indent(Dump(d.Input)))
	if d.Output != nil {
		b.WriteString("output:\n")
		b.WriteString(indent(Dump(d.Output)))
	}
	for _, w := range d.Warnings {
		fmt.Fprintf(&b, "warning %s: %q\n", w.Path, w.Reason)
	}
	return b.String()
}

func indent(s string) string {
	lines := strings.SplitAfter(s, "\n")
	var b strings.Builder
	for _, l := range lines {
		if l != "" {
			b.WriteString("  " + l)
		}
	}
	return b.String()
}
