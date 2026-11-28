package outline

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var plainKey = regexp.MustCompile(`^[A-Za-z_$][\w$-]*$`)

// keySeg is a key's segment: .name, or ["a key"] when it is not plain.
func keySeg(k string) string {
	if plainKey.MatchString(k) {
		return "." + k
	}
	return "[" + strconv.Quote(k) + "]"
}

// parseJSON: a node per member and array item, ids $.a.b[2]. A member's
// bytes are "key": value, without the comma; an item's, the value. A
// scalar's value is its note. Comments (JSONC) are skipped.
func parseJSON(t *Tree, ls *lines) error {
	t.data = true
	p := &jsonParser{s: ls.src}
	p.ws()
	if p.i >= len(p.s) {
		return nil
	}
	root := &Node{}
	if err := p.value(root); err != nil {
		return err
	}
	p.ws()
	if p.i < len(p.s) {
		return p.errf("text after the value")
	}
	t.Root.Kind, t.Root.Children = root.Kind, root.Children
	t.Root.Note = root.Note
	return nil
}

type jsonParser struct {
	s []byte
	i int
}

func (p *jsonParser) errf(f string, a ...any) error {
	return fmt.Errorf("line %d: %s", newLines(p.s).lineOf(p.i), fmt.Sprintf(f, a...))
}

// ws skips white space and comments.
func (p *jsonParser) ws() {
	for p.i < len(p.s) {
		switch c := p.s[p.i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			p.i++
		case c == '/' && p.i+1 < len(p.s) && p.s[p.i+1] == '/':
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
		case c == '/' && p.i+1 < len(p.s) && p.s[p.i+1] == '*':
			end := strings.Index(string(p.s[p.i+2:]), "*/")
			if end < 0 {
				p.i = len(p.s)
				return
			}
			p.i += end + 4
		default:
			return
		}
	}
}

// value parses the value at p.i into n: its kind, its children, n.To.
func (p *jsonParser) value(n *Node) error {
	if p.i >= len(p.s) {
		return p.errf("a value expected, the file ended")
	}
	switch c := p.s[p.i]; {
	case c == '{':
		n.Kind = "object"
		p.i++
		for {
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == '}' {
				p.i++
				break
			}
			from := p.i
			k, err := p.str()
			if err != nil {
				return err
			}
			p.ws()
			if p.i >= len(p.s) || p.s[p.i] != ':' {
				return p.errf("':' expected after key %q", k)
			}
			p.i++
			p.ws()
			c := &Node{Seg: keySeg(k), From: from}
			if err := p.value(c); err != nil {
				return err
			}
			n.Children = append(n.Children, c)
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == '}' {
				p.i++
				break
			}
			return p.errf("',' or '}' expected")
		}
	case c == '[':
		n.Kind = "array"
		p.i++
		for idx := 0; ; idx++ {
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ']' {
				p.i++
				break
			}
			c := &Node{Seg: fmt.Sprintf("[%d]", idx), From: p.i}
			if err := p.value(c); err != nil {
				return err
			}
			n.Children = append(n.Children, c)
			p.ws()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.s) && p.s[p.i] == ']' {
				p.i++
				break
			}
			return p.errf("',' or ']' expected")
		}
		n.Note = fmt.Sprintf("[%d]", len(n.Children))
	case c == '"':
		from := p.i
		s, err := p.str()
		if err != nil {
			return err
		}
		n.Kind = "string"
		n.Note = clip(string(p.s[from:p.i]), 40)
		_ = s
	default:
		from := p.i
		for p.i < len(p.s) && strings.IndexByte(",}] \t\r\n/", p.s[p.i]) < 0 {
			p.i++
		}
		lit := string(p.s[from:p.i])
		switch {
		case lit == "true" || lit == "false":
			n.Kind = "bool"
		case lit == "null":
			n.Kind = "null"
		case lit != "" && json.Valid([]byte(lit)):
			n.Kind = "number"
		default:
			p.i = from
			return p.errf("a value expected, got %q", clip(lit, 20))
		}
		n.Note = clip(lit, 40)
	}
	n.To = p.i
	return nil
}

// str parses a string at p.i.
func (p *jsonParser) str() (string, error) {
	if p.i >= len(p.s) || p.s[p.i] != '"' {
		return "", p.errf("a string expected")
	}
	from := p.i
	for p.i++; p.i < len(p.s); p.i++ {
		switch p.s[p.i] {
		case '\\':
			p.i++
		case '"':
			p.i++
			var s string
			if err := json.Unmarshal(p.s[from:p.i], &s); err != nil {
				return "", p.errf("bad string: %v", err)
			}
			return s, nil
		case '\n':
			return "", p.errf("a string runs past its line")
		}
	}
	return "", p.errf("a string is not closed")
}

// parseNotebook: a Jupyter notebook's cells, "cell 1" on, by cell type;
// the note is the first line of the cell's source. The bytes are the
// cell's JSON in the file: a node read shows it as JSON.
func parseNotebook(t *Tree, ls *lines) error {
	if err := parseJSON(t, ls); err != nil {
		return err
	}
	var cells *Node
	for _, c := range t.Root.Children {
		if c.Seg == ".cells" {
			cells = c
		}
	}
	if cells == nil {
		return fmt.Errorf("no cells array")
	}
	t.data = false
	t.Root.Kind, t.Root.Note = "file", ""
	t.Root.Children = nil
	for i, c := range cells.Children {
		var cell struct {
			Type   string          `json:"cell_type"`
			Source json.RawMessage `json:"source"`
		}
		_ = json.Unmarshal(ls.src[c.From:c.To], &cell)
		var src string
		var parts []string
		if json.Unmarshal(cell.Source, &parts) == nil {
			src = strings.Join(parts, "")
		} else {
			_ = json.Unmarshal(cell.Source, &src)
		}
		first := ""
		for _, l := range strings.Split(src, "\n") {
			if strings.TrimSpace(l) != "" {
				first = l
				break
			}
		}
		kind := cell.Type
		if kind == "" {
			kind = "cell"
		}
		t.Root.Children = append(t.Root.Children, &Node{Kind: kind, Seg: fmt.Sprintf("cell %d", i+1), From: c.From, To: c.To,
			Note: strconv.Quote(clip(first, 50))})
	}
	t.Note = fmt.Sprintf("%d cells", len(cells.Children))
	return nil
}
