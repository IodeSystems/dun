// Package python emits one Python module per MCP server from schema IR.
//
// Assumed runtime API (the dun_mcp runtime is a separate node):
//
//	from dun_mcp._runtime import call_tool, Result, McpError
//	call_tool(server: str, tool: str, args: dict, tool_hash: str, typed: bool = False) -> Result | dict
//
// call_tool sends mcp.call (docs/mcpx-protocol.md) with the wire names in
// args and params.hash = tool_hash, the tool's own hash (schema.Doc.Hash),
// so a changed tool is caught per tool ("Stale"). It returns a dict
// (the structuredContent) when the tool declares an outputSchema, else a
// Result. McpError is raised for isError results and protocol errors. The
// generated functions only build the args dict and cast the return value;
// they do not validate (the runtime validates against the cached IR).
//
// Generated code conventions:
//
//   - Python 3.9+, stdlib typing only, "from __future__ import annotations".
//   - Every tool is a keyword-only function. A parameter that is not
//     required defaults to None and is then OMITTED from the call. To send an
//     explicit JSON null, pass it through **extra. **extra (typed by the
//     schema's additionalProperties) is merged last and is absent when the
//     schema is closed.
//   - Object types are TypedDicts in functional syntax, so any property name
//     works (hyphens, keywords). NotRequired is missing before 3.11, so
//     required keys are carried by a total=True base and optional keys by a
//     total=False base (class X(_X_req, _X_opt)). Field types are strings
//     so cycles resolve lazily.
//   - Named defs are scoped per tool (<Func>_<Def>, <Func>Output_<Def>) since
//     two tools may define the same name differently. A def that is not an
//     object becomes a type alias; a def that is a bare $ref becomes Any.
//   - Identifiers are ASCII; other characters become "_", a leading digit
//     gets "_" prepended, keywords and builtins get a trailing "_", and
//     collisions get _2, _3 in input order. The wire name is always the
//     original, written as a string literal.
//   - Server text (names, descriptions, enum values, defaults) reaches the
//     output only inside string literals and docstrings, escaped by pyStr:
//     every quote, backslash, control, non-printable or line-separator rune
//     becomes an escape. It never reaches a comment or an identifier
//     unsanitized.
package python

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/iodesystems/dun/internal/mcpx/schema"
)

// Emit renders the module for one server. docs keep their order; the output
// is deterministic. The header's tools hash is schema.ToolsHash(docs).
func Emit(server string, docs []*schema.Doc, generatorVersion string) []byte {
	toolsHash := schema.ToolsHash(docs)
	e := &emitter{used: map[string]bool{}}
	for _, r := range reserved {
		e.used[r] = true
	}
	var body bytes.Buffer
	for _, d := range docs {
		e.tool(&body, d)
	}

	var b bytes.Buffer
	fmt.Fprintf(&b, "# generated \u2014 do not edit \u00b7 tools-hash %s \u00b7 generator %s\n", safeHeader(toolsHash), safeHeader(generatorVersion))
	b.WriteString(`"""` + docEscape("MCP server "+server+": generated bindings, one function per tool.", "") + `"""` + "\n")
	b.WriteString("from __future__ import annotations\n\n")
	b.WriteString("from typing import Any, Dict, List, Literal, Optional, TypedDict, Union, cast\n\n")
	b.WriteString("from dun_mcp._runtime import McpError, Result, call_tool  # noqa: F401\n\n")
	fmt.Fprintf(&b, "SERVER = %s\n", pyStr(server))
	fmt.Fprintf(&b, "TOOLS_HASH = %s\n", pyStr(toolsHash))
	b.Write(body.Bytes())
	return b.Bytes()
}

var trailingWS = regexp.MustCompile(`[ \t]+\n`)

var headerBad = regexp.MustCompile(`[^A-Za-z0-9._+\-]`)

func safeHeader(s string) string { return headerBad.ReplaceAllString(s, "?") }

