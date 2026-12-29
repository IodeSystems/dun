package harness

import (
	"path/filepath"
)

// Isolation modes: /isolate's (cmd/dun isolate.go) and a spawn's
// sandbox. The in-process child's own worktree builder went in 6e; a
// spawned child's tree is its grant's (docs/security.md).
const (
	IsoNone     = "none"
	IsoWorktree = "worktree"
	IsoDocker   = "docker"
	IsoNoDir    = "nodir"
)

// sameDir compares two directories by their real paths.
func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	if r, err := filepath.EvalSymlinks(a); err == nil {
		a = r
	}
	if r, err := filepath.EvalSymlinks(b); err == nil {
		b = r
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
