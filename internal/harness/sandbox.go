package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/iodesystems/dun/internal/sandbox"
)

// The session's sandbox (aw4 i_1m9zsm0bh0bznfmgm0s9qp;
// docs/dun-acp.md "Sandboxes"): one of agentkit's
// (internal/sandbox), chosen when the session starts (dun --sandbox
// secure, an editor's _meta.dun.sandbox, the desk's New session) and kept
// in the session's meta, so a resumed engine runs at the same one. A
// sub-agent runs at its parent's, or a stricter one it is started with
// (dunctl agent run --sandbox); never a looser one: a model, a sub-agent
// or a fallback can only ask the person, who widens the session.
//
// A session at a sandbox runs its commands in agentkit's box at it (aw4
// i_1ma0752xe41bskdabrzvcm; internal/sandbox's box.go, boxshell.go): the
// persistent shell, a join's check, a sub-agent's shell at ITS sandbox.
// Where the box cannot run, the start is refused (checkSandbox): nothing
// runs outside it.

// SandboxFor is the session's sandbox: ref when the start names one
// (and then kept), else the one its meta keeps (none for a new session).
// A kept stamp this release does not resolve to the same tables is
// refused: the session is started again with --sandbox.
func SandboxFor(root, id, ref string) (sandbox.Stamp, error) {
	meta := LoadSessionMeta(root, id)
	if ref == "" {
		if meta.Box == nil {
			return sandbox.None, nil
		}
		if err := sandbox.Verify(*meta.Box); err != nil {
			return sandbox.None, fmt.Errorf("this session's sandbox: %w; start it with --sandbox <name>", err)
		}
		return *meta.Box, nil
	}
	s, err := sandbox.Lookup(ref)
	if err != nil {
		return sandbox.None, err
	}
	if sandbox.IsNone(s) {
		meta.Box = nil
	} else {
		meta.Box = &s
	}
	return s, SaveSessionMeta(root, id, meta)
}

// childBox is a sub-agent's sandbox: its parent's, or asked when that is
// stricter. A looser one is refused, saying who can widen it.
func childBox(parent sandbox.Stamp, asked string) (sandbox.Stamp, error) {
	if asked == "" {
		return parent, nil
	}
	s, err := sandbox.Lookup(asked)
	if err != nil {
		return parent, err
	}
	if sandbox.Loosens(parent, s) {
		return parent, fmt.Errorf("a sub-agent at sandbox %s refused: this session runs at %s, and a sub-agent only narrows it (%s would widen %s). "+
			"Leave --sandbox out to run at %s; only the person widens the session's sandbox",
			sandbox.Name(s), sandbox.Name(parent), sandbox.Name(s), widensWords(sandbox.Widens(parent, s)), sandbox.Name(parent))
	}
	return s, nil
}

// widensWords is the dimensions a loosening widens, in words.
func widensWords(dims []string) string {
	if len(dims) == 0 {
		return "what this release cannot compare"
	}
	return strings.Join(dims, ", ")
}

// checkSandbox refuses a start whose commands could not run in their
// sandbox's box here (sandbox.Check: agentkit's Resolve, without starting
// one): bwrap unable to make a user namespace, no delegated cgroup for the
// limits balanced and up require, a profile this host cannot meet
// (paranoid, which wants a VM), a tree that is the person's home or holds
// a credential store. Docker is not an agentkit box: a sandboxed session
// does not run its commands there. None checks nothing.
func (h *Harness) checkSandbox(ctx context.Context, ex ExecBackend) error {
	s := h.cfg.Sandbox
	if sandbox.IsNone(s) {
		return nil
	}
	switch b := ex.(type) {
	case nil:
		return nil // no exec: nothing to confine
	case *HostShell:
		return sandbox.Check(ctx, sandbox.BoxSpec{Stamp: s, Tree: boxTree(h.cfg.Worktree, b.Dir)})
	case DockerExec:
		return fmt.Errorf("sandbox %s: its commands run in agentkit's box, and Docker (--docker, isolation docker) is not one; leave Docker off, or start at sandbox none", sandbox.Name(s))
	default:
		return fmt.Errorf("sandbox %s: the exec backend %T does not run in a box", sandbox.Name(s), ex)
	}
}

// boxTree is the box's tree for a shell in dir: the session's worktree
// when dir is in it (git and the branch are the tree's), else dir.
func boxTree(wt *Worktree, dir string) string {
	if wt != nil && wt.Path != "" && sandbox.Within(dir, wt.Path) {
		return wt.Path
	}
	return dir
}

// boxShell gives a host shell the session's box: its sandbox, its tree,
// and the session's own paths it mounts (boxMountsFor), with the
// project's extra mounts read-only at their own paths (a go.mod replace's
// sibling module, which a worktree reaches through a link beside it).
// None leaves it on the host.
func (h *Harness) boxShell(b *HostShell) {
	s := h.Sandbox()
	if sandbox.IsNone(s) {
		b.Box = nil
		return
	}
	exe, _ := h.bin()
	plan, sess := h.planDir(), h.sessionDir()
	for _, d := range []string{plan, sess} {
		_ = os.MkdirAll(d, 0o700) // a bind needs its source
	}
	mounts := boxMountsFor(h.isoTmp(), exe, h.control.sock, h.jobsDir(), plan, sess)
	for _, m := range h.Mounts() {
		mounts = append(mounts, sandbox.Mount{Path: m.Source})
	}
	b.Box = &sandbox.BoxSpec{Stamp: s, Tree: boxTree(h.Worktree(), b.Dir), Mounts: mounts}
	b.fifoDir = h.jobsDir()
}

// sandboxProtects is the protected path (sandbox.Protected) abs is in,
// from balanced up: the file tools run in the engine, not the box, and
// refuse it there as the box cannot reach it. The session's own
// directories (sessionReadDirs: its plan and session dirs are in dun's
// home) are its, as the box mounts them. "" when abs is in none, or the
// sandbox is looser.
func (h *Harness) sandboxProtects(abs string) string {
	s := h.Sandbox()
	if !sandbox.AtLeastBalanced(s) {
		return ""
	}
	real := abs
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		real = r
	}
	for _, d := range h.sessionReadDirs() {
		if sandbox.Within(abs, d) || sandbox.Within(real, d) {
			return ""
		}
	}
	for _, p := range sandbox.Protected() {
		if sandbox.Within(abs, p) || sandbox.Within(real, p) {
			return p
		}
	}
	return ""
}

// Sandbox is the session's sandbox (none: sandbox.None).
func (h *Harness) Sandbox() sandbox.Stamp { return h.cfg.Sandbox }
