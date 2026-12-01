package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/numfmt"
)

// The poly-lsp side of the root guard (rootguard.go): a too-big root starts
// poly-lsp on an empty placeholder, and a node_* call that names a path in
// one repository moves it onto that repository.

// codeGuard is one poly-lsp server under the root guard. Owned by the
// harness that runs the server (restartOwner).
type codeGuard struct {
	// mu serializes the server's calls: a call that moves the server to
	// another repository must not stop it under another call.
	mu   sync.Mutex
	ws   string   // the root the spec names (--root), absolute
	scan RootScan // what the guard found there
	// scope is the repository the server runs on, relative to ws; "" is the
	// placeholder. Guarded by the harness's srvMu.
	scope string
	said  bool // the start line was said
	pats  []repoPattern
}

// repoPattern finds a path inside one repository in a tool argument.
type repoPattern struct {
	repo string
	re   *regexp.Regexp // group 1: what precedes the path; the match ends after "<repo>/"
}

// placeholderRoot is the empty directory a guarded poly-lsp starts on.
func placeholderRoot() (string, error) {
	d := filepath.Join(DunHome(), "poly-lsp-empty-root")
	return d, os.MkdirAll(d, 0o700)
}

// rootArg is the index of --root's value in args, -1 when there is none
// ("--root=x" is split in place).
func rootArg(args []string) int {
	for i, a := range args {
		if a == "--root" && i+1 < len(args) {
			return i + 1
		}
	}
	return -1
}

// guardCodeRoot applies the root guard to a poly-lsp start: args with --root
// on the guard's repository or the placeholder, and the excludes that apply
// there. A root that is not too big, a spec with no --root, and a project
// whose person set index-anyway are not guarded.
func (h *Harness) guardCodeRoot(s mcpserver.Server, args, excludes []string) ([]string, []string) {
	i := rootArg(args)
	if i < 0 {
		return args, excludes
	}
	ws := args[i]
	if !filepath.IsAbs(ws) {
		ws = filepath.Join(h.cfg.Workspace, ws)
	}
	ws = filepath.Clean(ws)
	scan := RootScan{}
	if !s.IndexAnyway {
		scan = scanRootCached(ws)
	}
	h.srvMu.Lock()
	g := h.codeGuards[s.ID]
	if s.IndexAnyway || !scan.TooBig() {
		delete(h.codeGuards, s.ID)
		h.srvMu.Unlock()
		return args, excludes
	}
	if g == nil || g.ws != ws {
		g = &codeGuard{ws: ws, scan: scan, pats: repoPatterns(ws, scan.Repos)}
		if h.codeGuards == nil {
			h.codeGuards = map[string]*codeGuard{}
		}
		h.codeGuards[s.ID] = g
	}
	scope, said := g.scope, g.said
	g.said = true
	h.srvMu.Unlock()
	args = slices.Clone(args)
	if scope == "" {
		p, err := placeholderRoot()
		if err != nil {
			p = os.TempDir()
		}
		args[i] = p
		if !said {
			h.noteServer(s.ID, "%s holds %s: not indexed whole (dun's root guard); poly-lsp starts on a repository when a node_* call names a path in it",
				h.tildePath(ws), scanSummary(scan))
		}
		return args, nil
	}
	args[i] = filepath.Join(ws, filepath.FromSlash(scope))
	var ex []string
	for _, e := range excludes {
		if rest, ok := strings.CutPrefix(cleanExclude(e), scope+"/"); ok {
			ex = append(ex, rest)
		}
	}
	h.noteServer(s.ID, "running on %s/ (dun's root guard)", scope)
	return args, ex
}

// scanSummary is "12 git repos (over 50,000 files)".
func scanSummary(r RootScan) string {
	files := numfmt.Grouped(r.Files) + " files"
	if r.Over {
		files = "over " + numfmt.Grouped(guardMaxFiles) + " files"
		if r.TimedOut {
			files = "more files than dun could count in " + guardScanTimeout.String()
		}
	}
	switch n := len(r.Repos); {
	case r.InRepo:
		return "1 repo (" + files + ")"
	case n == 1:
		return "1 git repo (" + files + ")"
	default:
		return fmt.Sprintf("%d git repos (%s)", n, files)
	}
}

// repoPatterns are the patterns that find a path inside each repo: "<repo>/"
// or "<ws>/<repo>/" at the start of a path (after a quote, =, #, space, or
// the start of the string).
func repoPatterns(ws string, repos []string) []repoPattern {
	out := make([]repoPattern, 0, len(repos))
	for _, r := range repos {
		re := regexp.MustCompile(`(^|[^\w.\-/])(?:` + regexp.QuoteMeta(filepath.ToSlash(ws)) + `/)?` + regexp.QuoteMeta(r) + `(?:/|$)`)
		out = append(out, repoPattern{repo: r, re: re})
	}
	return out
}

// guardRepoLines is how many repositories a refusal names.
const guardRepoLines = 8
