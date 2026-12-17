package structdoc

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Addresses (docs/structure-mcp.md "Addresses"): <file>#<path>, the path
// a chain of segments joined by dots. A segment is a name, bare or quoted
// ('…' with '' for a quote, or "…" with \"), and any [n] after it:
//
//	plan.md#Steps.'4 Draft the reply'   a heading chain
//	plan.md#'4 Draft the reply'         a heading that is unique in the file
//	plan.md#Notes[2]                    the second of two sibling "Notes"
//	plan.md#Steps.:code[1]              a section's first fenced code block
//	plan.md#:front-matter.title         a front-matter key
//	a.json#items[2].name                a key path; [n] is an array index (0-based)
//	a.json#[0]                          a root array's first element
//
// Under a Markdown section [n] is the nth (1-based) of the siblings that
// share the name, as poly-lsp-mcp's segment numbers them; under data it is
// an array index. Heading names are matched normalized: a dot is a space
// and a run of space one, so '4. Draft the reply' and '4 Draft the reply'
// are the same heading. poly-lsp-mcp's form, one quoted segment holding
// the whole dotted chain ('MCP mode.Selector language'), is read too.

// seg is one segment of a path.
type seg struct {
	name    string
	hasName bool
	quoted  bool
	special bool // a bare :name (:code, :front-matter)
	idx     []int
}

// SplitAddress is address's file and path ("" for the whole document).
func SplitAddress(address string) (file, path string) {
	file, path, _ = strings.Cut(address, "#")
	return strings.TrimSpace(file), strings.TrimSpace(path)
}

// parsePath reads a path.
func parsePath(s string) ([]seg, error) {
	var out []seg
	i := 0
	for i < len(s) {
		var sg seg
		switch c := s[i]; {
		case c == '\'' || c == '"':
			name, n, err := quoted(s[i:])
			if err != nil {
				return nil, err
			}
			sg.name, sg.hasName, sg.quoted = name, true, true
			i += n
		case c == '[':
		default:
			j := i
			for j < len(s) && s[j] != '.' && s[j] != '[' {
				j++
			}
			sg.name = strings.TrimSpace(s[i:j])
			if sg.name == "" {
				return nil, fmt.Errorf("address %q: an empty segment at byte %d", s, i)
			}
			sg.hasName, sg.special = true, strings.HasPrefix(sg.name, ":")
			i = j
		}
		for i < len(s) && s[i] == '[' {
			j := strings.IndexByte(s[i:], ']')
			if j < 0 {
				return nil, fmt.Errorf("address %q: a [ with no ]", s)
			}
			n, err := strconv.Atoi(strings.TrimSpace(s[i+1 : i+j]))
			if err != nil {
				return nil, fmt.Errorf("address %q: [%s] is not a number", s, s[i+1:i+j])
			}
			sg.idx = append(sg.idx, n)
			i += j + 1
		}
		if !sg.hasName && len(sg.idx) == 0 {
			return nil, fmt.Errorf("address %q: an empty segment at byte %d", s, i)
		}
		out = append(out, sg)
		for i < len(s) && s[i] == ' ' {
			i++
		}
		if i < len(s) {
			if s[i] != '.' {
				return nil, fmt.Errorf("address %q: expected . at byte %d (quote a name with dots or brackets)", s, i)
			}
			i++
			for i < len(s) && s[i] == ' ' {
				i++
			}
			if i == len(s) {
				return nil, fmt.Errorf("address %q ends in a dot", s)
			}
		}
	}
	return out, nil
}

// quoted reads a quoted name at s's start: the name and the bytes read.
func quoted(s string) (string, int, error) {
	q := s[0]
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch {
		case q == '"' && c == '\\' && i+1 < len(s):
			i++
			b.WriteByte(s[i])
		case c == q && q == '\'' && i+1 < len(s) && s[i+1] == '\'':
			i++
			b.WriteByte('\'')
		case c == q:
			return b.String(), i + 1, nil
		default:
			b.WriteByte(c)
		}
	}
	return "", 0, fmt.Errorf("address %q: a quote that is not closed", s)
}

// quoteName is name as a segment: bare when it can be, else '…'.
func quoteName(name string) string {
	bare := name != "" && !strings.HasPrefix(name, ":")
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' && r != '/' {
			bare = false
			break
		}
	}
	if bare {
		return name
	}
	return "'" + strings.ReplaceAll(name, "'", "''") + "'"
}

// normName is a heading as a name: dots are spaces, runs of space one.
func normName(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, ".", " ")), " ")
}

// segOf is n's own segment.
func segOf(n *Node) string {
	switch {
	case n.Kind == "front-matter":
		return ":front-matter"
	case n.Kind == "code" && n.style == Markdown:
		k, of := 0, 0
		for _, c := range n.Parent.Children {
			if c.Kind == "code" {
				of++
				if c == n {
					k = of
				}
			}
		}
		if of == 1 {
			return ":code"
		}
		return fmt.Sprintf(":code[%d]", k)
	case n.Index >= 0:
		return fmt.Sprintf("[%d]", n.Index)
	case n.dup > 0:
		return fmt.Sprintf("%s[%d]", quoteName(n.Name), n.dup)
	}
	return quoteName(n.Name)
}

// PathOf is n's path in its document ("" for the root).
func PathOf(n *Node) string {
	var parts []string
	for ; n != nil && n.Parent != nil; n = n.Parent {
		parts = append(parts, segOf(n))
	}
	var b strings.Builder
	for i := len(parts) - 1; i >= 0; i-- {
		p := parts[i]
		if b.Len() > 0 && !strings.HasPrefix(p, "[") {
			b.WriteByte('.')
		}
		b.WriteString(p)
	}
	return b.String()
}

