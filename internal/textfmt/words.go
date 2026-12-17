package textfmt

import (
	"fmt"
	"strings"
)

// SplitWords splits a line as a shell does words: blanks separate, single
// quotes keep everything, in double quotes a backslash escapes only " and
// a backslash, outside quotes it keeps the next character.
func SplitWords(s string) ([]string, error) {
	var out []string
	var b strings.Builder
	in, quote, esc := false, rune(0), false
	for _, r := range s {
		switch {
		case esc:
			if quote == '"' && r != '"' && r != '\\' {
				b.WriteRune('\\') // in double quotes, \ escapes only " and \
			}
			b.WriteRune(r)
			esc = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				b.WriteRune(r)
			}
		case quote == '"':
			switch r {
			case '"':
				quote = 0
			case '\\':
				esc = true
			default:
				b.WriteRune(r)
			}
		case r == '\\':
			esc, in = true, true
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if in {
				out = append(out, b.String())
				b.Reset()
				in = false
			}
		default:
			b.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unclosed %c quote", quote)
	}
	if esc {
		b.WriteRune('\\')
	}
	if in {
		out = append(out, b.String())
	}
	return out, nil
}
