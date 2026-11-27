// Package outline turns a file into a tree of named parts (a Go func, a
// Markdown section, a JSON key, an HTML element) with stable ids, and
// renders the tree compactly: what lean's read returns for outline:true,
// and what read and write address by node:<id>. docs/outline.md has the
// formats, the ids and the rules file.
//
// It imports nothing of dun's: Parse takes bytes, Render takes settings.
package outline

import (
	"bytes"
	"fmt"
	"path"
	"sort"
	"strings"
)

// Node is one part of a file: its id, its kind, where it is.
type Node struct {
	ID   string // the full id: Find takes it
	Kind string // func, h2, object, div, …
	Seg  string // the id's last segment, as the parser named it

	Start, End int // lines, from 1, inclusive; 0 when the node has none (a directory entry)
	From, To   int // byte range [From, To) in the source

	Size int64  // bytes; for a directory, the bytes under it
	Note string // a short extra: a scalar's value, a cell's first line, "12 files"

	Children []*Node

	quiet   bool // the kind is in Seg already (func X, ## Title): not printed again
	skipped bool // a directory not entered: its line is its note
}

// Tree is a parsed file (or directory).
type Tree struct {
	Path   string // as the caller named it
	Format string // markdown, go, json, …, "text" for the fallback, "dir"
	Lines  int
	Size   int64
	Note   string // the tree's own line: a CSV's header and row count, "no structure found"
	Root   *Node  // the file; its Children are the top level

	data bool // ids are $.a[2].b, not a/b
	sub  bool // Root is a node of the file (Sub), not the file
}

// Parse parses src as the format its path names (or format, when not
// empty: a rules file's glob can name it). An unknown format, or a file the
// format's parser refuses, is outlined by the text fallback; Parse never
// fails on content.
func Parse(name string, src []byte, format string) *Tree {
	if format == "" {
		format = FormatOf(name)
	}
	ls := newLines(src)
	t := &Tree{Path: name, Format: format, Lines: ls.n(), Size: int64(len(src))}
	t.Root = &Node{Kind: "file", Start: 1, End: max(ls.n(), 1), To: len(src), Size: int64(len(src))}
	var err error
	switch format {
	case "markdown":
		parseMarkdown(t, ls)
	case "go":
		err = parseGo(t, ls)
	case "python":
		parsePython(t, ls)
	case "js":
		parseJS(t, ls)
	case "json":
		err = parseJSON(t, ls)
	case "notebook":
		err = parseNotebook(t, ls)
	case "yaml":
		err = parseYAML(t, ls)
	case "toml":
		err = parseTOML(t, ls)
	case "html":
		parseHTML(t, ls)
	case "xml":
		err = parseXML(t, ls)
	case "csv", "tsv":
		err = parseCSV(t, ls, format == "tsv")
	default:
		t.Format = "text"
		parseText(t, ls)
	}
	if err != nil {
		t.Format, t.data = "text", false
		t.Root.Children = nil
		parseText(t, ls)
		t.Note = strings.TrimSpace(format + " did not parse (" + firstLine(err.Error()) + "); outlined as text. " + t.Note)
	}
	if len(t.Root.Children) == 0 && t.Note == "" {
		t.Note = "no structure found"
	}
	t.finish(ls)
	return t
}

// FormatOf is the format a file name implies; "text" when none.
func FormatOf(name string) string {
	base := strings.ToLower(path.Base(strings.ReplaceAll(name, "\\", "/")))
	switch base {
	case "go.mod", "go.sum", "makefile", "dockerfile":
		return "text"
	}
	switch strings.TrimPrefix(path.Ext(base), ".") {
	case "md", "markdown", "mdx", "mkd":
		return "markdown"
	case "go":
		return "go"
	case "py", "pyi", "pyw":
		return "python"
	case "js", "mjs", "cjs", "jsx", "ts", "tsx", "mts", "cts":
		return "js"
	case "json", "jsonc", "geojson", "webmanifest":
		return "json"
	case "ipynb":
		return "notebook"
	case "yaml", "yml":
		return "yaml"
	case "toml":
		return "toml"
	case "html", "htm", "xhtml", "vue", "svelte":
		return "html"
	case "xml", "svg", "xsd", "xsl", "xslt", "plist", "csproj", "fsproj", "vbproj", "props", "targets", "pom", "rss", "atom", "kml", "gpx", "wsdl":
		return "xml"
	case "csv":
		return "csv"
	case "tsv", "tab":
		return "tsv"
	}
	return "text"
}

// finish gives every node its id (unique among its siblings: a repeated
// segment gets ~2, ~3, …), lines from bytes or bytes from lines, and size.
func (t *Tree) finish(ls *lines) {
	if t.data {
		t.Root.ID = "$"
	}
	var walk func(p *Node)
	walk = func(p *Node) {
		seen := map[string]int{}
		for _, c := range p.Children {
			seg := c.Seg
			if n := seen[c.Seg]; n > 0 {
				seg = fmt.Sprintf("%s~%d", c.Seg, n+1)
			}
			seen[c.Seg]++
			c.Seg = seg
			switch {
			case t.data || p.ID == "":
				c.ID = p.ID + seg
			default:
				c.ID = p.ID + "/" + seg
			}
			if c.Start == 0 && c.To > c.From {
				c.Start, c.End = ls.lineOf(c.From), ls.lineOf(c.To-1)
			} else if c.Start > 0 && c.To == 0 {
				c.From, c.To = ls.span(c.Start, c.End)
			}
			if c.Size == 0 {
				c.Size = int64(c.To - c.From)
			}
			walk(c)
		}
	}
	walk(t.Root)
}

