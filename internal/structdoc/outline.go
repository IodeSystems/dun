package structdoc

import (
	"fmt"
	"strings"
)

// Outline is n and what is under it, to depth levels (0: all): one line a
// node, its path, kind, lines and summary. The first line names the file,
// its format, its length and its base.
func (d *Doc) Outline(n *Node, depth int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s  %s  %s  base %s  (addresses: %s#<path>)\n", d.Path, d.Format, count(len(d.lines), "line"), d.Hash, d.Path)
	for _, p := range d.Problems {
		fmt.Fprintf(&b, "problem: %s\n", p)
	}
	if n == d.Root {
		if len(n.Children) == 0 {
			fmt.Fprintf(&b, "(the document is a %s: %s)\n", n.Kind, n.Summary)
		}
		for _, c := range n.Children {
			outline(&b, c, 0, depth)
		}
		return b.String()
	}
	outline(&b, n, 0, depth+1)
	return b.String()
}

func outline(b *strings.Builder, n *Node, lvl, depth int) {
	fmt.Fprintf(b, "%s#%s  %s  %s", strings.Repeat("  ", lvl), PathOf(n), n.Kind, lines(n))
	if n.Summary != "" {
		fmt.Fprintf(b, "  %s", n.Summary)
	}
	if n.NoRange != "" {
		b.WriteString("  (no text of its own)")
	}
	if depth > 0 && lvl+1 >= depth && len(n.Children) > 0 {
		fmt.Fprintf(b, "  (+%s)", count(descendants(n), "node"))
	}
	b.WriteByte('\n')
	if depth > 0 && lvl+1 >= depth {
		return
	}
	for _, c := range n.Children {
		outline(b, c, lvl+1, depth)
	}
}

func descendants(n *Node) int {
	k := len(n.Children)
	for _, c := range n.Children {
		k += descendants(c)
	}
	return k
}

// lines is "L3" or "L3-9".
func lines(n *Node) string {
	if n.EndLine <= n.Line {
		return fmt.Sprintf("L%d", n.Line)
	}
	return fmt.Sprintf("L%d-%d", n.Line, n.EndLine)
}