// reserved are names the generated module defines or relies on, plus the
// Python keywords, soft keywords and builtins (a parameter named "str" would
// shadow the annotation text).
var reserved = func() []string {
	r := []string{
		"annotations", "Any", "Dict", "List", "Literal", "Optional", "TypedDict", "Union", "cast",
		"McpError", "Result", "call_tool", "SERVER", "TOOLS_HASH", "extra", "_args",
		"False", "None", "True", "and", "as", "assert", "async", "await", "break", "class", "continue",
		"def", "del", "elif", "else", "except", "finally", "for", "from", "global", "if", "import", "in",
		"is", "lambda", "nonlocal", "not", "or", "pass", "raise", "return", "try", "while", "with", "yield",
		"match", "case", "type", "_",
	}
	r = append(r, strings.Fields(`abs aiter all anext any ascii bin bool breakpoint bytearray bytes callable
chr classmethod compile complex copyright credits delattr dict dir divmod enumerate eval exec exit filter
float format frozenset getattr globals hasattr hash help hex id input int isinstance issubclass iter
len license list locals map max memoryview min next object oct open ord pow print property quit range
repr reversed round set setattr slice sorted staticmethod str sum super tuple vars zip
Exception BaseException ArithmeticError AttributeError OSError ValueError TypeError KeyError`)...)
	return r
}()

type emitter struct {
	used map[string]bool // module-level names
}

// claim claims name, suffixing _2, _3 on collision.
func claim(used map[string]bool, name string) string {
	if !used[name] {
		used[name] = true
		return name
	}
	for i := 2; ; i++ {
		n := name + "_" + strconv.Itoa(i)
		if !used[n] {
			used[n] = true
			return n
		}
	}
}

// ident sanitizes s into a Python identifier. Reserved words get "_" appended.
func ident(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		out = "_"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "_" + out
	}
	for _, r := range reserved {
		if r == out {
			out += "_"
			break
		}
	}
	return out
}

func pascal(s string) string {
	var b strings.Builder
	up := true
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			if up && r >= 'a' && r <= 'z' {
				r -= 'a' - 'A'
			}
			b.WriteRune(r)
			up = false
		} else {
			up = true
		}
	}
	if b.Len() == 0 {
		return "X"
	}
	return b.String()
}

// pyStr renders s as a double-quoted Python string literal.
func pyStr(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	writeEsc(&b, s, false)
	b.WriteByte('"')
	return b.String()
}

// writeEsc escapes s for a string literal body. keepNL leaves "\n" as a real
// newline (docstrings); every other line break rune is escaped.
func writeEsc(b *strings.Builder, s string, keepNL bool) {
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && w == 1 {
			b.WriteString(`\ufffd`)
			i++
			continue
		}
		i += w
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case r == '"':
			b.WriteString(`\"`)
		case r == '\n' && keepNL:
			b.WriteByte('\n')
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20 || r == 0x7f || !unicode.IsPrint(r):
			switch {
			case r < 0x100:
				fmt.Fprintf(b, `\x%02x`, r)
			case r < 0x10000:
				fmt.Fprintf(b, `\u%04x`, r)
			default:
				fmt.Fprintf(b, `\U%08x`, r)
			}
		default:
			b.WriteRune(r)
		}
	}
}

// docEscape escapes text for the inside of a """ docstring, indenting
// continuation lines. Quotes are all escaped, so """ cannot occur.
func docEscape(s, indent string) string {
	var b strings.Builder
	writeEsc(&b, s, true)
	out := trailingWS.ReplaceAllString(b.String(), "\n")
	return strings.ReplaceAll(out, "\n", "\n"+indent)
}

// ---- per tool ----

type scope struct {
	e     *emitter
	out   *bytes.Buffer // type declarations, appended in definition order
	s     *schema.Schema
	base  string
	names map[string]string // def name -> type name
	quote bool              // quote refs (alias right-hand sides)
}

