package outline

import (
	"fmt"
	"sort"
	"strings"
)

// grepLineMax is the longest line text shown under a part.
const grepLineMax = 200

// RenderGrep is t cut to the parts that hold hits (line numbers, sorted,
// unique): each part's line as Render prints it, then the hit lines in
// it (not in a part below it) as "L123: text", ctx lines of context
// around them as "L122- text". text gives a line's text; ok is false
// past the end. Past s.MaxLines the rest is one summary line.
func RenderGrep(t *Tree, s Settings, hits []int, text func(line int) (string, bool), ctx int) string {
	r := renderer{s: s}
	var out []string
	printed := map[int]bool{}
	inside := func(n *Node, h int) bool { return h >= n.Start && h <= n.End }
	has := func(n *Node) bool {
		i := sort.SearchInts(hits, n.Start)
		return i < len(hits) && hits[i] <= n.End
	}
	hit := map[int]bool{}
	for _, h := range hits {
		hit[h] = true
	}
	emit := func(level, line int) {
		if printed[line] {
			return
		}
		printed[line] = true
		tx, ok := text(line)
		if !ok {
			return
		}
		if len(tx) > grepLineMax {
			tx = tx[:grepLineMax] + "…"
		}
		sep := "-"
		if hit[line] {
			sep = ":"
		}
		out = append(out, fmt.Sprintf("%sL%d%s %s", strings.Repeat("  ", max(level, 1)), line, sep, tx))
	}
	var rec func(n *Node, level int)
	rec = func(n *Node, level int) {
		var kids []*Node
		for _, c := range r.children(n) {
			if c.Start > 0 && has(c) {
				kids = append(kids, c)
			}
		}
		lo, hi := n.Start, n.End
		if lo < 1 {
			lo = 1
		}
		inKid := func(h int) bool {
			for _, k := range kids {
				if inside(k, h) {
					return true
				}
			}
			return false
		}
		var direct []int
		for _, h := range hits {
			if h >= lo && h <= hi && !inKid(h) {
				direct = append(direct, h)
			}
		}
		flush := func(before int) { // direct hits before line `before`
			for len(direct) > 0 && direct[0] < before {
				h := direct[0]
				direct = direct[1:]
				for l := max(h-ctx, lo); l <= min(h+ctx, hi); l++ {
					if !inKid(l) {
						emit(level, l)
					}
				}
			}
		}
		for _, k := range kids {
			flush(k.Start)
			out = append(out, r.line(k, level+1, 0))
			rec(k, level+1)
		}
		flush(hi + 1)
	}
	rec(t.Root, 0)
	var b strings.Builder
	b.WriteString(r.header(t))
	if len(out) > s.MaxLines {
		cut := len(out) - s.MaxLines + 1
		out = append(out[:s.MaxLines-1], fmt.Sprintf("… %d more lines: narrow the grep, or outline a part with node:<id>", cut))
	}
	for _, l := range out {
		b.WriteString("\n" + l)
	}
	return b.String()
}

// SetNote sets the note the node with this id shows after its size.
func (t *Tree) SetNote(id, note string) {
	var rec func(n *Node) bool
	rec = func(n *Node) bool {
		if n.ID == id && n != t.Root {
			n.Note = note
			return true
		}
		for _, c := range n.Children {
			if rec(c) {
				return true
			}
		}
		return false
	}
	rec(t.Root)
}

// WithNote is t with its own line's note set.
func (t *Tree) WithNote(note string) *Tree {
	c := *t
	c.Note = note
	return &c
}
