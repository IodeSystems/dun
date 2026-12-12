package dund

import (
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/mcpserver"
	"github.com/iodesystems/dun/internal/ragd"
)

// workspaceOf is a directory of one of s's sessions in the project slug, ""
// when there is none.
func (s *Service) workspaceOf(slug string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ses := range s.sessions {
		if ses.workspace != "" && projectSlug(ses.workspace) == slug {
			return ses.workspace
		}
	}
	return ""
}

// sourceGateTTL is how long a project's switches are kept before the config
// files are read again.
const sourceGateTTL = 3 * time.Second

// SourceGate is ragd's source switch (docs/rag.md, "Sources"): an index is
// off when the rag config of the project's directory says its source is. The
// directory is the one an Index call named, else a session's workspace;
// with neither, the project's own file cannot be read and the user file
// decides alone.
func SourceGate(svc *Service, h *ragd.Host) func(project, index string) bool {
	return sourceGate(svc, h, time.Now)
}

// sourceGate is SourceGate on the clock now: a test moves it past
// sourceGateTTL instead of sleeping through it (two sleeps were 6 s, the
// package's slowest test).
func sourceGate(svc *Service, h *ragd.Host, now func() time.Time) func(project, index string) bool {
	type entry struct {
		off map[string]bool
		at  time.Time
	}
	var mu sync.Mutex
	cache := map[string]entry{}
	return func(project, index string) bool {
		src := mcpserver.SourceOfIndex(index)
		if src == "" {
			return false
		}
		root := h.RootOf(project)
		if root == "" && svc != nil {
			root = svc.workspaceOf(project)
		}
		mu.Lock()
		defer mu.Unlock()
		e, ok := cache[project]
		if !ok || now().Sub(e.at) > sourceGateTTL {
			e = entry{off: map[string]bool{}, at: now()}
			for _, n := range mcpserver.RagSources {
				e.off[n] = !mcpserver.SourceOn(root, n)
			}
			cache[project] = e
		}
		return e.off[src]
	}
}
