package structdoc

import (
	"encoding/json"
	"errors"
	"fmt"
)

// JSON: encoding/json says whether it is valid (and where it is not); a
// small scanner over the valid text gives each member's range, its key
// through its value, and each container's brackets, for the commas an
// edit adds or takes away.

func parseJSON(src []byte, li lineIndex) (*Node, error) {
	var v any
	if err := json.Unmarshal(src, &v); err != nil {
		pe := &ParseError{Format: "JSON", Problem: Problem{Msg: err.Error()}}
		var se *json.SyntaxError
		if errors.As(err, &se) {
			off := int(se.Offset) - 1
			pe.Line = li.line(max(off, 0))
		} else if len(src) > 0 {
			pe.Line = li.line(len(src) - 1)
		}
		return nil, pe
	}
	s := &jscan{src: src}
	root := &Node{Index: -1, style: JSON, open: -1}
	s.ws()
	s.value(root)
	root.Start, root.End = 0, len(src)
	return root, nil
}

type jscan struct {
	src []byte
	i   int
}

func (s *jscan) ws() {
	for s.i < len(s.src) {
		switch s.src[s.i] {
		case ' ', '\t', '\n', '\r':
			s.i++
		default:
			return
		}
	}
}

// value scans one value at s.i into n: kind, children, open/close; n.End
// is after it. The input is valid JSON.
func (s *jscan) value(n *Node) {
	n.open, n.close = -1, -1
	start := s.i
	switch c := s.src[s.i]; c {
	case '{':
		n.Kind, n.open = "object", s.i
		s.i++
		s.ws()
		for s.src[s.i] != '}' {
			kstart := s.i
			s.str()
			c := &Node{Index: -1, style: JSON, Start: kstart}
			_ = json.Unmarshal(s.src[kstart:s.i], &c.Name)
			s.ws()
			s.i++ // :
			s.ws()
			s.value(c)
			n.add(c)
			s.ws()
			if s.src[s.i] == ',' {
				s.i++
				s.ws()
			}
		}
		n.close = s.i
		s.i++
		n.Summary = "{" + count(len(n.Children), "key") + "}"
	case '[':
		n.Kind, n.open = "array", s.i
		s.i++
		s.ws()
		for k := 0; s.src[s.i] != ']'; k++ {
			c := &Node{Index: k, style: JSON, Start: s.i}
			s.value(c)
			n.add(c)
			s.ws()
			if s.src[s.i] == ',' {
				s.i++
				s.ws()
			}
		}
		n.close = s.i
		s.i++
		n.Summary = "[" + count(len(n.Children), "item") + "]"
	case '"':
		s.str()
		var str string
		_ = json.Unmarshal(s.src[start:s.i], &str)
		n.Kind, n.Summary = "string", fmt.Sprintf("%q", oneLine(str, 60))
	default:
		for s.i < len(s.src) {
			switch s.src[s.i] {
			case ',', '}', ']', ' ', '\t', '\n', '\r':
				goto done
			}
			s.i++
		}
	done:
		lit := string(s.src[start:s.i])
		switch lit {
		case "true", "false":
			n.Kind = "bool"
		case "null":
			n.Kind = "null"
		default:
			n.Kind = "number"
		}
		n.Summary = lit
	}
	n.End = s.i
}

// str skips a string at s.i.
func (s *jscan) str() {
	s.i++
	for s.src[s.i] != '"' {
		if s.src[s.i] == '\\' {
			s.i++
		}
		s.i++
	}
	s.i++
}
