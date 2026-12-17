package structdoc

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/iodesystems/poly-lsp-mcp/segment"
)

// Markdown: the heading sections are poly-lsp-mcp's segment.Sections (its
// tree-sitter walk, so a "#" in a code block is not a heading), nested by
// their ranges; a section covers its heading, its body and its subsections.
// Fenced code blocks are nodes of the section that holds them, and YAML
// front matter (a "---" first line, to the next "---" or "...") is a node
// of the document whose keys are YAML nodes.

func parseMarkdown(src []byte, li lineIndex) (*Node, []Problem, error) {
	root := &Node{Kind: "document", Start: 0, End: len(src), style: Markdown, open: -1}
	body := src
	var fm *Node
	if end, ok := frontMatter(src); ok {
		inner := src[lineEnd(src, 0):lineStart(src, end-1)]
		innerStart := lineEnd(src, 0)
		fm = &Node{Kind: "front-matter", Name: ":front-matter", Start: 0, End: end, Index: -1, style: YAML, open: -1}
		y, err := parseYAML(inner, newLineIndex(inner))
		if err != nil {
			pe, _ := err.(*ParseError)
			if pe != nil {
				pe.Format = "YAML front matter"
				if pe.Line > 0 {
					pe.Line++
				}
				return nil, nil, pe
			}
			return nil, nil, err
		}
		fm.Kind = "front-matter"
		fm.Summary = "front matter, " + y.Summary
		for _, c := range y.Children {
			shift(c, innerStart)
			fm.add(c)
		}
		// Its own keys are put beside like a YAML root's.
		root.add(fm)
		// The segment walk sees blank lines there: "---" would be a rule
		// and "title: x\n---" a setext heading.
		body = append([]byte(nil), src...)
		for i := 0; i < end; i++ {
			if body[i] != '\n' {
				body[i] = ' '
			}
		}
	}
	spans, err := segment.Sections(body)
	if err != nil {
		return nil, nil, fmt.Errorf("markdown: %w", err)
	}
	stack := []*Node{root}
	for _, sp := range spans {
		start := li.start(sp.StartLine, len(src))
		end := li.start(sp.EndLine, len(src))
		if sp.EndLine-1 >= len(li) {
			end = len(src)
		}
		text, level := headingLine(src, li, sp.StartLine)
		if level == 0 {
			continue
		}
		n := &Node{Kind: "section", Name: normName(text), Level: level, Start: start, End: end, Index: -1, style: Markdown, open: -1,
			Summary: strings.Repeat("#", level) + " " + oneLine(text, 80)}
		for len(stack) > 1 && stack[len(stack)-1].End <= start {
			stack = stack[:len(stack)-1]
		}
		stack[len(stack)-1].add(n)
		stack = append(stack, n)
	}
	probs := fences(src, li, fmEnd(fm), root)
	numberDups(root)
	return root, probs, nil
}

func fmEnd(fm *Node) int {
	if fm == nil {
		return 0
	}
	return fm.End
}

// shift moves n's ranges by off bytes (lines are filled in by finish).
func shift(n *Node, off int) {
	if n.NoRange == "" {
		n.Start += off
		n.End += off
	} else {
		n.Line = 0
	}
	if n.open >= 0 {
		n.open += off
		n.close += off
	}
	if n.body > 0 {
		n.body += off
	}
	for _, c := range n.Children {
		shift(c, off)
	}
}

// frontMatter is the end of src's front matter (after its closing line).
func frontMatter(src []byte) (int, bool) {
	first := src[:lineEnd(src, 0)]
	if strings.TrimRight(string(first), "\r\n") != "---" {
		return 0, false
	}
	for off := len(first); off < len(src); {
		e := lineEnd(src, off)
		l := strings.TrimRight(string(src[off:e]), "\r\n \t")
		if l == "---" || l == "..." {
			return e, true
		}
		off = e
	}
	return 0, false
}