func (e *emitter) tool(w *bytes.Buffer, d *schema.Doc) {
	fn := claim(e.used, ident(d.Name))
	base := pascal(fn)
	var types bytes.Buffer

	// Output.
	ret := "Result"
	cast := "Result"
	if d.Output != nil {
		os := e.newScope(&types, d.Output, base+"Output")
		root := d.Output.Resolve(d.Output.Root)
		if o, ok := root.(*schema.Object); ok && len(o.Props) > 0 {
			ret = os.object(o, "", base+"Output")
		} else {
			ret = os.typ(d.Output.Root, "")
		}
		cast = ret
	}

	// Input.
	is := e.newScope(&types, d.Input, base)
	root := d.Input.Resolve(d.Input.Root)
	obj, _ := root.(*schema.Object)

	type param struct {
		id, wire string
		prop     schema.Prop
		ann      string
	}
	var params []param
	extra := "**extra: Any"
	if obj != nil {
		used := map[string]bool{}
		for _, r := range reserved {
			used[r] = true
		}
		for _, p := range obj.Props {
			id := claim(used, ident(p.Name))
			ann := is.typ(p.Node, p.Name)
			if !p.Required {
				ann = optional(p.Node, ann)
			}
			params = append(params, param{id, p.Name, p, ann})
		}
		switch {
		case obj.Additional != nil:
			extra = "**extra: " + is.typ(obj.Additional, "extra")
		case obj.Closed:
			extra = ""
		}
	}

	w.WriteString("\n\n")
	if types.Len() > 0 {
		w.Write(types.Bytes())
		w.WriteString("\n")
	}
	var sig []string
	for _, p := range params {
		if p.prop.Required {
			sig = append(sig, p.id+": "+p.ann)
		}
	}
	for _, p := range params {
		if !p.prop.Required {
			sig = append(sig, p.id+": "+p.ann+" = None")
		}
	}
	if extra != "" {
		sig = append(sig, extra)
	}
	var named []string
	for _, s := range sig {
		if !strings.HasPrefix(s, "**") {
			named = append(named, s)
		}
	}
	if len(named) > 0 {
		sig = append([]string{"*"}, sig...)
	}
	fmt.Fprintf(w, "def %s(%s", fn, strings.Join(sig, ", "))
	fmt.Fprintf(w, ") -> %s:\n", ret)

	// Docstring.
	var doc []string
	text := d.Description
	if d.Title != "" && d.Title != d.Name {
		text = strings.TrimSpace(d.Title + "\n\n" + text)
	}
	if strings.TrimSpace(text) == "" {
		text = "MCP tool " + d.Name + "."
	}
	doc = append(doc, strings.TrimSpace(text))
	if len(params) > 0 || extra != "" {
		doc = append(doc, "", "Args:")
		for _, p := range params {
			head := p.id
			if p.id != p.wire {
				head += " (wire name \"" + p.wire + "\")"
			}
			doc = append(doc, is.docs(p.prop.Node, head, p.prop.Required, 1, map[string]bool{})...)
		}
	}
	if extra != "" {
		doc = append(doc, "    extra: further arguments, sent as given.")
	}
	var notes []string
	for _, wn := range d.Warnings {
		notes = append(notes, "Note: "+wn.String())
	}
	if len(notes) > 0 {
		doc = append(doc, "")
		doc = append(doc, notes...)
	}
	w.WriteString("    \"\"\"" + docEscape(strings.Join(doc, "\n"), "    ") + "\n    \"\"\"\n")

	// Body.
	w.WriteString("    _args: Dict[str, Any] = {")
	first := true
	for _, p := range params {
		if p.prop.Required {
			if !first {
				w.WriteString(", ")
			}
			first = false
			fmt.Fprintf(w, "%s: %s", pyStr(p.wire), p.id)
		}
	}
	w.WriteString("}\n")
	for _, p := range params {
		if !p.prop.Required {
			fmt.Fprintf(w, "    if %s is not None:\n        _args[%s] = %s\n", p.id, pyStr(p.wire), p.id)
		}
	}
	if extra != "" {
		w.WriteString("    _args.update(extra)\n")
	}
	if d.Output != nil {
		fmt.Fprintf(w, "    return cast(%s, call_tool(SERVER, %s, _args, %s, typed=True))\n", pyStr(cast), pyStr(d.Name), pyStr(d.Hash))
	} else {
		fmt.Fprintf(w, "    return cast(Result, call_tool(SERVER, %s, _args, %s, typed=False))\n", pyStr(d.Name), pyStr(d.Hash))
	}
}

