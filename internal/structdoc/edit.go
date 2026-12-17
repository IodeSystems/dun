package structdoc

import (
	"bytes"
	"fmt"
	"strings"
)

// The edit kinds.
const (
	OpReplace = "replace" // the node's text becomes Text, or OldText in it becomes NewText
	OpDelete  = "delete"
	OpBefore  = "before" // Text goes before the node, as its sibling
	OpAfter   = "after"  // Text goes after the node, as its sibling
	OpAppend  = "append" // Text goes in the node, after its last child
)

// Edit is one change to one node.
type Edit struct {
	Op string
	// Text is the node's new text (replace) or the text put in (before,
	// after, append).
	Text string
	// OldText and NewText: replace OldText, which must occur exactly once
	// in the node's text, with NewText.
	OldText, NewText string
}

// Apply is d's text with e made to n. It does not parse the result.
//
// Text put beside a node takes its place's form: a YAML entry is
// re-indented to its siblings' indentation, a line-based node (a section,
// a YAML or TOML entry) gets its own lines, and a JSON value the commas
// its place needs.
func (d *Doc) Apply(n *Node, e Edit) ([]byte, error) {
	op := e.Op
	if op == "" {
		op = OpReplace
	}
	if n.NoRange != "" && !(op == OpAppend && n.Kind == "array" && n.style == TOML) {
		return nil, fmt.Errorf("%s has no text of its own: %s", where(n), n.NoRange)
	}
	switch op {
	case OpReplace:
		if e.OldText != "" {
			body := d.Src[n.Start:n.End]
			switch c := bytes.Count(body, []byte(e.OldText)); c {
			case 0:
				return nil, fmt.Errorf("old_text is not in %s (read it again: doc_read)", where(n))
			case 1:
			default:
				return nil, fmt.Errorf("old_text is in %s %d times: give more of the text around it, to match once", where(n), c)
			}
			i := n.Start + bytes.Index(body, []byte(e.OldText))
			return splice(d.Src, i, i+len(e.OldText), e.NewText), nil
		}
		if e.NewText != "" && e.Text == "" {
			return nil, fmt.Errorf("new_text goes with old_text; to replace the whole node give text")
		}
		if n == d.Root {
			return splice(d.Src, 0, len(d.Src), e.Text), nil
		}
		return splice(d.Src, n.Start, n.End, d.fit(n, e.Text, n.inline, n.End)), nil
	case OpDelete:
		if n == d.Root {
			return nil, fmt.Errorf("the document cannot be deleted: replace it, or delete its parts")
		}
		return d.del(n)
	case OpBefore, OpAfter:
		if n == d.Root {
			return nil, fmt.Errorf("the document has no siblings: append to it")
		}
		if e.Text == "" {
			return nil, fmt.Errorf("%s needs text", op)
		}
		return d.insert(n, op == OpAfter, e.Text)
	case OpAppend:
		if e.Text == "" {
			return nil, fmt.Errorf("append needs text")
		}
		return d.appendTo(n, e.Text)
	}
	return nil, fmt.Errorf("no edit %q: replace, delete, before, after or append", op)
}

func splice(src []byte, from, to int, text string) []byte {
	out := make([]byte, 0, len(src)-(to-from)+len(text))
	out = append(out, src[:from]...)
	out = append(out, text...)
	return append(out, src[to:]...)
}

// lineBased: the node's text is whole lines.
func lineBased(n *Node) bool { return n.style != JSON }

// fit is text as it goes where n is (YAML: n's indentation; inline: its
// first line continues a line), ending in a newline when its place does.
func (d *Doc) fit(n *Node, text string, inline bool, end int) string {
	if !lineBased(n) || text == "" {
		return text
	}
	if n.style == YAML {
		text = reindent(text, n.indent, inline)
	}
	if end > 0 && end <= len(d.Src) && d.Src[end-1] == '\n' && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return text
}

// reindent puts text at indent: its common indentation becomes indent.
// When inline, its first line continues the line it goes on, and the rest
// keep their indentation when none is less than indent (the node's text as
// read), else they get indent too.
func reindent(text, indent string, inline bool) string {
	lines := strings.Split(text, "\n")
	from := 0
	if inline {
		lines[0] = strings.TrimLeft(lines[0], " \t")
		from = 1
	}
	common := -1
	for _, l := range lines[from:] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		w := len(l) - len(strings.TrimLeft(l, " \t"))
		if common < 0 || w < common {
			common = w
		}
	}
	if common < 0 {
		return strings.Join(lines, "\n")
	}
	if inline && common >= len(indent) {
		return strings.Join(lines, "\n")
	}
	for i := from; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if inline {
			lines[i] = indent + lines[i]
		} else {
			lines[i] = indent + lines[i][common:]
		}
	}
	return strings.Join(lines, "\n")
}

