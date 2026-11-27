package outline

import (
	"regexp"
	"strings"
)

var pyDef = regexp.MustCompile(`^(\s*)(?:async\s+)?(def|class)\s+([A-Za-z_]\w*)`)

// pyLine is what the scanner knows of a line.
type pyLine struct {
	logical bool // the line starts a statement: not inside brackets or a string
	indent  int  // columns, a tab to the next multiple of 8
	blank   bool // empty, or only a comment
}

// scanPython marks each line: whether it starts a statement, its indent.
func scanPython(ls *lines) []pyLine {
	out := make([]pyLine, ls.n()+1)
	depth := 0
	quote := "" // the open string's delimiter: ', ", ''' or """
	for i := 1; i <= ls.n(); i++ {
		l := ls.text(i)
		trim := strings.TrimSpace(l)
		out[i] = pyLine{logical: depth == 0 && quote == "", indent: indentOf(l), blank: trim == "" || strings.HasPrefix(trim, "#")}
		if quote != "" || depth > 0 {
			out[i].blank = trim == ""
		}
		for j := 0; j < len(l); j++ {
			c := l[j]
			if quote != "" {
				switch {
				case c == '\\':
					j++
				case strings.HasPrefix(l[j:], quote):
					j += len(quote) - 1
					quote = ""
				}
				continue
			}
			switch c {
			case '#':
				j = len(l)
			case '"', '\'':
				q := string(c)
				if strings.HasPrefix(l[j:], q+q+q) {
					q = q + q + q
				}
				quote = q
				j += len(q) - 1
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth = max(0, depth-1)
			}
		}
		if len(quote) == 1 && !strings.HasSuffix(l, "\\") {
			quote = "" // a one-quote string ends with its line
		}
	}
	return out
}

func indentOf(l string) int {
	n := 0
	for _, c := range l {
		switch c {
		case ' ':
			n++
		case '\t':
			n = n/8*8 + 8
		default:
			return n
		}
	}
	return n
}

// parsePython: a node per def and class, nested by indentation, from its
// first decorator to its last non-blank line. The segment is "def name" or
// "class Name" (async def is def).
func parsePython(t *Tree, ls *lines) {
	info := scanPython(ls)
	type open struct {
		n      *Node
		indent int
	}
	var stack []open
	parentAt := func(indent, line int) *Node {
		for len(stack) > 0 && (stack[len(stack)-1].indent >= indent || stack[len(stack)-1].n.End < line) {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			return t.Root
		}
		return stack[len(stack)-1].n
	}
	for i := 1; i <= ls.n(); i++ {
		if !info[i].logical {
			continue
		}
		m := pyDef.FindStringSubmatch(ls.text(i))
		if m == nil {
			continue
		}
		ind := info[i].indent
		start := i
		for start > 1 && info[start-1].logical && strings.HasPrefix(strings.TrimSpace(ls.text(start-1)), "@") && info[start-1].indent == ind {
			start--
		}
		// The block ends before the next statement at this indent or less.
		end := ls.n()
		for j := i + 1; j <= ls.n(); j++ {
			if info[j].logical && !info[j].blank && info[j].indent <= ind {
				end = j - 1
				break
			}
		}
		for end > i && (info[end].blank && (ls.blank(end) || info[end].indent <= ind)) {
			end--
		}
		n := &Node{Kind: m[2], Seg: m[2] + " " + m[3], Start: start, End: end, quiet: true}
		p := parentAt(ind, start)
		p.Children = append(p.Children, n)
		stack = append(stack, open{n, ind})
	}
}