// newScope names and emits the defs of s. Called before the root is typed so
// that refs resolve to final names.
func (e *emitter) newScope(out *bytes.Buffer, s *schema.Schema, base string) *scope {
	sc := &scope{e: e, out: out, s: s, base: base, names: map[string]string{}}
	keys := make([]string, 0, len(s.Defs))
	for k := range s.Defs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		sc.names[k] = claim(e.used, base+"_"+ident(k))
	}
	for _, k := range keys {
		n := s.Defs[k]
		name := sc.names[k]
		if o, ok := n.(*schema.Object); ok && len(o.Props) > 0 {
			sc.objectNamed(o, name, k)
			continue
		}
		if _, ok := n.(*schema.Ref); ok {
			fmt.Fprintf(out, "%s = Any\n\n", name)
			continue
		}
		q := *sc
		q.quote = true
		fmt.Fprintf(out, "%s = %s\n\n", name, q.typ(n, k))
	}
	return sc
}

// optional wraps ann in Optional unless n already admits null.
func optional(n schema.Node, ann string) string {
	if admitsNull(n) || ann == "Any" {
		return ann
	}
	return "Optional[" + ann + "]"
}

func admitsNull(n schema.Node) bool {
	switch n := n.(type) {
	case *schema.Scalar:
		return n.Type == schema.Null
	case *schema.Union:
		for _, v := range n.Variants {
			if admitsNull(v) {
				return true
			}
		}
	}
	return false
}

// typ renders n as a Python type expression. path names hoisted types.
func (c *scope) typ(n schema.Node, path string) string {
	switch n := n.(type) {
	case *schema.Scalar:
		switch n.Type {
		case schema.String:
			return "str"
		case schema.Number:
			return "float"
		case schema.Integer:
			return "int"
		case schema.Boolean:
			return "bool"
		}
		return "None"
	case *schema.Literal:
		return c.literal(n)
	case *schema.Array:
		return "List[" + c.typ(n.Items, path+" item") + "]"
	case *schema.Map:
		return "Dict[str, " + c.typ(n.Values, path+" value") + "]"
	case *schema.Object:
		if len(n.Props) == 0 {
			if n.Additional != nil {
				return "Dict[str, " + c.typ(n.Additional, path+" value") + "]"
			}
			return "Dict[str, Any]"
		}
		return c.object(n, path, "")
	case *schema.Union:
		var parts []string
		seen := map[string]bool{}
		null := false
		for i, v := range n.Variants {
			if s, ok := v.(*schema.Scalar); ok && s.Type == schema.Null {
				null = true
				continue
			}
			t := c.typ(v, path+" v"+strconv.Itoa(i))
			if !seen[t] {
				seen[t] = true
				parts = append(parts, t)
			}
		}
		if t, ok := dedupeAny(parts); ok {
			return t
		}
		switch {
		case len(parts) == 0:
			return "None"
		case len(parts) == 1 && null:
			return "Optional[" + parts[0] + "]"
		case len(parts) == 1:
			return parts[0]
		case null:
			parts = append(parts, "None")
		}
		return "Union[" + strings.Join(parts, ", ") + "]"
	case *schema.Ref:
		name, ok := c.names[n.Name]
		if !ok {
			return "Any"
		}
		if c.quote {
			return pyStr(name)
		}
		return name
	}
	return "Any"
}

func dedupeAny(parts []string) (string, bool) {
	for _, p := range parts {
		if p == "Any" {
			return "Any", true
		}
	}
	return "", false
}

var intRe = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)

func (c *scope) literal(l *schema.Literal) string {
	var lits []string
	other := map[string]bool{}
	var tail []string
	add := func(t string) {
		if !other[t] {
			other[t] = true
			tail = append(tail, t)
		}
	}
	for _, v := range l.Values {
		var x any
		dec := json.NewDecoder(bytes.NewReader(v))
		dec.UseNumber()
		if dec.Decode(&x) != nil {
			add("Any")
			continue
		}
		switch x := x.(type) {
		case string:
			lits = append(lits, pyStr(x))
		case bool:
			if x {
				lits = append(lits, "True")
			} else {
				lits = append(lits, "False")
			}
		case nil:
			lits = append(lits, "None")
		case json.Number:
			if intRe.MatchString(string(x)) {
				lits = append(lits, string(x))
			} else {
				add("float")
			}
		default:
			add("Any")
		}
	}
	if other["Any"] {
		return "Any"
	}
	var parts []string
	if len(lits) > 0 {
		parts = append(parts, "Literal["+strings.Join(lits, ", ")+"]")
	}
	parts = append(parts, tail...)
	if len(parts) == 1 {
		return parts[0]
	}
	return "Union[" + strings.Join(parts, ", ") + "]"
}