// sibling is n's sibling k away (nil at either end).
func sibling(n *Node, k int) *Node {
	if n.Parent == nil {
		return nil
	}
	for i, c := range n.Parent.Children {
		if c == n {
			if j := i + k; j >= 0 && j < len(n.Parent.Children) {
				return n.Parent.Children[j]
			}
			return nil
		}
	}
	return nil
}

func (d *Doc) del(n *Node) ([]byte, error) {
	if n.style == JSON {
		p := n.Parent
		next, prev := sibling(n, 1), sibling(n, -1)
		switch {
		case next != nil:
			return splice(d.Src, n.Start, next.Start, ""), nil
		case prev != nil:
			return splice(d.Src, prev.End, n.End, ""), nil
		default:
			return splice(d.Src, p.open+1, p.close, ""), nil
		}
	}
	if n.inline {
		// A YAML key after "- ": the next key moves up beside the dash.
		next := sibling(n, 1)
		if next == nil || next.inline || next.NoRange != "" {
			return nil, fmt.Errorf("%s is the only key of its item: delete the item (%s) instead", where(n), where(n.Parent))
		}
		return splice(d.Src, n.Start, next.Start+len(next.indent), ""), nil
	}
	return splice(d.Src, n.Start, n.End, ""), nil
}

// sep is the white space before n, after its parent's bracket or the comma
// before it (JSON).
func (d *Doc) sep(n *Node) string {
	i := n.Start
	for i > 0 {
		switch d.Src[i-1] {
		case ' ', '\t', '\n', '\r':
			i--
			continue
		}
		break
	}
	return string(d.Src[i:n.Start])
}

func (d *Doc) insert(n *Node, after bool, text string) ([]byte, error) {
	if n.style == JSON {
		sep := d.sep(n)
		if after {
			return splice(d.Src, n.End, n.End, ","+sep+text), nil
		}
		return splice(d.Src, n.Start, n.Start, text+","+sep), nil
	}
	if after {
		return d.putLines(n.End, d.fit(n, text, false, -1)), nil
	}
	if n.inline {
		// Before a key after "- ": it takes the dash, the key moves down.
		t := strings.TrimRight(reindent(text, n.indent, true), "\n")
		return splice(d.Src, n.Start, n.Start, t+"\n"+n.indent), nil
	}
	return d.putLines(n.Start, d.fit(n, text, false, -1)), nil
}

// putLines puts text, as whole lines, at off (a line's start or the end).
func (d *Doc) putLines(off int, text string) []byte {
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if off > 0 && d.Src[off-1] != '\n' {
		text = "\n" + text
	}
	return splice(d.Src, off, off, text)
}

func (d *Doc) appendTo(n *Node, text string) ([]byte, error) {
	switch n.style {
	case JSON:
		if n.open < 0 {
			return nil, fmt.Errorf("%s is a %s: only an object or array takes a child", where(n), n.Kind)
		}
		if len(n.Children) > 0 {
			return d.insert(n.Children[len(n.Children)-1], true, text)
		}
		return splice(d.Src, n.open+1, n.open+1, text), nil
	case Markdown:
		if !n.md() {
			return nil, fmt.Errorf("%s is a %s: only a section or the document takes a child", where(n), n.Kind)
		}
		return d.putLines(n.End, text), nil
	case TOML:
		switch {
		case n.Kind == "array" && n.NoRange != "":
			last := n.Children[len(n.Children)-1]
			return d.putLines(last.End, text), nil
		case n.Kind != "table":
			return nil, fmt.Errorf("%s is a %s: only a table takes a key (to change an inline value, replace it)", where(n), n.Kind)
		}
		return d.putLines(n.body, text), nil
	}
	// YAML, and Markdown's front matter.
	if n.Kind != "object" && n.Kind != "array" && n.Kind != "front-matter" && n.Kind != "stream" {
		return nil, fmt.Errorf("%s is a %s: only a mapping or sequence takes a child", where(n), n.Kind)
	}
	if len(n.Children) == 0 {
		return nil, fmt.Errorf("%s has no child to put it beside: replace %s with its new text", where(n), where(n))
	}
	last := n.Children[len(n.Children)-1]
	if last.NoRange != "" {
		return nil, fmt.Errorf("%s is a flow collection: replace it whole", where(n))
	}
	return d.insert(last, true, text)
}
