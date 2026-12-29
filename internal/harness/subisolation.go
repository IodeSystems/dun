package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Sub-agent isolation (USER 2026-10-27: "subagents working simultaneously …
// modes of nodir, isolation:worktree|docker"). By default a child works in
// its parent's tree (subagent.go: the cheap side). Two children editing one
// tree at once overwrite each other, so the agent tool takes an isolation:
//
//	none      the parent's tree, as before
//	worktree  a git worktree of its own, branched from the parent's last
//	          commit; its file tools and exec are rooted there. It commits
//	          there; the parent merges the branch, or does not.
//	docker    a worktree as above, its commands in a container on it
//	nodir     no project: no file tools, exec in a scratch directory; for
//	          research and summaries
//
// MCP servers stay the parent's, shared (no second index per child), except
// each server keyed on {{workspace}}: an isolated child resolves those
// against its own tree and runs its own instance, so such a server reads the child's worktree. Servers not keyed on the workspace stay the parent's
// (USER 2026-11-06). The isolation is
// written beside the child's transcript (<sub>.iso.json) so a resumed child
// goes back to the same tree.
//
// dir (USER 2026-11-17: a parent in a non-git overseer directory starts a
// child meant for a repo below or elsewhere) names where the child works:
// any readable directory. With none it works there in place; with worktree
// or docker the worktree is branched from dir's repo, and the child works in
// the same subdirectory of it.

// Isolation modes.
const (
	IsoNone     = "none"
	IsoWorktree = "worktree"
	IsoDocker   = "docker"
	IsoNoDir    = "nodir"
)

// isolation is where a child works, when not in its parent's tree.
type isolation struct {
	Mode   string `json:"mode"`
	Path   string `json:"path"`             // the worktree or scratch directory
	Branch string `json:"branch,omitempty"` // worktree, docker
	Base   string `json:"base,omitempty"`   // the commit it branched from
	Repo   string `json:"repo,omitempty"`   // the repository's root
	// Dir is the directory the spawn named ("" is the parent's workspace).
	Dir string `json:"dir,omitempty"`
	// Sub is Dir relative to Repo: the child works in Path/Sub.
	Sub string `json:"sub,omitempty"`
	// Foreign: Repo is not the parent's, so the merge hint names it.
	Foreign bool `json:"foreign,omitempty"`
}

// workspace is the directory the child works in.
func (iso isolation) workspace() string {
	switch iso.Mode {
	case IsoWorktree, IsoDocker:
		return filepath.Join(iso.Path, iso.Sub)
	case IsoNoDir:
		return iso.Path
	}
	return iso.Dir
}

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

// status is the report's line on the child's tree: its commits and its
// uncommitted files, and what the parent does with them.
func (iso isolation) status() string {
	switch iso.Mode {
	case IsoWorktree, IsoDocker:
		log, _ := git("", "-C", iso.Path, "log", "--oneline", iso.Base+"..HEAD")
		dirty, _ := git("", "-C", iso.Path, "status", "--porcelain")
		commits := nonEmptyLines(log)
		files := nonEmptyLines(dirty)
		s := fmt.Sprintf("\nisolation: %s %s, branch %s: %d commit(s) since %s, %d uncommitted file(s)",
			iso.Mode, iso.Path, iso.Branch, len(commits), short(iso.Base), len(files))
		for i, c := range commits {
			if i == 10 {
				s += fmt.Sprintf("\n  … %d more", len(commits)-10)
				break
			}
			s += "\n  " + c
		}
		if len(commits) > 0 {
			if iso.Foreign {
				s += "\nTo take it: git -C " + iso.Repo + " merge " + iso.Branch + "."
			} else {
				s += "\nTo take it: git merge " + iso.Branch + " (from your tree)."
			}
		}
		if len(files) > 0 {
			s += "\nUncommitted work is not on the branch: tell it to commit, or read it in " + iso.Path + "."
		}
		return s
	case IsoNoDir:
		return "\nisolation: nodir, scratch directory " + iso.Path
	}
	return ""
}

// empty reports whether a worktree child left nothing: no commits since its
// base and a clean tree.
func (iso isolation) empty() bool {
	log, err1 := git("", "-C", iso.Path, "log", "--oneline", iso.Base+"..HEAD")
	dirty, err2 := git("", "-C", iso.Path, "status", "--porcelain")
	return err1 == nil && err2 == nil && strings.TrimSpace(log) == "" && strings.TrimSpace(dirty) == ""
}

// release is the dismissal's part: a worktree that holds nothing is removed
// with its branch; one that holds work is kept, and said so.
func (iso isolation) release() string {
	switch iso.Mode {
	case IsoWorktree, IsoDocker:
		if !iso.empty() {
			return " Its worktree is kept, it holds work: " + iso.Path + " (branch " + iso.Branch + ")."
		}
		_, _ = git("", "-C", iso.Repo, "worktree", "remove", "--force", iso.Path)
		_, _ = git("", "-C", iso.Repo, "branch", "-D", iso.Branch)
		return " Its worktree held nothing and was removed."
	case IsoNoDir:
		_ = os.RemoveAll(iso.Path)
	}
	return ""
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
