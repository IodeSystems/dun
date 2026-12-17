package structdoc

import (
	"errors"
	"fmt"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// TOML: go-toml v2 decodes the file (its errors carry the line) and its
// unstable parser gives each expression's bytes. A key's node is its line
// (or lines, for a multi-line value); a [table]'s is its header and its own
// keys, up to the head comment of the next header, so its subtables are
// its children but not in its text. A table only implied (by a dotted key
// or a subtable's header) and an array of tables are spread over the file:
// they have no text of their own, and their keys and elements do.

func parseTOML(src []byte, li lineIndex) (*Node, error) {
	var v map[string]any
	if err := toml.Unmarshal(src, &v); err != nil {
		pe := &ParseError{Format: "TOML", Problem: Problem{Msg: err.Error()}}
		var de *toml.DecodeError
		if errors.As(err, &de) {
			pe.Line, _ = de.Position()
		}
		return nil, pe
	}
	b := &tbuild{src: src}
	root := &Node{Kind: "table", Start: 0, End: len(src), Index: -1, style: TOML, open: -1}
	cur := root
	var headers []*Node
	var p unstable.Parser
	p.Reset(src)
	for p.NextExpression() {
		e := p.Expression()
		switch e.Kind {
		case unstable.KeyValue:
			keys := keyParts(e.Key())
			parent := cur
			for _, k := range keys[:len(keys)-1] {
				parent = b.table(parent, k, "a table implied by dotted keys: its keys are each a node")
			}
			r := e.Raw
			start := int(r.Offset)
			if blankBefore(src, start) {
				start = lineStart(src, start)
			}
			n := &Node{Name: keys[len(keys)-1], Index: -1, style: TOML, open: -1, Start: start, End: lineEnd(src, int(r.Offset+r.Length)-1)}
			b.value(n, e.Value())
			parent.add(n)
		case unstable.Table, unstable.ArrayTable:
			keys := keyParts(e.Key())
			first := e.Key()
			first.Next()
			start := lineStart(src, int(first.Node().Raw.Offset))
			parent := root
			for _, k := range keys[:len(keys)-1] {
				parent = b.table(parent, k, "a table implied by a subtable's header: its keys are each a node")
				if parent.Kind == "array" && len(parent.Children) > 0 {
					parent = parent.Children[len(parent.Children)-1]
				}
			}
			last := keys[len(keys)-1]
			header := "[" + strings.Join(quoteKeys(keys), ".") + "]"
			if e.Kind == unstable.Table {
				t := b.table(parent, last, "")
				t.NoRange, t.Start, t.Summary = "", start, header
				cur = t
			} else {
				arr := b.child(parent, last)
				if arr == nil {
					arr = &Node{Name: last, Kind: "array", Index: -1, style: TOML, open: -1, NoRange: "an array of tables: its elements are each a node"}
					parent.add(arr)
				}
				t := &Node{Kind: "table", Index: len(arr.Children), style: TOML, open: -1, Start: start, Summary: "[" + header + "]"}
				arr.add(t)
				arr.Summary = "[" + count(len(arr.Children), "table") + "]"
				cur = t
			}
			headers = append(headers, cur)
		}
	}
	if err := p.Error(); err != nil {
		return nil, &ParseError{Format: "TOML", Problem: Problem{Msg: err.Error()}}
	}
	// Each header's table ends at the next header's head comment.
	root.body = len(src)
	if len(headers) > 0 {
		root.body = b.lead(headers[0].Start)
	}
	for i, t := range headers {
		end := len(src)
		if i+1 < len(headers) {
			end = b.lead(headers[i+1].Start)
		}
		t.End = end
		t.body = b.trimTail(t.Start, end)
	}
	root.body = b.trimTail(0, root.body)
	summarize(root)
	return root, nil
}

type tbuild struct{ src []byte }

// child is parent's child named k, nil for none.
func (b *tbuild) child(parent *Node, k string) *Node {
	for _, c := range parent.Children {
		if c.Index < 0 && c.Name == k {
			return c
		}
	}
	return nil
}

// table is parent's table k, made (spread over the file, why) when absent.
func (b *tbuild) table(parent *Node, k, why string) *Node {
	if c := b.child(parent, k); c != nil {
		return c
	}
	t := &Node{Name: k, Kind: "table", Index: -1, style: TOML, open: -1, NoRange: why}
	if why == "" {
		t.NoRange = "set below"
	}
	parent.add(t)
	return t
}

// value fills a key's node from its value.
func (b *tbuild) value(n *Node, v *unstable.Node) {
	switch v.Kind {
	case unstable.Array:
		n.Kind = "array"
		k := 0
		for it := v.Children(); it.Next(); {
			c := &Node{Index: k, style: TOML, open: -1, NoRange: "inside an array value: read or edit the array"}
			b.value(c, it.Node())
			n.add(c)
			k++
		}
		n.Summary = "[" + count(k, "item") + "]"
	case unstable.InlineTable:
		n.Kind = "inline-table"
		k := 0
		for it := v.Children(); it.Next(); {
			kv := it.Node()
			keys := keyParts(kv.Key())
			c := &Node{Name: strings.Join(keys, "."), Index: -1, style: TOML, open: -1, NoRange: "inside an inline table: read or edit the table"}
			b.value(c, kv.Value())
			n.add(c)
			k++
		}
		n.Summary = "{" + count(k, "key") + "}"
	case unstable.String:
		n.Kind, n.Summary = "string", fmt.Sprintf("%q", oneLine(string(v.Data), 60))
	case unstable.Integer:
		n.Kind, n.Summary = "integer", string(v.Data)
	case unstable.Float:
		n.Kind, n.Summary = "float", string(v.Data)
	case unstable.Bool:
		n.Kind, n.Summary = "bool", string(v.Data)
	default:
		n.Kind, n.Summary = "datetime", string(v.Data)
	}
}

// summarize gives each table its key count.
func summarize(n *Node) {
	for _, c := range n.Children {
		summarize(c)
	}
	if n.Kind == "table" {
		s := "{" + count(len(n.Children), "key") + "}"
		if n.Summary != "" && strings.HasPrefix(n.Summary, "[") {
			s = n.Summary + " " + s
		}
		n.Summary = s
	}
}

func keyParts(it unstable.Iterator) []string {
	var out []string
	for it.Next() {
		out = append(out, string(it.Node().Data))
	}
	return out
}

func quoteKeys(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k
		for _, r := range k {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
				out[i] = fmt.Sprintf("%q", k)
				break
			}
		}
	}
	return out
}

// lead is the start of the comment lines directly above the line at s.
func (b *tbuild) lead(s int) int {
	for s > 0 {
		ps := lineStart(b.src, s-1)
		if !strings.HasPrefix(strings.TrimLeft(string(b.src[ps:s]), " \t"), "#") {
			break
		}
		s = ps
	}
	return s
}

// trimTail is end less the blank lines before it, not before start's line.
func (b *tbuild) trimTail(start, end int) int {
	for end > start {
		ps := lineStart(b.src, end-1)
		if ps <= start || strings.TrimSpace(string(b.src[ps:end])) != "" {
			break
		}
		end = ps
	}
	return end
}
