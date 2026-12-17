package plansvc

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/dunhome"
	"github.com/iodesystems/dun/internal/fsutil"
)

// The session directory (docs/sessions.md "The session directory"; Carl
// 2026-12-17: "Perhaps in ~/.dun/acp/$sessionId and these files are
// allowed to be edited"). Each session's editable files live in
// <root>/<agent>-<session>/: plan.md now (the plan file, $DUN_PLAN), with
// overview.md beside it (read-only, written by the host), and the ask and
// outbox working files later. One fixed path per session, never in a
// repository, the same for dun's sessions ("dun-<id>") and every ACP
// agent's: ACP session ids are unique only per agent, so the agent's name
// is part of it. The gateway lets an agent edit under its own session's
// directory without asking, and only there.

// EnvSessionRoot overrides the sessions' root (tests; a second gateway).
const EnvSessionRoot = "DUN_ACP_DIR"

// The files in a session directory.
const (
	// PlanName is the plan file.
	PlanName = "plan.md"
	// OverviewName is the open plans, their tracked steps and the asks,
	// read-only: the host writes it (tasks.md before tasks went).
	OverviewName = "overview.md"
	// StoreName holds the path of the plan's store (its sidecar), for a
	// tool that checks an edit of plan.md against it (DocValidator).
	StoreName = ".store"
)

// SessionRoot is where the session directories are: $DUN_ACP_DIR, else
// dun's home's acp/ (~/.dun/acp).
func SessionRoot() string {
	if r := os.Getenv(EnvSessionRoot); r != "" {
		return r
	}
	return filepath.Join(dunhome.Dir(), "acp")
}

// SessionDir is the directory of agent's session sid under root ("" the
// default root): <root>/<agent>-<sid>. Path separators and dots that
// would leave root are made safe.
func SessionDir(root, agent, sid string) string {
	if root == "" {
		root = SessionRoot()
	}
	return filepath.Join(root, safeName(agent)+"-"+safeName(sid))
}

// DunSessionDir is a dun session's directory: agent "dun".
func DunSessionDir(root, sid string) string { return SessionDir(root, "dun", sid) }

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\' || r == ':' || r < ' ':
			return '_'
		}
		return r
	}, s)
	s = strings.TrimLeft(s, ".")
	if s == "" {
		return "_"
	}
	return s
}

// InSessionDir reports whether path is inside dir, symlinks resolved on
// both (a path not made yet is resolved through its nearest existing
// parent): the one test the gateway's permission and file answers use.
func InSessionDir(dir, path string) bool {
	if dir == "" || path == "" || !filepath.IsAbs(path) {
		return false
	}
	d, err := resolve(dir)
	if err != nil {
		return false
	}
	p, err := resolve(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(d, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// resolve is p with its symlinks resolved, through its nearest existing
// parent when p does not exist yet.
func resolve(p string) (string, error) {
	p = filepath.Clean(p)
	var tail []string
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(append([]string{r}, tail...)...), nil
		}
		up := filepath.Dir(p)
		if up == p {
			return "", os.ErrNotExist
		}
		tail = append([]string{filepath.Base(p)}, tail...)
		p = up
	}
}

// WriteStorePointer records the plan's store (sidecar) path in dir.
func WriteStorePointer(dir, sidecar string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomic(filepath.Join(dir, StoreName), []byte(sidecar+"\n"), 0o600)
}

// StoreOf is the store recorded beside plan file path ("" none).
func StoreOf(path string) string {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(path), StoreName))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