// Find is the node id names. Exact first; else a unique node whose id ends
// in id at a segment boundary, or (data formats) id without its $. Not
// found: an error naming the closest ids.
func (t *Tree) Find(id string) (*Node, error) {
	id = strings.TrimSpace(id)
	var all []*Node
	t.walk(func(n *Node, _ int) { all = append(all, n) })
	for _, n := range all {
		if n.ID == id {
			return n, nil
		}
	}
	var hits []*Node
	for _, n := range all {
		if strings.HasSuffix(n.ID, "/"+id) || (t.data && (n.ID == "$."+id || n.ID == "$"+id)) || n.Seg == id {
			hits = append(hits, n)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	if len(hits) > 1 {
		return nil, fmt.Errorf("node %q names %d parts of %s; give the full id: %s", id, len(hits), t.Path, idList(hits, 6))
	}
	if len(all) == 0 {
		return nil, fmt.Errorf("no node %q: %s has no parts to address (%s)", id, t.Path, t.Format)
	}
	return nil, fmt.Errorf("no node %q in %s; closest: %s", id, t.Path, idList(closest(all, id, 5), 5))
}

func idList(ns []*Node, k int) string {
	var ids []string
	for i, n := range ns {
		if i == k {
			ids = append(ids, fmt.Sprintf("… %d more", len(ns)-k))
			break
		}
		ids = append(ids, n.ID)
	}
	return strings.Join(ids, ", ")
}

// closest ranks ids by edit distance to id, a shared last segment first.
func closest(all []*Node, id string, k int) []*Node {
	low := strings.ToLower(id)
	type scored struct {
		n *Node
		d int
	}
	s := make([]scored, len(all))
	for i, n := range all {
		d := min(distance(strings.ToLower(n.ID), low), distance(strings.ToLower(n.Seg), low)+1)
		if strings.Contains(strings.ToLower(n.ID), low) {
			d = 0
		}
		s[i] = scored{n, d}
	}
	sort.SliceStable(s, func(i, j int) bool { return s[i].d < s[j].d })
	var out []*Node
	for i := 0; i < len(s) && i < k; i++ {
		out = append(out, s[i].n)
	}
	return out
}

// distance is the Levenshtein distance of a and b, by byte.
func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			c := 1
			if a[i-1] == b[j-1] {
				c = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+c)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// walk visits every node below the root, depth first, with its depth (1 for
// the top level).
func (t *Tree) walk(fn func(n *Node, depth int)) {
	var rec func(p *Node, d int)
	rec = func(p *Node, d int) {
		for _, c := range p.Children {
			fn(c, d)
			rec(c, d+1)
		}
	}
	rec(t.Root, 1)
}

// Replace returns src with node n's bytes replaced by content. A node that
// ends in a newline keeps one when content does not.
func Replace(src []byte, n *Node, content string) []byte {
	if strings.HasSuffix(string(src[n.From:n.To]), "\n") && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	out := make([]byte, 0, len(src)-(n.To-n.From)+len(content))
	out = append(out, src[:n.From]...)
	out = append(out, content...)
	return append(out, src[n.To:]...)
}

// lines indexes a source by line.
type lines struct {
	src    []byte
	starts []int // starts[i]: the byte offset of line i+1
}

func newLines(src []byte) *lines {
	l := &lines{src: src, starts: []int{0}}
	for i, c := range src {
		if c == '\n' && i+1 < len(src) {
			l.starts = append(l.starts, i+1)
		}
	}
	return l
}

// n is the number of lines: a final newline does not start another.
func (l *lines) n() int {
	if len(l.src) == 0 {
		return 0
	}
	return len(l.starts)
}

// lineOf is the line byte offset off is on.
func (l *lines) lineOf(off int) int {
	return sort.Search(len(l.starts), func(i int) bool { return l.starts[i] > off })
}

// span is the bytes of lines a..b, b's newline included.
func (l *lines) span(a, b int) (int, int) {
	a, b = max(a, 1), min(b, l.n())
	if a > b {
		return 0, 0
	}
	to := len(l.src)
	if b < len(l.starts) {
		to = l.starts[b]
	}
	return l.starts[a-1], to
}

// text is line i without its newline.
func (l *lines) text(i int) string {
	f, t := l.span(i, i)
	return strings.TrimRight(string(l.src[f:t]), "\r\n")
}

// blank reports whether line i is empty or spaces.
func (l *lines) blank(i int) bool { return strings.TrimSpace(l.text(i)) == "" }

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// clip shortens s to n runes, with … when cut, on one line.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// binary reports whether src looks like a binary file: a zero byte early.
func Binary(src []byte) bool {
	return bytes.IndexByte(src[:min(len(src), 8000)], 0) >= 0
}
