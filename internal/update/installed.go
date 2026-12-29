package update

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// A binary has two names (docs/notes/build-once-promote.md). Its build
// identity is stamped in it: the tag it was built as (main.version) and
// the commit (main.commit). Its release name is the signed manifest's
// version it was installed from. They differ once a final ships the bytes
// of an rc (v0.27.0 names artifacts built as v0.27.0-rc.2). The release
// name is kept beside the binary, in its install record.

// Installed is a binary's install record, <binary>.release.json: the
// release whose manifest it was installed from, the build that manifest
// named for it (the artifact's version and commit), and the archive's
// sha256. It applies only while the binary is that build (ReleaseOf).
type Installed struct {
	Release string    `json:"release"`
	Build   string    `json:"build"`
	Commit  string    `json:"commit,omitempty"`
	SHA256  string    `json:"sha256,omitempty"`
	At      time.Time `json:"at"`
}

// InstalledSuffix names a binary's install record, beside it.
const InstalledSuffix = ".release.json"

// InstalledFile is bin's install record.
func InstalledFile(bin string) string { return bin + InstalledSuffix }

// WriteInstalled writes bin's install record.
func WriteInstalled(bin string, r Installed) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteAtomic(InstalledFile(bin), append(b, '\n'), 0o644)
}

// ReadInstalled reads bin's install record; false when there is none or it
// does not parse.
func ReadInstalled(bin string) (Installed, bool) {
	b, err := os.ReadFile(InstalledFile(bin))
	if err != nil {
		return Installed{}, false
	}
	var r Installed
	if json.Unmarshal(b, &r) != nil || r.Release == "" || r.Build == "" {
		return Installed{}, false
	}
	return r, true
}

// ReleaseOf is the release name of the binary at bin, which is the build
// build at commit: its install record's release, when the record names
// that build (and that commit, when both say one). "" when there is no
// such record: the binary was put there by something else (make install,
// a copy, an unpacked archive).
func ReleaseOf(bin, build, commit string) string {
	r, ok := ReadInstalled(bin)
	if !ok || r.Build != build {
		return ""
	}
	if r.Commit != "" && commit != "" && r.Commit != commit {
		return ""
	}
	return r.Release
}

// recordInstall writes the record of a binary installed at bin from
// manifest m's artifact a (file f). An install ignores its error: the
// binary is in place, and without a record its release name is its build
// tag. A relabel returns it.
func recordInstall(bin string, m *Manifest, a Artifact, f File, now time.Time) error {
	return WriteInstalled(bin, Installed{Release: m.Version, Build: a.Version, Commit: a.Commit, SHA256: f.SHA256, At: now.UTC()})
}

// MoveInstalled renames src's install record to dst's, removing dst's when
// src has none: a record follows its binary (Rollback, and acpgw's
// ReplaceRelease, which puts a binary in place by a rename of its own).
func MoveInstalled(src, dst string) error {
	err := os.Rename(InstalledFile(src), InstalledFile(dst))
	if errors.Is(err, fs.ErrNotExist) {
		err = os.Remove(InstalledFile(dst))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
	}
	return err
}

// linkInstalled gives dst a copy of src's install record (none when src
// has none).
func linkInstalled(src, dst string) error {
	if _, err := os.Stat(InstalledFile(src)); errors.Is(err, fs.ErrNotExist) {
		err = os.Remove(InstalledFile(dst))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return linkOrCopy(InstalledFile(src), InstalledFile(dst))
}
