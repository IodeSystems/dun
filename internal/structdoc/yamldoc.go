package structdoc

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// YAML: yaml.v3's node tree gives where each key and item starts; a block
// entry runs to the comment lines directly above the next one (its head
// comment), so an entry's range is whole lines and the comments outside it
// stay where they are. A flow collection ({a: 1}, [1, 2]) is one node: its
// members are listed but read and edited with it. A file of several
// documents is a stream whose documents are [0], [1], ….

func parseYAML(src []byte, li lineIndex) (*Node, error) {
	dec := yaml.NewDecoder(bytes.NewReader(src))
	var docs []*yaml.Node
	for {
		var y yaml.Node
		err := dec.Decode(&y)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, yamlError(err)
		}
		docs = append(docs, &y)
	}
	b := &ybuild{src: src, li: li}
	root := &Node{Start: 0, End: len(src), Index: -1, style: YAML, open: -1}
	if len(docs) <= 1 {
		var content *yaml.Node
		if len(docs) == 1 && len(docs[0].Content) > 0 {
			content = docs[0].Content[0]
		}
		b.fill(root, content)
		return root, nil
	}
	root.Kind, root.Summary = "stream", count(len(docs), "document")
	starts := make([]int, len(docs))
	for i, d := range docs {
		if i == 0 {
			continue
		}
		starts[i] = b.docStart(d)
	}
	for i, d := range docs {
		end := len(src)
		if i+1 < len(docs) {
			end = starts[i+1]
		}
		c := &Node{Index: i, Start: starts[i], End: end, style: YAML, open: -1}
		var content *yaml.Node
		if len(d.Content) > 0 {
			content = d.Content[0]
		}
		b.fill(c, content)
		root.add(c)
	}
	return root, nil
}

var yamlLine = regexp.MustCompile(`line (\d+)`)

// yamlError is a yaml.v3 error with its line.
func yamlError(err error) error {
	msg := strings.TrimPrefix(err.Error(), "yaml: ")
	pe := &ParseError{Format: "YAML", Problem: Problem{Msg: msg}}
	if m := yamlLine.FindStringSubmatch(msg); m != nil {
		pe.Line, _ = strconv.Atoi(m[1])
		pe.Msg = strings.TrimSpace(strings.TrimPrefix(strings.Replace(msg, m[0], "", 1), ":"))
	}
	return pe
}

type ybuild struct {
	src []byte
	li  lineIndex
}

// off is the byte at yaml's line and column (1-based; columns in runes).
func (b *ybuild) off(line, col int) int {
	o := b.li.start(line, len(b.src))
	for i := 1; i < col && o < len(b.src) && b.src[o] != '\n'; i++ {
		_, n := utf8.DecodeRune(b.src[o:])
		o += n
	}
	return o
}

// docStart is the start of the "---" line that opens document d.
func (b *ybuild) docStart(d *yaml.Node) int {
	line := d.Line
	if len(d.Content) > 0 {
		line = d.Content[0].Line
	}
	for l := line; l >= 1; l-- {
		s := b.li.start(l, len(b.src))
		if bytes.HasPrefix(b.src[s:], []byte("---")) {
			return s
		}
	}
	return b.li.start(line, len(b.src))
}

// fill makes n (whose range is set) the node of y.
func (b *ybuild) fill(n *Node, y *yaml.Node) {
	if y == nil {
		n.Kind, n.Summary = "null", "null"
		return
	}
	switch y.Kind {
	case yaml.AliasNode:
		n.Kind, n.Summary = "alias", "*"+y.Value
	case yaml.ScalarNode:
		n.Kind = scalarKind(y)
		n.block = y.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0
		n.Summary = oneLine(y.Value, 60)
		if n.Kind == "string" && y.Value == "" {
			n.Summary = `""`
		}
	case yaml.MappingNode:
		n.Kind, n.Summary = "object", "{"+count(len(y.Content)/2, "key")+"}"
		if y.Style&yaml.FlowStyle != 0 {
			for i := 0; i+1 < len(y.Content); i += 2 {
				c := &Node{Name: y.Content[i].Value, Index: -1, style: YAML, open: -1, NoRange: "inside a flow mapping: read or edit the mapping"}
				b.flow(c, y.Content[i+1])
				n.add(c)
			}
			return
		}
		var kids []*Node
		for i := 0; i+1 < len(y.Content); i += 2 {
			k := y.Content[i]
			c := &Node{Name: k.Value, Index: -1, style: YAML, open: -1}
			b.place(c, b.off(k.Line, k.Column))
			kids = append(kids, c)
			n.add(c)
		}
		b.ends(n, kids)
		for i, c := range kids {
			b.fill(c, y.Content[2*i+1])
		}
	case yaml.SequenceNode:
		n.Kind, n.Summary = "array", "["+count(len(y.Content), "item")+"]"
		if y.Style&yaml.FlowStyle != 0 {
			for i, v := range y.Content {
				c := &Node{Index: i, style: YAML, open: -1, NoRange: "inside a flow sequence: read or edit the sequence"}
				b.flow(c, v)
				n.add(c)
			}
			return
		}
		var kids []*Node
		for i, v := range y.Content {
			c := &Node{Index: i, style: YAML, open: -1}
			b.place(c, b.dash(b.off(v.Line, v.Column)))
			kids = append(kids, c)
			n.add(c)
		}
		b.ends(n, kids)
		for i, c := range kids {
			b.fill(c, y.Content[i])
		}
	}
}

