package outline

import (
	"regexp"
	"strings"
)

var (
	jsDecl = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?(?:async\s+)?` +
		`(function\*?|class|interface|type|enum|const\s+enum|const|let|var|namespace|module)\s*([A-Za-z_$][\w$]*)?`)
	jsExportDefault = regexp.MustCompile(`^export\s+default\b`)
	jsExportsAssign = regexp.MustCompile(`^((?:module\.)?exports(?:\.[A-Za-z_$][\w$]*)?)\s*=`)
	jsMember        = regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|readonly|async|abstract|override|declare|get|set)\s+)*\*?\s*` +
		`(#?[A-Za-z_$][\w$]*)\s*(\(|<|[?!]?\s*[:=;]|$)`)
	jsNotMember = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "return": true, "catch": true,
		"else": true, "do": true, "try": true, "throw": true, "case": true, "default": true, "new": true, "super": true, "this": true}
)

// jsLine is what the scanner knows of a line's start.
type jsLine struct {
	depth int  // open brackets of any kind before it
	code  bool // it starts in code: not in a comment or a template string
}

// scanJS is each line's bracket depth at its start. Strings, template
// literals (with ${} nesting), comments and regex literals (guessed from
// the token before the /) are skipped.
func scanJS(src []byte, ls *lines) []jsLine {
	out := make([]jsLine, ls.n()+2)
	depth := 0
	line := 1
	out[1] = jsLine{0, true}
	// modes: 'c' code, 'b' block comment, '`' template; tmpl holds the brace
	// depth at each ${ so its } returns to the template.
	mode := byte('c')
	var tmpl []int
	prev := byte('(') // the last significant code byte, for the regex guess
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c == '\n' {
			line++
			if line <= ls.n() {
				out[line] = jsLine{depth, mode == 'c'}
			}
			continue
		}
		switch mode {
		case 'b':
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				mode = 'c'
				i++
			}
			continue
		case '`':
			switch {
			case c == '\\':
				i++
			case c == '`':
				mode, prev = 'c', 'a'
			case c == '$' && i+1 < len(src) && src[i+1] == '{':
				tmpl = append(tmpl, depth)
				depth++
				mode = 'c'
				i++
			}
			continue
		}
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i+1 < len(src) && src[i+1] != '\n' {
				i++
			}
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			mode = 'b'
			i++
			continue
		case c == '"' || c == '\'':
			for i++; i < len(src) && src[i] != c && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
				}
			}
			if i < len(src) && src[i] == '\n' {
				i-- // an unclosed string ends at its line
			}
			prev = 'a'
			continue
		case c == '`':
			mode = '`'
			continue
		case c == '/' && strings.IndexByte("(,=:[!&|?{};+-*%<>~^", prev) >= 0:
			inClass := false
			for i++; i < len(src) && src[i] != '\n'; i++ {
				if src[i] == '\\' {
					i++
					continue
				}
				if src[i] == '[' {
					inClass = true
				} else if src[i] == ']' {
					inClass = false
				} else if src[i] == '/' && !inClass {
					break
				}
			}
			if i < len(src) && src[i] == '\n' {
				i--
			}
			prev = 'a'
			continue
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if c == '}' && len(tmpl) > 0 && tmpl[len(tmpl)-1] == depth-1 {
				tmpl = tmpl[:len(tmpl)-1]
				depth--
				mode = '`'
				continue
			}
			depth = max(0, depth-1)
		}
		prev = c
		if isWord(c) {
			prev = 'a'
			// return /re/ and typeof /re/: a keyword before / is not a value.
			j := i
			for j+1 < len(src) && isWord(src[j+1]) {
				j++
			}
			switch string(src[i : j+1]) {
			case "return", "typeof", "case", "do", "else", "in", "of", "yield", "await", "void", "delete":
				prev = '('
			}
			i = j
		}
	}
	return out
}

func isWord(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// parseJS: top-level declarations (function, class, interface, type, enum,
// const/let/var, namespace, export default, module.exports) and a class's
// members. Heuristic, from bracket depth: a declaration runs to the line
// before the next statement at its depth; the comments and decorators just
// above it are its own.
func parseJS(t *Tree, ls *lines) {
	info := scanJS(ls.src, ls)
	t.Root.Children = jsItems(ls, info, 1, ls.n(), 0, func(l string) (string, string, bool) {
		s := strings.TrimSpace(l)
		if m := jsDecl.FindStringSubmatch(s); m != nil {
			kind := strings.Fields(m[1])[0]
			kind = strings.TrimSuffix(kind, "*")
			if m[2] == "" {
				return kind, "export default", jsExportDefault.MatchString(s)
			}
			if kind == "let" || kind == "var" {
				kind = "const"
			}
			return kind, kind + " " + m[2], true
		}
		if jsExportDefault.MatchString(s) {
			return "export", "export default", true
		}
		if m := jsExportsAssign.FindStringSubmatch(s); m != nil {
			return "export", m[1], true
		}
		return "", "", false
	})
	for _, c := range t.Root.Children {
		if c.Kind != "class" && c.Kind != "interface" {
			continue
		}
		// The body: the lines after the one that opens it, before the
		// last (its closing brace).
		body := c.Start
		for body < c.End && info[body+1].depth == 0 {
			body++
		}
		c.Children = jsItems(ls, info, body+1, c.End-1, 1, func(l string) (string, string, bool) {
			m := jsMember.FindStringSubmatch(l)
			if m == nil || jsNotMember[m[1]] {
				return "", "", false
			}
			kind := "field"
			if m[2] == "(" || m[2] == "<" {
				kind = "method"
			}
			return kind, m[1], true
		})
	}
}

// jsItems are the declarations match finds on lines from..to that start at
// depth depth.
func jsItems(ls *lines, info []jsLine, from, to, depth int, match func(string) (kind, seg string, ok bool)) []*Node {
	var out []*Node
	starts := func(i int) bool {
		if !info[i].code || info[i].depth != depth || ls.blank(i) {
			return false
		}
		s := strings.TrimSpace(ls.text(i))
		// A closing bracket or an operator continues the statement above.
		return !strings.HasPrefix(s, "}") && !strings.HasPrefix(s, ")") && !strings.HasPrefix(s, "]") &&
			!strings.HasPrefix(s, ".") && !strings.HasPrefix(s, "?") && !strings.HasPrefix(s, ":")
	}
	lead := func(i int) bool { // a comment or a decorator line, which belongs to what follows
		s := strings.TrimSpace(ls.text(i))
		return strings.HasPrefix(s, "//") || strings.HasPrefix(s, "/*") || strings.HasPrefix(s, "*") || strings.HasPrefix(s, "@")
	}
	var cur *Node
	closeAt := func(i int) {
		if cur == nil {
			return
		}
		end := i - 1
		for end > cur.Start && (ls.blank(end) || lead(end) && info[end].depth == depth) {
			end--
		}
		cur.End = end
		out = append(out, cur)
		cur = nil
	}
	for i := from; i <= to; i++ {
		if !starts(i) || lead(i) {
			continue
		}
		closeAt(i)
		kind, seg, ok := match(ls.text(i))
		if !ok {
			continue
		}
		start := i
		for start > from && info[start-1].depth == depth && !ls.blank(start-1) && (lead(start-1) || !info[start-1].code) {
			start--
		}
		cur = &Node{Kind: kind, Seg: seg, Start: start, quiet: strings.HasPrefix(seg, kind+" ")}
	}
	closeAt(to + 1)
	return out
}
