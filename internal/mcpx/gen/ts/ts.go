// Package ts emits TypeScript/JavaScript bindings for MCP tools: one ESM
// <server>.js (plain JS, no build step) and one <server>.d.ts per server.
//
// Assumed runtime API (the JS runtime is a separate node; generated code is
// written against this):
//
//	import { callTool, McpError } from "@iodesystems/dun-mcp/runtime"
//
//	callTool(server: string, tool: string, args: object, toolHash: string, opts: {typed: boolean}):
//	    Promise<Result | unknown>
//	type Result = { text: string; content: unknown[]; structured?: unknown;
//	                files: { path: string; mime: string; bytes: number }[] }
//
// callTool sends mcp.call (docs/mcpx-protocol.md) with params.hash =
// toolHash, the tool's own hash (schema.Doc.Hash), so a changed tool is
// caught per tool ("Stale").
//
// Each tool becomes an exported async function taking the tool's arguments
// object. Property names in the generated interfaces are the original wire
// names, so the object is passed through unchanged. A tool with an
// outputSchema returns Promise<XOutput | Result>, otherwise Promise<Result>.
//
// Security: server-supplied text (names, descriptions, enum values) is
// emitted only as JSON-escaped string literals or as sanitized comment text
// (no "*/", no line terminators, no control characters). Identifiers are
// derived from names by a whitelist, never copied.
//
// This package has no dun imports (like internal/ctl).
package ts

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// RuntimeModule is the import specifier of the JS runtime.
const RuntimeModule = "@iodesystems/dun-mcp/runtime"

// File is one generated file.
type File struct {
	Name    string
	Content []byte
}

// Emit generates <server>.js and <server>.d.ts for docs. Output is
// deterministic: tools are ordered by name, definitions by name. The
// header's tools hash is schema.ToolsHash(docs).
func Emit(server string, docs []*schema.Doc, generatorVersion string) []File {
	toolsHash := schema.ToolsHash(docs)
	docs = append([]*schema.Doc(nil), docs...)
	sort.SliceStable(docs, func(i, j int) bool { return docs[i].Name < docs[j].Name })

	header := "// generated — do not edit · tools-hash " + lineText(toolsHash) + " · generator " + lineText(generatorVersion) + "\n"
	base := fileBase(server)

	vals := newNames(valueReserved)
	types := newNames(typeReserved)

	var js, dts bytes.Buffer
	js.WriteString(header)
	js.WriteString("// server " + lineText(server) + "\n")
	js.WriteString("import { callTool, McpError } from " + q(RuntimeModule) + ";\n")
	js.WriteString("export { McpError };\n")
	js.WriteString("const SERVER = " + q(server) + ";\n")
	js.WriteString("const TOOLS_HASH = " + q(toolsHash) + ";\n")

	dts.WriteString(header)
	dts.WriteString("// server " + lineText(server) + "\n")
	dts.WriteString("import type { Result } from " + q(RuntimeModule) + ";\n")
	dts.WriteString("export { McpError } from " + q(RuntimeModule) + ";\n")
	dts.WriteString("export type { Result };\n")

	for _, d := range docs {
		fn := vals.take(ident(d.Name))
		pas := pascal(d.Name)
		argsT := types.take(pas + "Args")
		outT := ""
		if d.Output != nil {
			outT = types.take(pas + "Output")
		}

		// d.ts: types first, then the function.
		dts.WriteString("\n")
		em := &emitter{b: &dts, types: types}
		em.schemaDecl(argsT, d.Input, true)
		if d.Output != nil {
			dts.WriteString("\n")
			em.schemaDecl(outT, d.Output, false)
		}
		dts.WriteString("\n")
		ret := "Result"
		if outT != "" {
			ret = outT + " | Result"
		}
		allOpt := allOptional(d.Input)
		dts.WriteString(docBlock("", toolDoc(d, allOpt)))
		arg := "args: " + argsT
		if allOpt {
			arg = "args?: " + argsT
		}
		fmt.Fprintf(&dts, "export declare function %s(%s): Promise<%s>;\n", fn, arg, ret)

		// js
		js.WriteString("\n")
		jsArg := "args"
		if allOpt {
			jsArg = "args = {}"
		}
		typed := "false"
		if outT != "" {
			typed = "true"
		}
		fmt.Fprintf(&js, "export async function %s(%s) {\n  return callTool(SERVER, %s, args, %s, { typed: %s });\n}\n", fn, jsArg, q(d.Name), q(d.Hash), typed)
	}
	return []File{
		{Name: base + ".js", Content: js.Bytes()},
		{Name: base + ".d.ts", Content: dts.Bytes()},
	}
}

// ---- names ----

var jsReserved = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`break case catch class const continue debugger default delete do else enum export extends
false finally for function if import in instanceof new null return super switch this throw true try typeof var void while with
yield let static implements interface package private protected public await async of get set
arguments eval undefined NaN Infinity globalThis Object Function Array String Number Boolean Symbol Promise Error JSON Math Date
RegExp Map Set require module exports process console constructor prototype
abstract any as asserts bigint declare from infer is keyof namespace never number object readonly type unique unknown`) {
		jsReserved[w] = true
	}
}

