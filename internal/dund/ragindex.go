package dund

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/internal/ragd"
	"github.com/iodesystems/dun/proto"
)

// ragIndex walks q.Root with the workspace ingest rules (harness.IndexFiles,
// which ragd cannot import) and hands the files to the code and docs
// indexes. An empty project is the root's slug. The root is walked as
// fsutil.Canon spells it, so every path under it is spelled one way. A
// linked worktree whose main checkout the project has not indexed gets the
// main checkout indexed first: the worktree's branch is over that index.
func ragIndex(h *ragd.Host, q proto.RagIndex) (*proto.RagIndexed, error) {
	if !filepath.IsAbs(q.Root) {
		return nil, fmt.Errorf("rag: %q is not an absolute path", q.Root)
	}
	if fi, err := os.Stat(q.Root); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("rag: %s is not a directory", q.Root)
	}
	q.Root = fsutil.Canon(q.Root)
	if q.Project == "" {
		q.Project = harness.ProjectSlug(q.Root)
	}
	if main, ok := h.Worktree(q.Root); ok && !h.Indexed(q.Project) {
		files, _ := harness.IndexFiles(main)
		if _, err := h.Index(proto.RagIndex{Project: q.Project, Root: main}, files); err != nil {
			return nil, fmt.Errorf("rag: index the main checkout %s first: %w", main, err)
		}
	}
	files, summary := harness.IndexFiles(q.Root)
	if len(q.Paths) > 0 {
		files = intersectPaths(files, q.Paths)
		if len(files) == 0 {
			return &proto.RagIndexed{Project: q.Project, Summary: summary}, nil
		}
		q.Paths = files
	}
	out, err := h.Index(q, files)
	if err != nil {
		return nil, err
	}
	out.Summary = summary
	return out, nil
}

// intersectPaths is the files of the walk that paths name, in paths' order
// (the caller's priority). paths are spelled as given or as fsutil.Canon.
func intersectPaths(files, paths []string) []string {
	have := make(map[string]bool, len(files))
	for _, f := range files {
		have[f] = true
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			continue
		}
		p = filepath.Clean(p)
		c := fsutil.Canon(p)
		for _, x := range []string{p, c} {
			if have[x] && !seen[x] {
				seen[x] = true
				out = append(out, x)
				break
			}
		}
	}
	return out
}
