package outline

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
)

// Rule is how an outline is rendered. Every field is optional: a rule
// layered over another changes only what it sets.
type Rule struct {
	// MaxChildren: a node with more direct children than this shows
	// ShowChildren of them and a summary line for the rest.
	MaxChildren  *int `json:"maxChildren,omitempty"`
	ShowChildren *int `json:"showChildren,omitempty"`
	// CollapseSingle: a node with exactly one child is one line, its
	// descendants' ids joined (a/b/c), up to CollapseMax links.
	CollapseSingle *bool `json:"collapseSingle,omitempty"`
	CollapseMax    *int  `json:"collapseMax,omitempty"`
	MaxDepth       *int  `json:"maxDepth,omitempty"` // levels shown; deeper ones are counted (+N)
	MaxLines       *int  `json:"maxLines,omitempty"` // the outline's line budget; past it, fewer levels
	// Include keeps only nodes of these kinds (and what is under them);
	// Exclude drops nodes of these kinds. Replaced, not merged, by a later layer.
	Include []string `json:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

// GlobRule is a Rule for the paths a glob matches (slash paths relative to
// the workspace; a glob without a / matches the base name). Format, when
// set, parses the matching files as that format.
type GlobRule struct {
	Glob   string `json:"glob"`
	Format string `json:"format,omitempty"`
	Rule
}

// Rules is one layer: the built-in defaults, $DUN_HOME's file, or the
// workspace's. Within a layer: default, then the file's format, then each
// matching glob in order; a later layer applies over all of an earlier one.
type Rules struct {
	Default Rule            `json:"default"`
	Formats map[string]Rule `json:"formats,omitempty"`
	Globs   []GlobRule      `json:"globs,omitempty"`
	// SkipDirs: directories a directory read shows as one line, not
	// entered (docs/outline.md "Skipped directories").
	SkipDirs *SkipRule `json:"skipDirs,omitempty"`
}

// Settings are the resolved values Render uses.
type Settings struct {
	MaxChildren, ShowChildren int
	CollapseSingle            bool
	CollapseMax               int
	MaxDepth, MaxLines        int
	Include, Exclude          []string
	SkipDirs                  []string // names or base-name globs
}

func ip(n int) *int   { return &n }
func bp(b bool) *bool { return &b }

// Builtin are the pretuned defaults (docs/outline.md "Defaults").
var Builtin = Rules{
	SkipDirs: &SkipRule{Add: skipBuiltin},
	Default: Rule{MaxChildren: ip(30), ShowChildren: ip(20), CollapseSingle: bp(true), CollapseMax: ip(4),
		MaxDepth: ip(4), MaxLines: ip(200)},
	Formats: map[string]Rule{
		// Code: the top level is the point; a class's or a type's members are
		// the second level. A single child is meaningful (one method), so no
		// collapse: the parent's own range would be lost.
		"go":     {MaxDepth: ip(2), CollapseSingle: bp(false)},
		"python": {MaxDepth: ip(3), CollapseSingle: bp(false)},
		"js":     {MaxDepth: ip(2), CollapseSingle: bp(false)},
		// Documents: headings nest up to six levels.
		"markdown": {MaxDepth: ip(6)},
		// Data: arrays of records are long and alike; a few show the shape.
		"json": {ShowChildren: ip(8), MaxDepth: ip(4)},
		"yaml": {ShowChildren: ip(8), MaxDepth: ip(4)},
		"toml": {MaxDepth: ip(3)},
		// Markup: deep, and chains of one child (html/body/div) are common.
		"html":     {ShowChildren: ip(10), MaxDepth: ip(6), CollapseMax: ip(6)},
		"xml":      {ShowChildren: ip(10), MaxDepth: ip(5), CollapseMax: ip(6)},
		"notebook": {MaxDepth: ip(1)},
		"text":     {MaxDepth: ip(1)},
		"dir":      {MaxDepth: ip(3), CollapseMax: ip(6)},
	},
}

// over applies r's set fields onto s.
func (s *Settings) over(r Rule) {
	set := func(dst *int, src *int) {
		if src != nil {
			*dst = *src
		}
	}
	set(&s.MaxChildren, r.MaxChildren)
	set(&s.ShowChildren, r.ShowChildren)
	set(&s.CollapseMax, r.CollapseMax)
	set(&s.MaxDepth, r.MaxDepth)
	set(&s.MaxLines, r.MaxLines)
	if r.CollapseSingle != nil {
		s.CollapseSingle = *r.CollapseSingle
	}
	if r.Include != nil {
		s.Include = r.Include
	}
	if r.Exclude != nil {
		s.Exclude = r.Exclude
	}
}

// FormatFor is the format the layers' globs name for rel, the last match
// of the highest layer winning; "" when none does.
func FormatFor(layers []*Rules, rel string) string {
	f := ""
	for _, l := range layers {
		if l == nil {
			continue
		}
		for _, g := range l.Globs {
			if g.Format != "" && globMatch(g.Glob, rel) {
				f = g.Format
			}
		}
	}
	return f
}

// Resolve is the settings for rel (a slash path) in format, layers lowest
// first (Builtin, home, workspace); a nil layer is skipped.
func Resolve(layers []*Rules, rel, format string) Settings {
	var s Settings
	for _, l := range layers {
		if l == nil {
			continue
		}
		s.over(l.Default)
		if r, ok := l.Formats[format]; ok {
			s.over(r)
		}
		for _, g := range l.Globs {
			if globMatch(g.Glob, rel) {
				s.over(g.Rule)
			}
		}
	}
	s.SkipDirs = skipList(layers)
	s.ShowChildren = max(1, min(s.ShowChildren, s.MaxChildren))
	s.MaxDepth, s.MaxLines, s.CollapseMax = max(1, s.MaxDepth), max(10, s.MaxLines), max(1, s.CollapseMax)
	return s
}

// Load reads a rules file. A missing file is nil, nil; a file that is not
// valid is an error that says where and what.
func Load(file string) (*Rules, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Rules
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) {
			return nil, fmt.Errorf("%s: line %d: %v", file, newLines(b).lineOf(int(se.Offset)), err)
		}
		return nil, fmt.Errorf("%s: %v", file, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: text after the rules object", file)
	}
	for i, g := range r.Globs {
		if strings.TrimSpace(g.Glob) == "" {
			return nil, fmt.Errorf("%s: globs[%d] has no glob", file, i)
		}
		if g.Format != "" && !knownFormat[g.Format] {
			return nil, fmt.Errorf("%s: globs[%d]: format %q is not one of %s", file, i, g.Format, formatNames())
		}
	}
	for f := range r.Formats {
		if !knownFormat[f] {
			return nil, fmt.Errorf("%s: formats: %q is not one of %s", file, f, formatNames())
		}
	}
	return &r, nil
}

var knownFormat = map[string]bool{"markdown": true, "go": true, "python": true, "js": true, "json": true,
	"notebook": true, "yaml": true, "toml": true, "html": true, "xml": true, "csv": true, "tsv": true, "text": true, "dir": true}

func formatNames() string {
	return "markdown, go, python, js, json, notebook, yaml, toml, html, xml, csv, tsv, text, dir"
}

// globMatch matches gitignore-style: * within a segment, ** across, ? one
// character; a glob without a / matches the base name.
func globMatch(glob, rel string) bool {
	glob = strings.TrimPrefix(glob, "./")
	if !strings.Contains(glob, "/") {
		rel = path.Base(rel)
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		c := glob[i]
		switch {
		case c == '*' && i+1 < len(glob) && glob[i+1] == '*':
			i++
			if i+1 < len(glob) && glob[i+1] == '/' {
				i++
				b.WriteString("(?:.*/)?")
			} else {
				b.WriteString(".*")
			}
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(rel)
}