// flow fills a node inside a flow collection: no range of its own.
func (b *ybuild) flow(n *Node, y *yaml.Node) {
	n.Line = y.Line
	n.EndLine = y.Line
	switch y.Kind {
	case yaml.MappingNode:
		n.Kind, n.Summary = "object", "{"+count(len(y.Content)/2, "key")+"}"
		for i := 0; i+1 < len(y.Content); i += 2 {
			c := &Node{Name: y.Content[i].Value, Index: -1, style: YAML, open: -1, NoRange: n.NoRange}
			b.flow(c, y.Content[i+1])
			n.add(c)
		}
	case yaml.SequenceNode:
		n.Kind, n.Summary = "array", "["+count(len(y.Content), "item")+"]"
		for i, v := range y.Content {
			c := &Node{Index: i, style: YAML, open: -1, NoRange: n.NoRange}
			b.flow(c, v)
			n.add(c)
		}
	case yaml.AliasNode:
		n.Kind, n.Summary = "alias", "*"+y.Value
	default:
		n.Kind, n.Summary = scalarKind(y), oneLine(y.Value, 60)
	}
}

// dash is the "-" before an item at off, when it is on the item's line.
func (b *ybuild) dash(off int) int {
	p := off - 1
	ls := lineStart(b.src, off)
	for p >= ls && (b.src[p] == ' ' || b.src[p] == '\t') {
		p--
	}
	if p >= ls && b.src[p] == '-' {
		return p
	}
	// "-" alone on the line above: the item starts there.
	if ls > 0 {
		pl := lineStart(b.src, ls-1)
		if t := strings.TrimSpace(string(b.src[pl:ls])); t == "-" {
			return pl + bytes.IndexByte(b.src[pl:ls], '-')
		}
	}
	return off
}

// place starts c at off: its line when only space is before it there.
func (b *ybuild) place(c *Node, off int) {
	ls := lineStart(b.src, off)
	if blankBefore(b.src, off) {
		c.Start, c.indent = ls, string(b.src[ls:off])
		return
	}
	c.Start, c.inline = off, true
	c.indent = strings.Repeat(" ", utf8.RuneCount(b.src[ls:off]))
}

// ends ends each of kids: at the head comment of the next, the last at
// n's end less the blank and comment lines after it.
func (b *ybuild) ends(n *Node, kids []*Node) {
	for i, c := range kids {
		if i+1 < len(kids) {
			c.End = b.lead(kids[i+1])
			continue
		}
		c.End = b.trimTail(c, n.End)
	}
}

// lead is where c's head comment starts: the comment lines directly above
// it, no more indented than it is.
func (b *ybuild) lead(c *Node) int {
	if c.inline {
		return c.Start
	}
	s := c.Start
	for s > 0 {
		ps := lineStart(b.src, s-1)
		line := string(b.src[ps:s])
		t := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(t, "#") || len(line)-len(t) > len(c.indent) {
			break
		}
		s = ps
	}
	return s
}

// trimTail is end less the blank lines, and the comment lines no more
// indented than c, that end the range c starts.
func (b *ybuild) trimTail(c *Node, end int) int {
	for end > c.Start {
		ps := lineStart(b.src, end-1)
		if ps <= c.Start {
			break
		}
		line := strings.TrimRight(string(b.src[ps:end]), "\r\n")
		t := strings.TrimLeft(line, " \t")
		if t != "" && !(strings.HasPrefix(t, "#") && len(line)-len(t) <= len(c.indent)) {
			break
		}
		end = ps
	}
	return end
}

func scalarKind(y *yaml.Node) string {
	switch y.ShortTag() {
	case "!!str", "!!binary", "!!timestamp":
		return "string"
	case "!!int", "!!float":
		return "number"
	case "!!bool":
		return "bool"
	case "!!null":
		return "null"
	}
	return "string"
}