// headingLine is the heading text on line l and its level (0: not a heading).
func headingLine(src []byte, li lineIndex, l int) (string, int) {
	s := li.start(l, len(src))
	line := strings.TrimRight(string(src[s:lineEnd(src, s)]), "\r\n")
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) <= 3 && strings.HasPrefix(t, "#") {
		lv := len(t) - len(strings.TrimLeft(t, "#"))
		if lv <= 6 {
			rest := strings.TrimSpace(t[lv:])
			// A closing run of #s is not the heading's.
			if trimmed := strings.TrimRight(rest, "#"); trimmed == "" || strings.HasSuffix(trimmed, " ") {
				rest = strings.TrimSpace(trimmed)
			}
			return rest, lv
		}
	}
	// A setext heading: its text, then a line of = or -.
	ns := lineEnd(src, s)
	if ns < len(src) {
		u := strings.TrimSpace(string(src[ns:lineEnd(src, ns)]))
		if u != "" && strings.Trim(u, "=") == "" {
			return strings.TrimSpace(line), 1
		}
		if u != "" && strings.Trim(u, "-") == "" {
			return strings.TrimSpace(line), 2
		}
	}
	return "", 0
}

// fences finds the fenced code blocks and puts each in the innermost
// section holding it. A fence never closed is a problem: it runs to the end.
func fences(src []byte, li lineIndex, from int, root *Node) []Problem {
	var probs []Problem
	var open *Node
	var ch byte
	var width int
	for off := from; off < len(src); {
		e := lineEnd(src, off)
		line := strings.TrimRight(string(src[off:e]), "\r\n")
		t := strings.TrimLeft(line, " ")
		ind := len(line) - len(t)
		if open == nil {
			if ind <= 3 && (strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~")) {
				c := t[0]
				w := len(t) - len(strings.TrimLeft(t, string(c)))
				info := strings.TrimSpace(t[w:])
				if c == '`' && strings.Contains(info, "`") {
					off = e
					continue
				}
				open, ch, width = &Node{Kind: "code", Start: off, Index: -1, style: Markdown, open: -1}, c, w
				lang, _, _ := strings.Cut(info, " ")
				open.Name = lang
			}
		} else if ind <= 3 && strings.Trim(strings.TrimSpace(t), string(ch)) == "" && len(strings.TrimSpace(t)) >= width {
			open.End = e
			place(root, open, src, li)
			open = nil
		}
		off = e
	}
	if open != nil {
		open.End = len(src)
		place(root, open, src, li)
		probs = append(probs, Problem{Line: li.line(open.Start), Msg: "this code fence is never closed: it runs to the end of the file"})
	}
	return probs
}

func place(root, code *Node, src []byte, li lineIndex) {
	lines := bytes.Count(src[code.Start:code.End], []byte("\n"))
	code.Summary = fmt.Sprintf("```%s, %s", code.Name, count(lines, "line"))
	if code.Name == "" {
		code.Summary = "```, " + count(lines, "line")
	}
	code.Name = ""
	p := root
	for {
		var in *Node
		for _, c := range p.Children {
			if c.Kind == "section" && c.Start <= code.Start && code.Start < c.End {
				in = c
			}
		}
		if in == nil {
			break
		}
		p = in
	}
	p.add(code)
	sort.SliceStable(p.Children, func(i, j int) bool { return p.Children[i].Start < p.Children[j].Start })
}

// numberDups numbers same-named sibling sections, as segment does.
func numberDups(n *Node) {
	seen := map[string]int{}
	for _, c := range n.Children {
		if c.Kind == "section" {
			seen[c.Name]++
		}
	}
	k := map[string]int{}
	for _, c := range n.Children {
		if c.Kind == "section" {
			if seen[c.Name] > 1 {
				k[c.Name]++
				c.dup = k[c.Name]
			}
		}
		numberDups(c)
	}
}
