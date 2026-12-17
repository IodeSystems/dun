package harness

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ErrSessionAsked refuses RemoveUnaskedSession: something was asked in the
// session (SessionAsked), so it is kept.
var ErrSessionAsked = errors.New("the session has a message in it")

// RemoveUnaskedSession removes a session nothing was ever asked in: what an
// engine writes when it starts one and no message follows (Carl
// 2026-12-11, "When we close AN EMPTY session, it should go away"). For a
// session dun acp started that is, beside the session directory's shared
// files:
//
//	<id>.jsonl          the transcript, claimed empty (NewSessionFile)
//	<id>.meta.json      its profile
//	<id>.harness.json   the harness record
//	<id>.timings.jsonl  the start's phases
//	<id>.plan/          the plan's reports and records
//	acp/dun-<id>/       the session's directory, plan.md unwritten
//
// and the rest forgetSession knows (stats, the turn count, sidecars, saved
// output), which an unasked session has none of but which go the same way.
// $DUN_HOME/run/<id>.person is the engine's: it removes it when it exits.
//
// It checks SessionAsked first and removes nothing when anything was asked
// (ErrSessionAsked), nor when the session has a worktree of its own (one
// dun acp never makes: a worktree is a person's to discard, /discard). The
// caller stops the engine first, so nothing writes a message meanwhile.
// It returns the paths it removed, relative to the session directory.
func RemoveUnaskedSession(root, id string) ([]string, error) {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.HasPrefix(id, ".") {
		return nil, errors.New("not a session id: " + id)
	}
	if SessionAsked(root, id) {
		return nil, ErrSessionAsked
	}
	if m := LoadSessionMeta(root, id); m.WorktreePath != "" {
		return nil, errors.New("the session has a worktree (" + m.WorktreePath + "); /discard removes it")
	}
	dir := RootDir(root)
	file := SessionFile(root, id)
	var removed []string
	for _, p := range []string{file, MetaFile(root, id), HarnessInfoFile(file), TimingsPath(file),
		StatsFile(root, id), turnsFile(file), strings.TrimSuffix(file, ".jsonl") + ".plan", filepath.Dir(planFileOf(file))} {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			return removed, err
		}
		if r, err := filepath.Rel(dir, p); err == nil {
			p = r
		}
		removed = append(removed, p)
	}
	forgetSession(root, id, false)
	return removed, nil
}