// Names the generated module itself declares.
var valueReserved = []string{"callTool", "McpError", "SERVER", "TOOLS_HASH"}
var typeReserved = []string{"Result", "McpError"}

type names struct{ used map[string]bool }

func newNames(reserved []string) *names {
	n := &names{used: map[string]bool{}}
	for _, r := range reserved {
		n.used[r] = true
	}
	return n
}

// take returns want, or want_2, want_3, ... when taken.
func (n *names) take(want string) string {
	got := want
	for i := 2; n.used[got]; i++ {
		got = fmt.Sprintf("%s_%d", want, i)
	}
	n.used[got] = true
	return got
}

var identRe = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

// ident maps any string to a valid ASCII JS identifier that is not a
// reserved word.
func ident(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'):
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	o := b.String()
	if o == "" {
		return "_"
	}
	if o[0] >= '0' && o[0] <= '9' {
		o = "_" + o
	}
	if jsReserved[o] {
		o += "_"
	}
	return o
}

// pascal maps a tool name to a type-name stem: words split on non-alphanumerics.
func pascal(s string) string {
	var b strings.Builder
	up := true
	for _, r := range s {
		if r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			if up {
				r = unicode.ToUpper(r)
			}
			b.WriteRune(r)
			up = false
		} else {
			up = true
		}
	}
	o := b.String()
	if o == "" {
		return "Tool"
	}
	if o[0] >= '0' && o[0] <= '9' {
		o = "T" + o
	}
	return o
}

var fileRe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func fileBase(server string) string {
	b := fileRe.ReplaceAllString(server, "_")
	b = strings.TrimLeft(b, ".")
	if len(b) > 80 {
		b = b[:80]
	}
	if b == "" {
		return "server"
	}
	return b
}

// ---- escaping ----

// q returns s as a JS/TS string literal. JSON escaping plus HTML escaping
// (<, >, &) plus U+2028/2029 leaves only printable ASCII-safe text with no
// raw line terminators, so it is also safe inside an inline <script>.
func q(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// lineText sanitizes s for a // comment or one comment line: control
// characters and line terminators become a space, "*/" and "</" are broken,
// and a leading "@" is escaped.
func lineText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == ' ' || r == ' ' || r == '\u0085' || unicode.IsControl(r):
			b.WriteByte(' ')
		case r == 0xFEFF:
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	o := b.String()
	o = strings.ReplaceAll(o, "*/", `*\/`)
	o = strings.ReplaceAll(o, "</", `<\/`)
	return strings.TrimRight(o, " ")
}

// commentLines splits free text into sanitized comment lines.
func commentLines(s string) []string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", " ", "\n", " ", "\n", "\u0085", "\n").Replace(s)
	var out []string
	for _, l := range strings.Split(s, "\n") {
		l = lineText(l)
		if strings.HasPrefix(strings.TrimSpace(l), "@") {
			l = strings.Replace(l, "@", `\@`, 1)
		}
		out = append(out, l)
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	for len(out) > 0 && strings.TrimSpace(out[0]) == "" {
		out = out[1:]
	}
	return out
}

// docBlock renders lines as a JSDoc block at the given indent. Each line is
// already sanitized. Empty input gives "".
func docBlock(indent string, lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	if len(lines) == 1 {
		return indent + "/** " + lines[0] + " */\n"
	}
	var b strings.Builder
	b.WriteString(indent + "/**\n")
	for _, l := range lines {
		if l == "" {
			b.WriteString(indent + " *\n")
		} else {
			b.WriteString(indent + " * " + l + "\n")
		}
	}
	b.WriteString(indent + " */\n")
	return b.String()
}

// ---- docs ----

func metaDoc(m *schema.Meta) []string {
	var out []string
	if m.Title != "" {
		out = append(out, commentLines(m.Title)...)
	}
	if m.Description != "" {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, commentLines(m.Description)...)
	}
	if len(m.Default) > 0 {
		out = append(out, "@default "+lineText(string(m.Default)))
	}
	if m.Format != "" {
		out = append(out, "@format "+lineText(m.Format))
	}
	if m.Deprecated {
		out = append(out, "@deprecated")
	}
	return out
}

func toolDoc(d *schema.Doc, allOpt bool) []string {
	var out []string
	if d.Title != "" {
		out = append(out, commentLines(d.Title)...)
	}
	if d.Description != "" {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, commentLines(d.Description)...)
	}
	if len(out) == 0 {
		out = append(out, "MCP tool "+lineText(d.Name)+".")
	}
	out = append(out, "", "MCP tool name: "+lineText(d.Name))
	if o, ok := d.Input.Root.(*schema.Object); ok {
		for _, p := range o.Props {
			line := "@param args." + lineText(p.Name)
			if desc := firstLine(p.Node.Info().Description); desc != "" {
				line += " - " + desc
			}
			out = append(out, line)
		}
	}
	for _, w := range d.Warnings {
		out = append(out, "@remarks schema fallback at "+lineText(w.Path)+": "+lineText(w.Reason))
	}
	return out
}

