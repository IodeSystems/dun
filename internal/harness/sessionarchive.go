package harness

// A session's files, archived, restored or deleted whole (Carl 2026-12-17:
// `dun sessions archive`, `dun sessions restore`, `dun sessions prune`,
// docs/sessions.md "Archiving and deleting sessions"). A session is more
// than its transcript: every file beside it named "<id>.*" (sidecars,
// archives /clear and recaps wrote, its meta, plan, pending question,
// journal, folds, reviews, memories), its saved shell output, and its
// plan directory. An archive keeps them under one directory with a
// manifest of where each came from, so a restore puts each back.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/plansvc"
)

// SessionPaths is every file and directory of session id of workspace
// root that exists, sorted.
func SessionPaths(root, id string) []string {
	if !validID(id) {
		return nil
	}
	dir := RootDir(root)
	var out []string
	side, _ := filepath.Glob(filepath.Join(dir, id+".*"))
	out = append(out, side...)
	over, _ := filepath.Glob(filepath.Join(dir, "overflow", id+".*"))
	out = append(out, over...)
	for _, p := range []string{filepath.Join(dir, "overflow", id), plansvc.DunSessionDir("", id)} {
		if _, err := os.Lstat(p); err == nil {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func validID(id string) bool {
	return id != "" && !strings.ContainsAny(id, `/\*?[`) && !strings.HasPrefix(id, ".")
}

// SessionOpenWork names what is open in a session that a delete or an
// archive would lose: a question waiting for the person, plan steps not
// closed. Empty: nothing.
func SessionOpenWork(root, id string) []string {
	file := SessionFile(root, id)
	var out []string
	if readPending(file) != nil {
		out = append(out, "a question waits for your answer")
	}
	if c, ok := PlanCountsOf(file); ok && c.Open() {
		out = append(out, fmt.Sprintf("its plan has %d open steps", c.Steps-c.Closed))
	}
	return out
}

// DeleteSession removes every path of session id (SessionPaths) and
// returns them.
func DeleteSession(root, id string) ([]string, error) {
	paths := SessionPaths(root, id)
	for i, p := range paths {
		if err := os.RemoveAll(p); err != nil {
			return paths[:i], err
		}
	}
	return paths, nil
}

// ArchiveManifest is an archived session's record of where its files came
// from (manifest.json in its archive directory).
type ArchiveManifest struct {
	ID        string        `json:"id"`
	Workspace string        `json:"workspace"`
	Archived  time.Time     `json:"archived"`
	Files     []ArchiveFile `json:"files"`
}

// ArchiveFile is one archived path: From, where it was; To, its place
// under the archive directory.
type ArchiveFile struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// ManifestName is an archived session's manifest.
const ManifestName = "manifest.json"

// ArchiveDir is where session id of workspace root is archived on day:
// <archive>/<YYYY-MM-DD>/<project>/<id>, project being its session
// directory's name.
func ArchiveDir(archive, root, id string, day time.Time) string {
	return filepath.Join(archive, day.Format("2006-01-02"), filepath.Base(RootDir(root)), id)
}

// ArchiveSession moves every path of session id (SessionPaths) under its
// archive directory (ArchiveDir) and writes the manifest. home is the
// directory paths are kept relative to (dun's home); one outside it is
// kept under "abs". It returns the archive directory.
func ArchiveSession(archive, home, root, id string, now time.Time) (string, error) {
	paths := SessionPaths(root, id)
	if len(paths) == 0 {
		return "", fmt.Errorf("session %s has no files", id)
	}
	dst := ArchiveDir(archive, root, id, now)
	if _, err := os.Lstat(dst); err == nil {
		return "", fmt.Errorf("%s exists already", dst)
	}
	m := ArchiveManifest{ID: id, Workspace: root, Archived: now.UTC()}
	for _, p := range paths {
		rel, err := filepath.Rel(home, p)
		if err != nil || strings.HasPrefix(rel, "..") {
			rel = filepath.Join("abs", p)
		}
		m.Files = append(m.Files, ArchiveFile{From: p, To: rel})
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return "", err
	}
	// The manifest first: a move cut short leaves a record of what moved.
	if err := writeManifest(dst, m); err != nil {
		return "", err
	}
	for i, f := range m.Files {
		to := filepath.Join(dst, f.To)
		if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
			return dst, err
		}
		if err := fsutil.Move(f.From, to); err != nil {
			// Put back what moved: a session is archived whole or not at all.
			for _, b := range m.Files[:i] {
				_ = fsutil.Move(filepath.Join(dst, b.To), b.From)
			}
			_ = os.RemoveAll(dst)
			return "", err
		}
	}
	return dst, nil
}

func writeManifest(dir string, m ArchiveManifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ManifestName), b, 0o600)
}

// ReadManifest reads an archived session's manifest.
func ReadManifest(dir string) (ArchiveManifest, error) {
	var m ArchiveManifest
	b, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}

// RestoreSession moves an archived session's files back where they came
// from and removes its archive directory. A path that exists again is not
// overwritten: nothing is restored then.
func RestoreSession(dir string) (ArchiveManifest, error) {
	m, err := ReadManifest(dir)
	if err != nil {
		return m, err
	}
	for _, f := range m.Files {
		if _, err := os.Lstat(f.From); err == nil {
			return m, fmt.Errorf("%s exists: the session was not restored", f.From)
		}
	}
	for _, f := range m.Files {
		if err := os.MkdirAll(filepath.Dir(f.From), 0o700); err != nil {
			return m, err
		}
		if err := fsutil.Move(filepath.Join(dir, f.To), f.From); err != nil && !errors.Is(err, os.ErrNotExist) {
			return m, err
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return m, err
	}
	// The day's and the project's directories, when this was their last.
	_ = os.Remove(filepath.Dir(dir))
	_ = os.Remove(filepath.Dir(filepath.Dir(dir)))
	return m, nil
}

// ArchivedSessions are the archive directories under archive, each with its
// manifest, by day (newest first), then id.
func ArchivedSessions(archive string) []ArchivedSession {
	dirs, _ := filepath.Glob(filepath.Join(archive, "*", "*", "*", ManifestName))
	var out []ArchivedSession
	for _, f := range dirs {
		d := filepath.Dir(f)
		m, err := ReadManifest(d)
		if err != nil {
			continue
		}
		out = append(out, ArchivedSession{Dir: d, Day: filepath.Base(filepath.Dir(filepath.Dir(d))), Manifest: m})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Day != out[j].Day {
			return out[i].Day > out[j].Day
		}
		return out[i].Manifest.ID < out[j].Manifest.ID
	})
	return out
}

// ArchivedSession is one session in the archive.
type ArchivedSession struct {
	Dir      string
	Day      string // YYYY-MM-DD
	Manifest ArchiveManifest
}
