package acp

import (
	"strings"
	"unicode"
)

// slashText is a command's reply as the editor gets it. Editors render
// agent text as markdown, which joins lines and collapses spaces: a reply
// whose columns line up (a table, an indented list) comes in a fenced code
// block, so it shows as dun wrote it. Other replies go as they are.
func slashText(msg string) string {
	if !aligned(msg) {
		return msg
	}
	fence := "```"
	for strings.Contains(msg, fence) {
		fence += "`"
	}
	return fence + "\n" + strings.TrimRight(msg, "\n") + "\n" + fence + "\n"
}

// aligned reports whether text has two or more lines laid out by spaces:
// a run of two spaces (or a tab) between words, a line indented by two
// or more, or box-drawing characters.
func aligned(text string) bool {
	if strings.Contains(text, "```") {
		return false // already markdown
	}
	n := 0
	for _, line := range strings.Split(text, "\n") {
		if laidOut(line) {
			n++
		}
	}
	return n >= 2
}

func laidOut(line string) bool {
	body := strings.TrimLeft(line, " \t")
	if body == "" {
		return false
	}
	if len(line)-len(body) >= 2 || strings.ContainsRune(line, '\t') {
		return true
	}
	if strings.ContainsFunc(body, func(r rune) bool { return r >= 0x2500 && r <= 0x257f }) {
		return true
	}
	body = strings.TrimRightFunc(body, unicode.IsSpace)
	return strings.Contains(body, "  ")
}
