package harness

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iodesystems/dun/internal/outline"
)

// Outline with grep: the grep filters the outline. A directory's tree is
// the files with matches, each with its count; a file's outline is the
// parts holding matches, with the matching lines under them. The match is
// file_read grep's (agentkit files/grep.go, not exported, so repeated): a
// regexp (RE2), searched literally and said so when it does not compile;
// ignore_case; glob as rg -g (no slash: the file's name at any depth, a
// slash: the path below the directory).

// grepMatchMax is the largest file a directory outline searches.
const grepMatchMax = 4 << 20

type outlineGrep struct {
	re      *regexp.Regexp
	glob    *regexp.Regexp
	ctx     int
	pattern string
	note    string // "" or the literal-search remark
}

// newOutlineGrep is the matcher for a's grep, or nil when a has none.
func newOutlineGrep(a outlineArgs) (*outlineGrep, error) {
	pat := a.Grep
	if pat == "" {
		pat = a.Pattern
	}
	if pat == "" {
		return nil, nil
	}
	g := &outlineGrep{pattern: pat, ctx: min(max(intArg(a.Context), 0), 10)}
	expr := pat
	if _, err := regexp.Compile(expr); err != nil {
		expr, g.note = regexp.QuoteMeta(pat), " (not a valid regexp, searched literally)"
	}
	if truthy(a.IgnoreCase) {
		expr = "(?i)" + expr
	}
	g.re = regexp.MustCompile(expr)
	if gl := strings.TrimSpace(a.Glob); gl != "" {
		e := "^(?:.*/)?" + globRegex(gl) + "$"
		if strings.Contains(strings.TrimSuffix(gl, "/"), "/") {
			e = "^" + globRegex(strings.TrimPrefix(gl, "/")) + "$"
		}
		re, err := regexp.Compile(e)
		if err != nil {
			return nil, fmt.Errorf("glob %q is malformed: %v", gl, err)
		}
		g.glob = re
	}
	return g, nil
}

// lines are the numbers of src's matching lines.
func (g *outlineGrep) lines(src []byte) []int {
	var out []int
	n := 0
	for len(src) > 0 {
		var ln []byte
		ln, src, _ = bytes.Cut(src, []byte("\n"))
		n++
		if g.re.Match(ln) {
			out = append(out, n)
		}
	}
	return out
}

func (g *outlineGrep) what() string { return fmt.Sprintf("grep %q%s", g.pattern, g.note) }

// dir is the tree of the entries of abs that hold a match.
func (g *outlineGrep) dir(name, abs string, entries []outline.Entry, set outline.Settings) string {
	var keep []outline.Entry
	counts := map[string]int{}
	total := 0
	for _, e := range entries {
		if e.Skipped != "" || e.Size > grepMatchMax || (g.glob != nil && !g.glob.MatchString(e.Rel)) {
			continue
		}
		src, err := os.ReadFile(filepath.Join(abs, filepath.FromSlash(e.Rel)))
		if err != nil || outline.Binary(src) {
			continue
		}
		if n := len(g.lines(src)); n > 0 {
			keep = append(keep, e)
			counts[strings.Trim(e.Rel, "/")] = n
			total += n
		}
	}
	scope := g.what()
	if g.glob != nil {
		scope += " in files matching the glob"
	}
	if len(keep) == 0 {
		return fmt.Sprintf("%s: no matches for %s", name, scope)
	}
	t := outline.Dir(name, keep)
	for rel, n := range counts {
		id := rel
		if b := strings.TrimSuffix(path.Clean(filepath.ToSlash(name)), "/"); b != "." && b != "" {
			id = b + "/" + rel
		}
		t.SetNote(id, fmt.Sprintf("(%d)", n))
	}
	t = t.WithNote(fmt.Sprintf("%s: %d matches in %d files", scope, total, len(keep)))
	return outline.Render(t, set)
}

// file is view cut to the parts of src that hold a match. from, to bound
// the lines searched (to 0: the end).
func (g *outlineGrep) file(view *outline.Tree, set outline.Settings, src []byte, from, to int) string {
	hits := g.lines(src)
	var in []int
	for _, h := range hits {
		if h >= from && (to <= 0 || h <= to) {
			in = append(in, h)
		}
	}
	if len(in) == 0 {
		return fmt.Sprintf("%s: no matches for %s", view.Path, g.what())
	}
	all := strings.Split(string(src), "\n")
	text := func(l int) (string, bool) {
		if l < 1 || l > len(all) {
			return "", false
		}
		return strings.TrimRight(all[l-1], "\r"), true
	}
	return outline.RenderGrep(view.WithNote(fmt.Sprintf("%s: %d matches", g.what(), len(in))), set, in, text, g.ctx)
}