// object hoists an inline object as a TypedDict and returns its name.
func (c *scope) object(o *schema.Object, path, want string) string {
	if want == "" {
		want = c.base + "_" + pascal(path)
	}
	return c.objectNamed(o, claim(c.e.used, want), path)
}

func (c *scope) objectNamed(o *schema.Object, name, path string) string {
	// Output roots arrive with want == base+"Output", claimed above; defs
	// arrive pre-claimed. Both go through here exactly once.
	q := *c
	q.quote = false
	var req, opt []string
	for _, p := range o.Props {
		t := q.typ(p.Node, path+" "+p.Name)
		line := "    " + pyStr(p.Name) + ": " + pyStr(t) + ",\n"
		if p.Required {
			req = append(req, line)
		} else {
			opt = append(opt, line)
		}
	}
	td := func(n string, lines []string, total bool) string {
		s := n + " = TypedDict(" + pyStr(n) + ", {\n" + strings.Join(lines, "") + "}"
		if !total {
			s += ", total=False"
		}
		return s + ")\n"
	}
	switch {
	case len(opt) == 0:
		fmt.Fprintf(c.out, "%s\n", td(name, req, true))
	case len(req) == 0:
		fmt.Fprintf(c.out, "%s\n", td(name, opt, false))
	default:
		rn := claim(c.e.used, "_"+name+"_req")
		on := claim(c.e.used, "_"+name+"_opt")
		fmt.Fprintf(c.out, "%s%s", td(rn, req, true), td(on, opt, false))
		fmt.Fprintf(c.out, "\n\nclass %s(%s, %s):\n    pass\n\n", name, rn, on)
	}
	return name
}

// docs renders the docstring lines for one parameter or property: the head,
// type-independent notes, and nested properties (one level per ref).
func (c *scope) docs(n schema.Node, head string, required bool, depth int, seen map[string]bool) []string {
	ind := strings.Repeat("    ", depth)
	m := n.Info()
	text := strings.TrimSpace(m.Description)
	var tags []string
	if !required {
		tags = append(tags, "optional")
	}
	if len(m.Default) > 0 {
		tags = append(tags, "default "+string(m.Default))
	}
	if m.Deprecated {
		tags = append(tags, "deprecated")
	}
	if a, ok := n.(*schema.Any); ok && a.Reason != "" {
		tags = append(tags, "any JSON value: "+a.Reason)
	}
	if len(tags) > 0 {
		if text != "" {
			text += " "
		}
		text += "(" + strings.Join(tags, "; ") + ")"
	}
	text = strings.ReplaceAll(text, "\n", "\n"+ind+"    ")
	lines := []string{ind + head + ": " + text}
	if text == "" {
		lines[0] = ind + head + ":"
	}
	// Nested properties.
	inner := n
	if r, ok := n.(*schema.Ref); ok {
		if seen[r.Name] {
			return lines
		}
		seen = copySet(seen)
		seen[r.Name] = true
		inner = c.s.Resolve(n)
	}
	switch t := inner.(type) {
	case *schema.Array:
		if _, ok := t.Items.(*schema.Ref); ok || isObj(t.Items) {
			return append(lines, c.docs(t.Items, "[]", true, depth+1, seen)[1:]...)
		}
	case *schema.Object:
		for _, p := range t.Props {
			lines = append(lines, c.docs(p.Node, p.Name, p.Required, depth+1, seen)...)
		}
	}
	return lines
}

func isObj(n schema.Node) bool { _, ok := n.(*schema.Object); return ok }

func copySet(s map[string]bool) map[string]bool {
	o := make(map[string]bool, len(s)+1)
	for k := range s {
		o[k] = true
	}
	return o
}

// ModuleName is the Python module (file base) Emit's output for server is
// imported as: dun_mcp.servers.<ModuleName(server)>.
func ModuleName(server string) string { return ident(server) }
