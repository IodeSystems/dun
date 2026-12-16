// Package frontmatter reads the leading --- block of a markdown file:
// SKILL.md files and memory notes. A leaf, so harness and memory share it.
package frontmatter

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Split returns the top-level scalar keys of a leading ---
// block, and the body after it. It reads the subset SKILL.md files use:
// key: value, quoted values, | or > blocks for a long description, and
// a value wrapped onto indented lines below its key.
func Split(text string) (map[string]string, string) {
	meta := map[string]string{}
	text = strings.TrimPrefix(text, "\ufeff")
	if !strings.HasPrefix(text, "---") {
		return meta, text
	}
	rest := text[3:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return meta, text
	}
	block, body := rest[:end], rest[end+4:]
	if i := strings.IndexByte(body, '\n'); i >= 0 {
		body = body[i+1:]
	} else {
		body = ""
	}
	lines := strings.Split(block, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r")
		if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		// The indented lines under the key: a block's (| or >), a
		// scalar's continuation (a description wrapped onto the next
		// lines, quoted or not), or a nested map or list, which is skipped.
		var more []string
		for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t") || strings.TrimSpace(lines[i+1]) == "") {
			i++
			more = append(more, strings.TrimSpace(strings.TrimRight(lines[i], "\r")))
		}
		for len(more) > 0 && more[len(more)-1] == "" {
			more = more[:len(more)-1]
		}
		switch {
		case blockIndicator.MatchString(v):
			v = strings.TrimSpace(strings.Join(more, " "))
		case len(more) > 0 && (v != "" || !nested(more[0])):
			v = strings.TrimSpace(strings.Join(append([]string{v}, more...), " "))
		}
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			if v[0] == '"' {
				var u string
				if json.Unmarshal([]byte(v), &u) == nil {
					v = u
				} else {
					v = v[1 : len(v)-1]
				}
			} else {
				v = strings.ReplaceAll(v[1:len(v)-1], "''", "'")
			}
		}
		meta[k] = v
	}
	return meta, body
}

// blockIndicator is a | or > block's header, with its chomping and
// indentation indicators: |, >-, |+, >2, |2-.
var blockIndicator = regexp.MustCompile(`^[|>]([+-]?[0-9]?|[0-9][+-])$`)

// nested reports whether the first indented line under an empty value
// starts a map (key: …) or a list (- …) rather than continuing a scalar.
func nested(first string) bool {
	if first == "" || first[0] == '"' || first[0] == '\'' {
		return false
	}
	return strings.HasPrefix(first, "- ") || first == "-" || nestedKey.MatchString(first)
}

var nestedKey = regexp.MustCompile(`^[^\s:]+:(\s|$)`)
