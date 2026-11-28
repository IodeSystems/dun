package outline

import (
	"regexp"
	"strings"
)

var (
	mdHeading = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.*?)(?:\s+#+)?\s*$`)
	mdStep    = regexp.MustCompile(`^(\S+)\s+\[.\]`) // a lean plan step: "3 [x] title" is step 3
	mdFence   = regexp.MustCompile("^ {0,3}(```|~~~)")
)

// parseMarkdown: a node per ATX heading, from it to the next heading of its
// level or above (trailing blank lines left out). The segment is the
// heading as written, "## Install"; a lean plan step's is "## 3", so its
// id does not change with its box or its title. Fenced code is skipped.
func parseMarkdown(t *Tree, ls *lines) {
	type open struct {
		n     *Node
		level int
	}
	var stack []open
	closeTo := func(level, end int) {
		for len(stack) > 0 && stack[len(stack)-1].level >= level {
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			o.n.End = trimBlank(ls, o.n.Start, end)
		}
	}
	fence := ""
	for i := 1; i <= ls.n(); i++ {
		l := ls.text(i)
		if m := mdFence.FindStringSubmatch(l); m != nil {
			switch {
			case fence == "":
				fence = m[1]
			case fence == m[1]:
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		m := mdHeading.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		level := len(m[1])
		closeTo(level, i-1)
		text := strings.TrimSpace(m[2])
		if s := mdStep.FindStringSubmatch(text); s != nil {
			text = s[1]
		}
		n := &Node{Kind: "h" + string(rune('0'+level)), Seg: m[1] + " " + text, Start: i, quiet: true}
		parent := t.Root
		if len(stack) > 0 {
			parent = stack[len(stack)-1].n
		}
		parent.Children = append(parent.Children, n)
		stack = append(stack, open{n, level})
	}
	closeTo(0, ls.n())
}

// trimBlank is end moved up past blank lines, not above start.
func trimBlank(ls *lines, start, end int) int {
	for end > start && ls.blank(end) {
		end--
	}
	return end
}
