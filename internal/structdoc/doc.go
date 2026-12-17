// Package structdoc reads and edits structured documents by address:
// Markdown, JSON, YAML and TOML (docs/structure-mcp.md). A file parses to
// a tree of nodes with byte and line ranges; an address names one,
// "<file>#<path>" (plan.md#Steps.'4 Draft the reply', a.json#items[2].name),
// in poly-lsp-mcp's shape. An edit splices the node's bytes, so everything
// outside it is kept byte for byte; the result is parsed again, and an edit
// that breaks the format, or that a registered Validator refuses, leaves the
// file as it was. A write is atomic and refused when the file changed since
// the caller's base (its hash).
//
// It is file-scoped: no daemon, no index; each call reads the file. The MCP
// surface (doc_outline, doc_read, doc_edit) is Tools and Docs.Call; `dun
// mcp structure` serves it on stdio.
package structdoc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// The formats.
const (
	Markdown = "markdown"
	JSON     = "json"
	YAML     = "yaml"
	TOML     = "toml"
)

// FormatOf is path's format by its extension, "" for none of the four.
func FormatOf(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return Markdown
	case ".json":
		return JSON
	case ".yaml", ".yml":
		return YAML
	case ".toml":
		return TOML
	}
	return ""
}

// Node is one addressable part of a document.
type Node struct {
	// Name is a key or a heading (normalized: dots are spaces, runs of
	// space one); "" for the root and an array element.
	Name string
	// Index is an array element's index (0-based), -1 for anything else.
	Index int
	// Kind is section, code, front-matter, document (Markdown); object,
	// array, string, number, bool, null, alias (JSON, YAML); table, array,
	// string, integer, float, bool, datetime, inline-table (TOML).
	Kind string
	// Level is a Markdown section's heading level.
	Level int
	// Start and End are the node's bytes, [Start, End). A member's are its
	// key and value; a line-based node's (a section, a YAML or TOML entry)
	// are whole lines.
	Start, End int
	// Line and EndLine are its first and last line, 1-based.
	Line, EndLine int
	// Summary is one line: the heading, a scalar's value or a child count.
	Summary string
	// NoRange says why the node has no text of its own (a TOML table spread
	// over the file, a value inside a flow or inline one): it is listed but
	// not read or edited by itself. "" for a node with a range.
	NoRange  string
	Children []*Node
	Parent   *Node

	style  string // the edit rules: markdown, json, yaml or toml
	indent string // a line-based node's indentation, for text put beside it
	inline bool   // it starts mid-line (a YAML key after "- ")
	block  bool   // a YAML block scalar
	open   int    // a JSON container's '[' or '{', -1 for none
	close  int    // its ']' or '}'
	body   int    // a TOML table's own keys end here (its subtables are elsewhere)
	dup    int    // 1-based among same-named Markdown siblings, when several share the name
}

func (n *Node) add(c *Node) {
	c.Parent = n
	n.Children = append(n.Children, c)
}

// md is whether the node takes Markdown's name rules (a section or the
// document).
func (n *Node) md() bool { return n.Kind == "section" || n.Kind == "document" }

// Problem is one thing wrong with a document or an edit: its line (1-based,
// 0 for none) and what.
type Problem struct {
	Line int
	Msg  string
}

func (p Problem) String() string {
	if p.Line > 0 {
		return fmt.Sprintf("line %d: %s", p.Line, p.Msg)
	}
	return p.Msg
}

// ParseError is a document that does not parse: where and why.
type ParseError struct {
	Format string
	Problem
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("not valid %s: %s", e.Format, e.Problem)
}

// Doc is a parsed document.
type Doc struct {
	Path   string
	Format string
	Src    []byte
	Root   *Node
	// Hash is the content's hash: the base an edit is checked against.
	Hash string
	// Problems are what a Markdown file has wrong that does not stop its
	// parse (a code fence never closed). An edit may not add one.
	Problems []Problem

	lines lineIndex
}

// Hash is src's base: the first 16 hex digits of its SHA-256.
func Hash(src []byte) string {
	h := sha256.Sum256(src)
	return hex.EncodeToString(h[:8])
}

// Parse parses src as path's format (FormatOf).
func Parse(path string, src []byte) (*Doc, error) {
	f := FormatOf(path)
	if f == "" {
		return nil, fmt.Errorf("%s is not a structured document: Markdown (.md), JSON (.json), YAML (.yaml, .yml) or TOML (.toml)", path)
	}
	return ParseAs(f, path, src)
}

// ParseAs parses src as format.
func ParseAs(format, path string, src []byte) (*Doc, error) {
	d := &Doc{Path: path, Format: format, Src: src, Hash: Hash(src), lines: newLineIndex(src)}
	var err error
	switch format {
	case Markdown:
		d.Root, d.Problems, err = parseMarkdown(src, d.lines)
	case JSON:
		d.Root, err = parseJSON(src, d.lines)
	case YAML:
		d.Root, err = parseYAML(src, d.lines)
	case TOML:
		d.Root, err = parseTOML(src, d.lines)
	default:
		return nil, fmt.Errorf("no format %q", format)
	}
	if err != nil {
		return nil, err
	}
	d.Root.Index = -1
	if d.Root.Start == 0 && d.Root.End == 0 {
		d.Root.End = len(src)
	}
	finish(d.Root, d.lines)
	return d, nil
}

// finish fills in lines and indexes.
func finish(n *Node, li lineIndex) {
	if n.NoRange == "" {
		n.Line = li.line(n.Start)
		n.EndLine = li.line(max(n.Start, n.End-1))
	}
	for _, c := range n.Children {
		if c.NoRange != "" && c.Line == 0 {
			c.Line, c.EndLine = n.Line, n.EndLine
		}
		finish(c, li)
	}
	// A node spread over the file spans its parts.
	if n.NoRange != "" && n.Parent != nil && len(n.Children) > 0 && n.Children[0].NoRange == "" {
		n.Line, n.EndLine = n.Children[0].Line, n.Children[0].EndLine
		for _, c := range n.Children {
			n.Line, n.EndLine = min(n.Line, c.Line), max(n.EndLine, c.EndLine)
		}
	}
}

// lineIndex is each line's first byte.
type lineIndex []int

func newLineIndex(src []byte) lineIndex {
	li := lineIndex{0}
	for i, b := range src {
		if b == '\n' && i+1 < len(src) {
			li = append(li, i+1)
		}
	}
	return li
}

// line is the 1-based line holding byte off.
func (li lineIndex) line(off int) int {
	return sort.Search(len(li), func(i int) bool { return li[i] > off })
}

// start is line l's first byte (l 1-based; past the end: len).
func (li lineIndex) start(l int, n int) int {
	if l-1 < len(li) && l >= 1 {
		return li[l-1]
	}
	return n
}

// lineStart is the first byte of off's line.
func lineStart(src []byte, off int) int {
	for off > 0 && src[off-1] != '\n' {
		off--
	}
	return off
}

// lineEnd is the byte after off's line's newline (or len).
func lineEnd(src []byte, off int) int {
	for off < len(src) && src[off] != '\n' {
		off++
	}
	if off < len(src) {
		off++
	}
	return off
}

// blankBefore: only spaces and tabs are between off's line start and off.
func blankBefore(src []byte, off int) bool {
	for i := lineStart(src, off); i < off; i++ {
		if src[i] != ' ' && src[i] != '\t' {
			return false
		}
	}
	return true
}

// oneLine is s on one line, at most max bytes.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		cut := max
		for cut > 0 && s[cut]&0xC0 == 0x80 {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// count is "n word(s)".
func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
