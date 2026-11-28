package schema

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Doc is one MCP tool in IR form.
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
	if t.Name == "" {
		return nil, fmt.Errorf("tool: no name")
	}
	d := &Doc{Name: t.Name, Title: t.Title, Description: t.Description, Annotations: t.Annotations}
	in := t.InputSchema
	if len(in) == 0 || string(in) == "null" {
		in = json.RawMessage(`{"type":"object"}`)
	}
	var ws []Warning
	d.Input, ws = Parse(in)
	d.Warnings = append(d.Warnings, prefix("inputSchema", ws)...)
	if len(t.OutputSchema) > 0 && string(t.OutputSchema) != "null" {
		d.Output, ws = Parse(t.OutputSchema)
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