// Resolve is the node at path in d ("" is the root).
func (d *Doc) Resolve(path string) (*Node, error) {
	if path == "" {
		return d.Root, nil
	}
	segs, err := parsePath(path)
	if err != nil {
		return nil, err
	}
	n, err := walk(d.Root, segs)
	if err == nil {
		return n, nil
	}
	if d.Root.md() {
		// A heading that is unique in the file stands for its chain.
		if alt, ok := uniqueHeading(d.Root, segs); ok {
			return alt, nil
		}
		// poly-lsp-mcp's form: one quoted segment holding the chain.
		if len(segs) == 1 && segs[0].quoted && strings.Contains(segs[0].name, ".") {
			var chain []seg
			for _, p := range strings.Split(segs[0].name, ".") {
				chain = append(chain, seg{name: strings.TrimSpace(p), hasName: true})
			}
			chain[len(chain)-1].idx = segs[0].idx
			if n, err2 := walk(d.Root, chain); err2 == nil {
				return n, nil
			}
		}
	}
	return nil, err
}

// uniqueHeading resolves segs from the one section anywhere named segs[0].
func uniqueHeading(root *Node, segs []seg) (*Node, bool) {
	first := segs[0]
	if !first.hasName || first.special || len(first.idx) > 0 {
		return nil, false
	}
	want := normName(first.name)
	var found []*Node
	var visit func(n *Node)
	visit = func(n *Node) {
		for _, c := range n.Children {
			if c.Kind == "section" {
				if c.Name == want {
					found = append(found, c)
				}
				visit(c)
			}
		}
	}
	visit(root)
	if len(found) != 1 {
		return nil, false
	}
	n, err := walk(found[0], segs[1:])
	return n, err == nil
}

func walk(n *Node, segs []seg) (*Node, error) {
	for _, sg := range segs {
		next, err := step(n, sg)
		if err != nil {
			return nil, err
		}
		n = next
	}
	return n, nil
}

// step is n's child named by sg.
func step(n *Node, sg seg) (*Node, error) {
	idx := sg.idx
	switch {
	case sg.special:
		switch sg.name {
		case ":front-matter", ":fm":
			for _, c := range n.Children {
				if c.Kind == "front-matter" {
					return index(c, idx)
				}
			}
			return nil, fmt.Errorf("%s has no front matter", where(n))
		case ":code":
			var codes []*Node
			for _, c := range n.Children {
				if c.Kind == "code" {
					codes = append(codes, c)
				}
			}
			k := 1
			if len(idx) > 0 {
				k, idx = idx[0], idx[1:]
			} else if len(codes) > 1 {
				return nil, fmt.Errorf("%s has %d code blocks: :code[1] to :code[%d]", where(n), len(codes), len(codes))
			}
			if k < 1 || k > len(codes) {
				return nil, fmt.Errorf("%s has %s; no :code[%d]", where(n), count(len(codes), "code block"), k)
			}
			return index(codes[k-1], idx)
		}
		return nil, fmt.Errorf("no %s: the special names are :code and :front-matter", sg.name)
	case !sg.hasName:
		return index(n, idx)
	case n.md():
		want := normName(sg.name)
		var same []*Node
		for _, c := range n.Children {
			if c.Kind == "section" && c.Name == want {
				same = append(same, c)
			}
		}
		if len(idx) > 0 {
			k := idx[0]
			if k < 1 || k > len(same) {
				return nil, fmt.Errorf("%s has %s named %s; no [%d]", where(n), count(len(same), "section"), quoteName(want), k)
			}
			return index(same[k-1], idx[1:])
		}
		switch len(same) {
		case 1:
			return same[0], nil
		case 0:
			return nil, fmt.Errorf("no section %s under %s%s", quoteName(want), where(n), childList(n))
		}
		var opts []string
		for i, c := range same {
			opts = append(opts, fmt.Sprintf("%s[%d] (line %d)", quoteName(want), i+1, c.Line))
		}
		return nil, fmt.Errorf("%s has %d sections named %s: %s", where(n), len(same), quoteName(want), strings.Join(opts, ", "))
	}
	var same []*Node
	for _, c := range n.Children {
		if c.Index < 0 && c.Name == sg.name {
			same = append(same, c)
		}
	}
	switch len(same) {
	case 0:
		return nil, fmt.Errorf("no key %s in %s%s", quoteName(sg.name), where(n), childList(n))
	case 1:
		return index(same[0], idx)
	}
	return nil, fmt.Errorf("%s has the key %s %d times (lines %d and %d): a duplicate key has no address of its own",
		where(n), quoteName(sg.name), len(same), same[0].Line, same[1].Line)
}

// index follows array indexes from n.
func index(n *Node, idx []int) (*Node, error) {
	for _, k := range idx {
		if n.Kind != "array" && n.Kind != "stream" {
			return nil, fmt.Errorf("%s is a %s, not an array: no [%d]", where(n), n.Kind, k)
		}
		if k < 0 {
			k += len(n.Children)
		}
		if k < 0 || k >= len(n.Children) {
			return nil, fmt.Errorf("%s has %s; no [%d]", where(n), count(len(n.Children), "item"), k)
		}
		n = n.Children[k]
	}
	return n, nil
}

// where names n in an error.
func where(n *Node) string {
	if p := PathOf(n); p != "" {
		return p
	}
	return "the document"
}

// childList is ": it has a, b, c" for n's children, at most 12.
func childList(n *Node) string {
	var names []string
	for _, c := range n.Children {
		if len(names) == 12 {
			names = append(names, "…")
			break
		}
		names = append(names, segOf(c))
	}
	if len(names) == 0 {
		return " (it has no children)"
	}
	return " (it has " + strings.Join(names, ", ") + ")"
}
