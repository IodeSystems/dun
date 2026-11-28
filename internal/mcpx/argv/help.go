package argv

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/iodesystems/dun/internal/mcpx/schema"
)

const width = 80

// syntax is how usage writes the flag: --name <type>.
func (f *flag) syntax() string {
	switch f.kind {
	case kBool:
		return "--" + f.name
	case kJSON, kObject:
		return "--" + f.name + "-json <json>"
	}
	return "--" + f.name + " " + f.valueShow()
}

func (f *flag) valueShow() string {
	switch f.kind {
	case kString:
		return "<string>"
	case kInt:
		return "<int>"
	case kNum:
		return "<number>"
	case kBool:
		return "<bool>"
	case kEnum:
		return "<" + strings.Join(enumTexts(f.enum), "|") + ">"
	case kList:
		it := f.item.valueShow()
		it = strings.TrimSuffix(strings.TrimPrefix(it, "<"), ">")
		if f.listSplits() {
			return "<" + it + ",…>"
		}
		return "<" + it + ">…"
	}
	return "<json>"
}

func enumTexts(vs []json.RawMessage) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = clean(literalText(v), false) // server text: no escapes on a terminal
	}
	return out
}

// Help is the tool's --help: usage line, description, one line per flag.
func Help(server, tool string, doc schema.Doc) string {
	return HelpWith(doc, Options{Cmd: strings.TrimSpace(server + " " + tool)})
}

// HelpWith is Help for ParseWith's command line: o.Cmd is the command
// words; positionals, stdin and globals are shown.
func HelpWith(doc schema.Doc, o Options) string {
	if o.Cmd == "" {
		o.Cmd = doc.Name
	}
	t := buildTable(doc, o)
	var b strings.Builder
	b.WriteString(wrap(t.usageLine(o.Cmd), "", "    "))
	desc := doc.Description
	if desc == "" {
		desc = doc.Title
	}
	for _, para := range strings.Split(clean(desc, true), "\n\n") {
		if para = strings.TrimSpace(para); para != "" {
			b.WriteString(wrap(para, "  ", "  "))
		}
	}
	for _, f := range t.flags {
		b.WriteString(f.helpLine(t))
	}
	for _, g := range o.Globals {
		b.WriteString(wrap("--"+g.Name+" "+g.Show+" \x00 "+clean(g.Desc, false), "  ", "      "))
	}
	if o.Stdin != "" {
		b.WriteString(wrap("stdin, when it is a file or a pipe, fills "+strconv.Quote(o.Stdin)+".", "  ", "  "))
	}
	b.WriteString(wrap("--json <obj> \x00 whole call as JSON; --args-file <path>: the same, from a file. Later wins: file, --json, flags.", "  ", "      "))
	if len(t.jsonOnly) > 0 {
		names := make([]string, len(t.jsonOnly))
		for i, n := range t.jsonOnly {
			names[i] = strconv.Quote(n)
		}
		b.WriteString(wrap("only through --json: "+strings.Join(names, ", "), "  ", "    "))
	}
	b.WriteString(wrap("A value of - reads stdin (once). Defaults are not sent unless given.", "  ", "  "))
	return b.String()
}

func (f *flag) helpLine(t *table) string {
	var head string
	switch f.kind {
	case kBool:
		head = "--[no-]" + f.name
	case kObject:
		if f.meta.Description == "" {
			return ""
		}
		head = "--" + f.name + ".*"
	case kJSON:
		head = "--" + f.name + "-json <json" + shapeSuffix(t.schema, f.node) + ">"
	default:
		head = f.syntax()
	}
	var parts []string
	if d := clean(f.meta.Description, false); d != "" {
		parts = append(parts, d)
	} else if d := clean(f.meta.Title, false); d != "" {
		parts = append(parts, d)
	}
	if f.meta.Default != nil {
		parts = append(parts, "(default "+defaultText(f.meta.Default)+")")
	}
	switch {
	case f.required && f.kind != kObject:
		parts = append(parts, "[required]")
	case f.reqWith != "":
		parts = append(parts, "[required with --"+f.reqWith+".*]")
	}
	if f.meta.Deprecated {
		parts = append(parts, "[deprecated]")
	}
	if i := slices.Index(t.o.Positional, f.name); i >= 0 {
		parts = append(parts, "[or argument "+strconv.Itoa(i+1)+"]")
	}
	line := head
	if len(parts) > 0 {
		line += " \x00 " + strings.Join(parts, " ")
	}
	return wrap(line, "  ", "      ")
}