func firstLine(s string) string {
	ls := commentLines(s)
	if len(ls) == 0 {
		return ""
	}
	return strings.TrimPrefix(ls[0], `\@`)
}

func allOptional(s *schema.Schema) bool {
	o, ok := s.Root.(*schema.Object)
	if !ok {
		return false
	}
	for _, p := range o.Props {
		if p.Required {
			return false
		}
	}
	return true
}

// ---- types ----

type emitter struct {
	b     *bytes.Buffer
	types *names
	// refs maps a def name of the schema being emitted to its type name.
	refs map[string]string
}

// schemaDecl emits the root type as name, followed by the schema's defs.
func (e *emitter) schemaDecl(name string, s *schema.Schema, input bool) {
	e.refs = map[string]string{}
	defNames := make([]string, 0, len(s.Defs))
	for k := range s.Defs {
		defNames = append(defNames, k)
	}
	sort.Strings(defNames)
	for _, k := range defNames {
		e.refs[k] = e.types.take(name + "_" + strings.TrimLeft(ident(k), "_"))
	}
	e.decl(name, s.Root)
	for _, k := range defNames {
		e.b.WriteString("\n")
		e.decl(e.refs[k], s.Defs[k])
	}
}

func (e *emitter) decl(name string, n schema.Node) {
	e.b.WriteString(docBlock("", metaDoc(n.Info())))
	if o, ok := n.(*schema.Object); ok && o.Additional == nil {
		e.b.WriteString("export interface " + name + " " + e.objectBody(o, "") + "\n")
		return
	}
	e.b.WriteString("export type " + name + " = " + e.typ(n, "") + ";\n")
}

// typ renders n. indent is the indent of the line the type starts on.
func (e *emitter) typ(n schema.Node, indent string) string {
	s, _ := e.typC(n, indent)
	return s
}

// typC renders n and reports whether the result needs parentheses as an
// array element (top-level | or &).
func (e *emitter) typC(n schema.Node, indent string) (string, bool) {
	switch n := n.(type) {
	case *schema.Scalar:
		switch n.Type {
		case schema.String:
			return "string", false
		case schema.Number, schema.Integer:
			return "number", false
		case schema.Boolean:
			return "boolean", false
		case schema.Null:
			return "null", false
		}
		return "unknown", false
	case *schema.Literal:
		return literalType(n)
	case *schema.Array:
		s, c := e.typC(n.Items, indent)
		if c {
			s = "(" + s + ")"
		}
		return s + "[]", false
	case *schema.Object:
		body := e.objectBody(n, indent)
		if n.Additional != nil {
			add := "unknown"
			if _, any := n.Additional.(*schema.Any); !any {
				add = e.typ(n.Additional, indent)
			}
			if len(n.Props) == 0 {
				return "Record<string, " + add + ">", false
			}
			return body + " & Record<string, " + add + ">", true
		}
		return body, false
	case *schema.Map:
		v := "unknown"
		if _, any := n.Values.(*schema.Any); !any {
			v = e.typ(n.Values, indent)
		}
		return "Record<string, " + v + ">", false
	case *schema.Union:
		parts := make([]string, 0, len(n.Variants))
		seen := map[string]bool{}
		for _, v := range n.Variants {
			s, c := e.typC(v, indent)
			if c {
				s = "(" + s + ")"
			}
			if !seen[s] {
				seen[s] = true
				parts = append(parts, s)
			}
		}
		if len(parts) == 0 {
			return "never", false
		}
		return strings.Join(parts, " | "), len(parts) > 1
	case *schema.Ref:
		if t, ok := e.refs[n.Name]; ok {
			return t, false
		}
		return "unknown", false
	}
	return "unknown", false
}

var numRe = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

func literalType(l *schema.Literal) (string, bool) {
	var parts []string
	seen := map[string]bool{}
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			parts = append(parts, s)
		}
	}
	for _, raw := range l.Values {
		t := strings.TrimSpace(string(raw))
		switch {
		case strings.HasPrefix(t, `"`):
			var s string
			if json.Unmarshal(raw, &s) == nil {
				add(q(s))
			} else {
				add("string")
			}
		case t == "true" || t == "false" || t == "null":
			add(t)
		case numRe.MatchString(t):
			add(t)
		default:
			add("unknown") // objects and arrays
		}
	}
	if len(parts) == 0 {
		return "never", false
	}
	return strings.Join(parts, " | "), len(parts) > 1
}

func (e *emitter) objectBody(o *schema.Object, indent string) string {
	if len(o.Props) == 0 {
		return "{}"
	}
	in := indent + "  "
	var b strings.Builder
	b.WriteString("{\n")
	for _, p := range o.Props {
		b.WriteString(docBlock(in, metaDoc(p.Node.Info())))
		key := p.Name
		if identRe.MatchString(key) {
			// bare key
		} else {
			key = q(key)
		}
		opt := "?"
		if p.Required {
			opt = ""
		}
		b.WriteString(in + key + opt + ": " + e.typ(p.Node, in) + ";\n")
	}
	b.WriteString(indent + "}")
	return b.String()
}
