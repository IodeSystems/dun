package harness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iodesystems/dun/internal/ctl"
)

// The isolation tmp: where saved output (a clipped exec result, a background
// job's log) can be READ, at one absolute path that means the same file on
// the host, in a worktree and inside a --docker container (mounted there at
// the same path). file_read reads it by absolute path with no grant
// (sessionReadDirs, files.go), and any exec can cat or grep it.
//
// Saved output is written twice (USER 2026-11-06, "dual write and isolation
// restore"): the session's bg dir is the durable copy that travels with the
// session, the isolation tmp is the read surface. /tmp does not survive a
// reboot, so restoreIsoTmp copies back what is missing when the isolation
// comes up (start, resume, rehoist). The dir is never removed by dun: a
// server's log outlives the session that started the server.
//
// A child shares its parent's dir under child-N, so a parent can read a
// child's job log by path.
//
// The dir is the session's dir in this user's private temp root
// (ctl.SessionDir: <temp>/dun-<uid>/<id>; docs/security.md "Session
// sockets are this user's alone"), never a dir in the shared temp dir that
// another user could make first, and never $XDG_RUNTIME_DIR: a tmpfs
// removed at logout must not hold job output. Before v0.27 it was
// <temp>/dun-<id>.

var subSession = regexp.MustCompile(`^(.*)\.sub([0-9]+)$`)

// IsoTmpDir is the isolation tmp for a session file, "" for an in-memory
// session (its bg dir is already under the temp dir). Not made.
func IsoTmpDir(sessionFile string) string {
	if sessionFile == "" {
		return ""
	}
	id := strings.TrimSuffix(filepath.Base(sessionFile), ".jsonl")
	if m := subSession.FindStringSubmatch(id); m != nil {
		return filepath.Join(ctl.SessionDir(m[1]), "child-"+m[2])
	}
	return ctl.SessionDir(id)
}

// MkIsoTmp is IsoTmpDir, created: a docker volume source that does not exist
// is made by the daemon, owned by root. "" when there is none or it cannot be
// made (saved output then stays in the bg dir alone).
func MkIsoTmp(sessionFile string) string {
	dir, _ := mkIsoTmp(sessionFile)
	return dir
}

// mkIsoTmp is MkIsoTmp with the reason it is "" (a private dir refused).
func mkIsoTmp(sessionFile string) (string, error) {
	dir := IsoTmpDir(sessionFile)
	if dir == "" {
		return "", nil
	}
	id := strings.TrimSuffix(filepath.Base(sessionFile), ".jsonl")
	if m := subSession.FindStringSubmatch(id); m != nil {
		if _, err := ctl.PrivateDir(ctl.TmpRoot(), m[1], "child-"+m[2]); err != nil {
			return "", err
		}
	} else if _, err := ctl.OpenSessionDir(id); err != nil {
		return "", err
	}
	return dir, nil
}

// isoTmp is this session's isolation tmp, created.
func (h *Harness) isoTmp() string { return MkIsoTmp(h.cfg.SessionFile) }

// saveBoth writes data as name in the bg dir and in the isolation tmp, and
// returns the path the model is given: the tmp copy, or the bg one when there
// is no tmp. "" when neither could be written.
func (h *Harness) saveBoth(name string, data []byte) string {
	durable := ""
	if dir := h.bgLogDir(); dir != "" {
		p := filepath.Join(dir, name)
		if os.WriteFile(p, data, 0o600) == nil {
			durable = p
		}
	}
	if tmp := h.isoTmp(); tmp != "" && tmp != h.bgLogDir() {
		p := filepath.Join(tmp, name)
		if os.WriteFile(p, data, 0o600) == nil {
			return p
		}
	}
	return durable
}

// dualLog is a job log open in both places. Writes go to both; a copy that
// fails is dropped rather than failing the job.
type dualLog struct{ files []*os.File }

// restoreIsoTmp copies into the isolation tmp every saved file it lacks: after
// a reboot wiped /tmp, or on a resume or rehoist. A file already there is
// left alone (a running job's log is being written to it).
func (h *Harness) restoreIsoTmp() {
	tmp, src := h.isoTmp(), h.bgLogDir()
	if tmp == "" || src == "" || tmp == src {
		return
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		dst := filepath.Join(tmp, e.Name())
		if _, err := os.Stat(dst); err == nil {
			continue
		}
		_ = copyFile(filepath.Join(src, e.Name()), dst, 0o600)
	}
}
