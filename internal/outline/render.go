package outline

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Render is the outline of t: a header line, then one line per node,
// indented two spaces a level:
//
//	<id>  [<kind>] <start>-<end> <size> [<note>] [(+N)]
//
// The kind is left out where the id says it (func X, ## Title). (+N): N
// children below the depth shown. A node with more than MaxChildren
// children shows ShowChildren and one summary line; a chain of single
// children is the last one's line. Past MaxLines, fewer levels are shown.
func Render(t *Tree, s Settings) string {
	r := renderer{s: s}
	depth := s.MaxDepth
	var out []string
	for ; depth >= 1; depth-- {
		out = r.lines(t.Root, depth)
		if len(out) <= s.MaxLines {
			break
		}
	}
	depth = max(depth, 1)
	var b strings.Builder
	b.WriteString(r.header(t))
	if deep := r.deepest(t.Root, 0); deep > depth && depth < s.MaxDepth {
		fmt.Fprintf(&b, "; %d of %d levels (line budget %d)", depth, deep, s.MaxLines)
	}
	if len(out) > s.MaxLines {
		cut := len(out) - s.MaxLines + 1
		out = append(out[:s.MaxLines-1], fmt.Sprintf("… %d more lines: outline a part with node:<id>, or offset/limit", cut))
	}
	for _, l := range out {
		b.WriteString("\n" + l)
	}
	return b.String()
}

type renderer struct{ s Settings }

func (r renderer) header(t *Tree) string {
	var b strings.Builder
	if t.sub {
		fmt.Fprintf(&b, "%s node %s: %s", t.Path, t.Root.ID, t.Root.Kind)
		if t.Root.Start > 0 {
			fmt.Fprintf(&b, ", lines %d-%d", t.Root.Start, t.Root.End)
		}
		fmt.Fprintf(&b, ", %s", humanSize(t.Root.Size))
	} else if t.Format == "dir" {
		fmt.Fprintf(&b, "%s: directory, %s", t.Path, t.Root.Note)
		if t.Root.Size > 0 {
			b.WriteString(", " + humanSize(t.Root.Size))
		}
	} else {
		fmt.Fprintf(&b, "%s: %s, %d lines, %s", t.Path, t.Format, t.Lines, humanSize(t.Size))
	}
	if t.Note != "" {
		b.WriteString("; " + t.Note)
	}
	return b.String()
}

// kept reports whether the kind filters keep n.
func (r renderer) kept(n *Node) bool {
	if slices.Contains(r.s.Exclude, n.Kind) {
		return false
	}
	if len(r.s.Include) == 0 || slices.Contains(r.s.Include, n.Kind) {
		return true
	}
	for _, c := range n.Children {
		if r.kept(c) {
			return true
		}
	}
	return false
}

func (r renderer) children(n *Node) []*Node {
	var out []*Node
	for _, c := range n.Children {
		if r.kept(c) {
			out = append(out, c)
		}
	}
	return out
}

func (r renderer) deepest(n *Node, d int) int {
	m := d
	for _, c := range r.children(n) {
		m = max(m, r.deepest(c, d+1))
	}
	return m
}

// lines renders n's children down to depth levels.
func (r renderer) lines(n *Node, depth int) []string {
	var out []string
	var rec func(p *Node, level int)
	rec = func(p *Node, level int) {
		kids := r.children(p)
		shown := kids
		if len(kids) > r.s.MaxChildren {
			shown = kids[:r.s.ShowChildren]
		}
		for _, c := range shown {
			// A chain of single children is its last link's line.
			for k := 0; r.s.CollapseSingle && k < r.s.CollapseMax; k++ {
				cc := r.children(c)
				if len(cc) != 1 {
					break
				}
				c = cc[0]
			}
			below := r.children(c)
			hidden := 0
			if level >= depth {
				hidden = len(below)
			}
			out = append(out, r.line(c, level, hidden))
			if level < depth {
				rec(c, level+1)
			}
		}
		if len(shown) < len(kids) {
			out = append(out, strings.Repeat("  ", level-1)+summary(kids[len(shown):]))
		}
	}
	rec(n, 1)
	return out
}

func (r renderer) line(n *Node, level, hidden int) string {
	var b strings.Builder
	b.WriteString(strings.Repeat("  ", level-1))
	b.WriteString(n.ID)
	if n.skipped {
		return b.String() + "  " + n.Note
	}
	b.WriteString(" ")
	if !n.quiet {
		b.WriteString(" " + n.Kind)
	}
	if n.Start > 0 {
		b.WriteString(" " + lineRange(n.Start, n.End))
	}
	b.WriteString(" " + humanSize(n.Size))
	if n.Note != "" {
		b.WriteString(" " + n.Note)
	}
	if hidden > 0 {
		fmt.Fprintf(&b, " (+%d)", hidden)
	}
	return b.String()
}

// summary is the line for the children not shown: "… 34 more: 28 func,
// 6 type (lines 210-940)".
func summary(rest []*Node) string {
	count := map[string]int{}
	from, to := 0, 0
	for _, n := range rest {
		count[n.Kind]++
		if n.Start > 0 && (from == 0 || n.Start < from) {
			from = n.Start
		}
		to = max(to, n.End)
	}
	kinds := make([]string, 0, len(count))
	for k := range count {
		kinds = append(kinds, k)
	}
	sort.Slice(kinds, func(i, j int) bool {
		if count[kinds[i]] != count[kinds[j]] {
			return count[kinds[i]] > count[kinds[j]]
		}
		return kinds[i] < kinds[j]
	})
	parts := make([]string, len(kinds))
	for i, k := range kinds {
		parts[i] = fmt.Sprintf("%d %s", count[k], k)
	}
	s := fmt.Sprintf("… %d more: %s", len(rest), strings.Join(parts, ", "))
	if from > 0 {
		s += " (lines " + lineRange(from, to) + ")"
	}
	return s
}

func lineRange(a, b int) string {
	if a == b {
		return fmt.Sprint(a)
	}
	return fmt.Sprintf("%d-%d", a, b)
}

// humanSize is n bytes, short: 512B, 1.2K, 34K, 1.1M.
func humanSize(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%dB", n)
	case n < 10_000:
		return fmt.Sprintf("%.1fK", float64(n)/1024)
	case n < 1_000_000:
		return fmt.Sprintf("%dK", (n+512)/1024)
	default:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	}
}

// Sub is the tree below n: Render of it outlines that part.
func (t *Tree) Sub(n *Node) *Tree {
	c := *t
	c.Root, c.Note, c.sub = n, "", true
	return &c
}

// Window is the tree with the top-level nodes that overlap lines a..b
// (b <= 0: to the end).
func (t *Tree) Window(a, b int) *Tree {
	if b <= 0 {
		b = t.Lines
	}
	root := *t.Root
	root.Children = nil
	for _, c := range t.Root.Children {
		if c.End >= a && c.Start <= b {
			root.Children = append(root.Children, c)
		}
	}
	c := *t
	c.Root = &root
	c.Note = strings.TrimSpace(fmt.Sprintf("lines %d-%d. %s", a, b, t.Note))
	return &c
}
