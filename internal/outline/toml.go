package outline

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	tomlHeader = regexp.MustCompile(`^\s*(\[\[?)\s*(.*?)\s*(\]\]?)\s*(?:#.*)?$`)
	tomlDate   = regexp.MustCompile(`^\d{4}-\d\d-\d\d`)
)

// parseTOML: a node per table ([a.b] is $.a.b, the n-th [[a]] is $.a[n])
// with its keys as children, and the keys before the first table at the
// top level. A key's value may span lines (arrays, inline tables,
// multi-line strings).
func parseTOML(t *Tree, ls *lines) error {
	t.data = true
	parent := t.Root
	var table *Node
	arrays := map[string]int{}
	closeTable := func(end int) {
		if table != nil {
			table.End = trimYAML(ls, table.Start, end)
		}
	}
	for i := 1; i <= ls.n(); i++ {
		l := ls.text(i)
		s := strings.TrimSpace(l)
		if s == "" || strings.HasPrefix(s, "#") {
			continue
		}
		if m := tomlHeader.FindStringSubmatch(l); m != nil && strings.HasPrefix(s, "[") {
			if (m[1] == "[[") != (m[3] == "]]") {
				return fmt.Errorf("line %d: a table header with %s…%s", i, m[1], m[3])
			}
			parts, err := tomlKey(m[2])
			if err != nil {
				return fmt.Errorf("line %d: %v", i, err)
			}
			closeTable(i - 1)
			seg := ""
			for _, p := range parts {
				seg += keySeg(p)
			}
			kind := "table"
			if m[1] == "[[" {
				kind = "array table"
				idx := arrays[seg]
				arrays[seg]++
				seg += fmt.Sprintf("[%d]", idx)
			}
			table = &Node{Kind: kind, Seg: seg, Start: i}
			t.Root.Children = append(t.Root.Children, table)
			parent = table
			continue
		}
		eq := tomlEquals(l)
		if eq < 0 {
			return fmt.Errorf("line %d: neither a table header nor key = value", i)
		}
		parts, err := tomlKey(l[:eq])
		if err != nil {
			return fmt.Errorf("line %d: %v", i, err)
		}
		end, err := tomlValueEnd(ls, i, eq+1)
		if err != nil {
			return err
		}
		seg := ""
		for _, p := range parts {
			seg += keySeg(p)
		}
		val := strings.TrimSpace(l[eq+1:])
		n := &Node{Kind: tomlKind(val), Seg: seg, Start: i, End: end}
		if end == i {
			n.Note = clip(stripComment(val), 40)
		}
		parent.Children = append(parent.Children, n)
		i = end
	}
	closeTable(ls.n())
	return nil
}

// tomlKey splits a dotted key: a.b, "a b".c, 'lit'.d.
func tomlKey(s string) ([]string, error) {
	var parts []string
	s = strings.TrimSpace(s)
	for s != "" {
		var p string
		switch s[0] {
		case '"':
			end := -1
			for j := 1; j < len(s); j++ {
				if s[j] == '\\' {
					j++
				} else if s[j] == '"' {
					end = j
					break
				}
			}
			if end < 0 {
				return nil, fmt.Errorf("key %q: a quote is not closed", s)
			}
			q, err := strconv.Unquote(s[:end+1])
			if err != nil {
				q = s[1:end]
			}
			p, s = q, s[end+1:]
		case '\'':
			end := strings.Index(s[1:], "'")
			if end < 0 {
				return nil, fmt.Errorf("key %q: a quote is not closed", s)
			}
			p, s = s[1:end+1], s[end+2:]
		default:
			end := strings.IndexByte(s, '.')
			if end < 0 {
				end = len(s)
			}
			p, s = strings.TrimSpace(s[:end]), s[end:]
			if p == "" {
				return nil, fmt.Errorf("an empty key part")
			}
		}
		parts = append(parts, p)
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, ".") {
			s = strings.TrimSpace(s[1:])
		} else if s != "" {
			return nil, fmt.Errorf("key: %q after a part", s)
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("an empty key")
	}
	return parts, nil
}

// tomlEquals is the index of the = after a key, outside quotes; -1 if none.
func tomlEquals(l string) int {
	q := byte(0)
	for i := 0; i < len(l); i++ {
		c := l[i]
		switch {
		case q != 0:
			if c == '\\' && q == '"' {
				i++
			} else if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == '=':
			return i
		case c == '#':
			return -1
		}
	}
	return -1
}

// tomlValueEnd is the last line of the value that starts at line i, byte
// col: brackets balanced and multi-line strings closed.
func tomlValueEnd(ls *lines, i, col int) (int, error) {
	depth := 0
	quote := ""
	for ln := i; ln <= ls.n(); ln++ {
		l := ls.text(ln)
		j := 0
		if ln == i {
			j = col
		}
		for ; j < len(l); j++ {
			c := l[j]
			if quote != "" {
				switch {
				case c == '\\' && quote[0] == '"':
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
					q += q + q
				}
				quote = q
				j += len(q) - 1
			case '[', '{':
				depth++
			case ']', '}':
				depth--
			}
		}
		if len(quote) == 1 {
			return 0, fmt.Errorf("line %d: a string is not closed", ln)
		}
		if depth <= 0 && quote == "" {
			return ln, nil
		}
	}
	return 0, fmt.Errorf("line %d: the value is not closed", i)
}

func tomlKind(v string) string {
	switch {
	case strings.HasPrefix(v, `"`) || strings.HasPrefix(v, "'"):
		return "string"
	case strings.HasPrefix(v, "["):
		return "array"
	case strings.HasPrefix(v, "{"):
		return "inline table"
	case strings.HasPrefix(v, "true") || strings.HasPrefix(v, "false"):
		return "bool"
	case tomlDate.MatchString(v):
		return "datetime"
	}
	return "number"
}

func stripComment(v string) string {
	q := byte(0)
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case q != 0:
			if c == '\\' && q == '"' {
				i++
			} else if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == '#':
			return strings.TrimSpace(v[:i])
		}
	}
	return strings.TrimSpace(v)
}
