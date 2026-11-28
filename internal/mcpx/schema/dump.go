package schema

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Dump renders a Schema as stable, indented text (for goldens and
// debugging). Server text is quoted with strconv.Quote.
func Dump(s *Schema) string {
	var b strings.Builder
	dumpNode(&b, 0, "root", s.Root)
	if len(s.Defs) > 0 {
		b.WriteString("defs:\n")
		names := make([]string, 0, len(s.Defs))
		for k := range s.Defs {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			dumpNode(&b, 1, strconv.Quote(k), s.Defs[k])
		}
	}
	return b.String()
}

func dumpNode(b *strings.Builder, depth int, label string, n Node) {
	ind := strings.Repeat("  ", depth)
	fmt.Fprintf(b, "%s%s: %s\n", ind, label, head(n))
	if n == nil {
		return
	}
	m := n.Info()
	mi := ind + "    "
	if m.Title != "" {
		fmt.Fprintf(b, "%stitle %s\n", mi, strconv.Quote(m.Title))
	}
	if m.Description != "" {
		fmt.Fprintf(b, "%sdescription %s\n", mi, strconv.Quote(m.Description))
	}
	if m.Format != "" {
		fmt.Fprintf(b, "%sformat %s\n", mi, strconv.Quote(m.Format))
	}
	if m.Default != nil {
		fmt.Fprintf(b, "%sdefault %s\n", mi, m.Default)
	}
	for _, e := range m.Examples {
		fmt.Fprintf(b, "%sexample %s\n", mi, e)
	}
	if m.Deprecated {
		fmt.Fprintf(b, "%sdeprecated\n", mi)
	}
	switch n := n.(type) {
	case *Array:
		dumpNode(b, depth+1, "items", n.Items)
	case *Object:
		for _, p := range n.Props {
			l := "prop " + strconv.Quote(p.Name)
			if p.Required {
				l += " required"
			}
			dumpNode(b, depth+1, l, p.Node)
		}
		if n.Additional != nil {
			dumpNode(b, depth+1, "additional", n.Additional)
		}
	case *Map:
		if n.Keys != nil {
			dumpNode(b, depth+1, "keys", n.Keys)
		}
		dumpNode(b, depth+1, "values", n.Values)
	case *Union:
		for i, v := range n.Variants {
			dumpNode(b, depth+1, "variant "+strconv.Itoa(i), v)
		}
	}
}

func head(n Node) string {
	var parts []string
	num := func(k string, f *float64) {
		if f != nil {
			parts = append(parts, k+"="+fmtNum(*f))
		}
	}
	cnt := func(k string, i *int) {
		if i != nil {
			parts = append(parts, k+"="+strconv.Itoa(*i))
		}
	}
	switch n := n.(type) {
	case nil:
		return "<nil>"
	case *Scalar:
		parts = append(parts, string(n.Type))
		num("min", n.Minimum)
		num("max", n.Maximum)
		num("xmin", n.ExclusiveMinimum)
		num("xmax", n.ExclusiveMaximum)
		num("multipleOf", n.MultipleOf)
		cnt("minLength", n.MinLength)
		cnt("maxLength", n.MaxLength)
		if n.Pattern != "" {
			parts = append(parts, "pattern="+strconv.Quote(n.Pattern))
		}
	case *Literal:
		vals := make([]string, len(n.Values))
		for i, v := range n.Values {
			vals[i] = string(v)
		}
		parts = append(parts, "literal", strings.Join(vals, " | "))
	case *Array:
		parts = append(parts, "array")
		cnt("minItems", n.MinItems)
		cnt("maxItems", n.MaxItems)
		if n.UniqueItems {
			parts = append(parts, "unique")
		}
	case *Object:
		parts = append(parts, "object")
		if n.Closed {
			parts = append(parts, "closed")
		}
		cnt("minProps", n.MinProperties)
		cnt("maxProps", n.MaxProperties)
	case *Map:
		parts = append(parts, "map")
		cnt("minProps", n.MinProperties)
		cnt("maxProps", n.MaxProperties)
	case *Union:
		parts = append(parts, "union")
		if n.OneOf {
			parts = append(parts, "oneOf")
		}
	case *Ref:
		parts = append(parts, "ref", strconv.Quote(n.Name))
	case *Any:
		parts = append(parts, "any")
		if n.Reason != "" {
			parts = append(parts, "FALLBACK", strconv.Quote(n.Reason))
		}
	default:
		parts = append(parts, fmt.Sprintf("%T", n))
	}
	return strings.Join(parts, " ")
}