func defaultText(raw []byte) string {
	s := clean(literalText(raw), false)
	if s == "" || strings.ContainsAny(s, " \t") {
		return strconv.Quote(s)
	}
	return s
}

// shapeSuffix is " <shape>" for a --x-json flag, "" when it adds nothing.
func shapeSuffix(s *schema.Schema, n schema.Node) string {
	if n == nil {
		return ""
	}
	if a, ok := n.(*schema.Any); ok && a.Reason == "" {
		return ""
	}
	return " " + shape(s, n, 0)
}

// shape is a one-line type sketch: {a, b?: int}, [string], int|string.
func shape(s *schema.Schema, n schema.Node, depth int) string {
	if depth > 2 {
		return "…"
	}
	switch x := n.(type) {
	case *schema.Scalar:
		if x.Type == schema.Integer {
			return "int"
		}
		return string(x.Type)
	case *schema.Literal:
		return strings.Join(enumTexts(x.Values), "|")
	case *schema.Array:
		return "[" + shape(s, x.Items, depth+1) + "]"
	case *schema.Map:
		return "{string: " + shape(s, x.Values, depth+1) + "}"
	case *schema.Object:
		var fs []string
		for _, p := range x.Props {
			e := p.Name
			if !p.Required {
				e += "?"
			}
			if depth < 2 {
				e += ": " + shape(s, p.Node, depth+1)
			}
			fs = append(fs, e)
		}
		return "{" + strings.Join(fs, ", ") + "}"
	case *schema.Union:
		var vs []string
		for _, v := range x.Variants {
			vs = append(vs, shape(s, v, depth+1))
		}
		return strings.Join(vs, "|")
	case *schema.Ref:
		return x.Name
	}
	return "json"
}

// HelpServer lists a server's tools: name and the first sentence.
func HelpServer(server string, docs []schema.Doc) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s <tool> [flags]  (%d tools; <tool> --help lists its flags)\n", clean(server, false), len(docs))
	col := 0
	for _, d := range docs {
		col = max(col, len(clean(d.Name, false)))
	}
	col = min(col, 28) + 4
	for _, d := range docs {
		d.Name = clean(d.Name, false)
		desc := d.Description
		if desc == "" {
			desc = d.Title
		}
		first := firstSentence(clean(desc, false))
		pad := strings.Repeat(" ", max(2, col-len(d.Name)))
		b.WriteString(wrap(first, "  "+d.Name+pad, strings.Repeat(" ", col+2)))
	}
	return b.String()
}

func firstSentence(s string) string {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '.' && s[i+1] == ' ' {
			return s[:i+1]
		}
	}
	return s
}

// clean makes text single-line safe: control characters become spaces,
// format characters (bidi overrides, zero-width) are dropped,
// runs of space collapse. keepParas keeps blank-line paragraph breaks.
func clean(s string, keepParas bool) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var paras []string
	if keepParas {
		paras = strings.Split(s, "\n\n")
	} else {
		paras = []string{s}
	}
	for i, p := range paras {
		p = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.IsSpace(r) {
				return ' '
			}
			if unicode.Is(unicode.Cf, r) { // bidi overrides, zero-width marks
				return -1
			}
			return r
		}, p)
		paras[i] = strings.Join(strings.Fields(p), " ")
	}
	return strings.TrimSpace(strings.Join(paras, "\n\n"))
}

// wrap breaks s at width, first line prefixed first, others hang. Ends in \n.
func wrap(s, first, hang string) string {
	var b strings.Builder
	line := first
	empty := true
	gap := " "
	for _, w := range strings.Fields(s) {
		if w == "\x00" {
			gap = "  "
			continue
		}
		if !empty && len(line)+1+len([]rune(w)) > width {
			b.WriteString(line + "\n")
			line, empty = hang, true
		}
		if !empty {
			line += gap
		}
		gap = " "
		line += w
		empty = false
	}
	b.WriteString(line + "\n")
	return b.String()
}
