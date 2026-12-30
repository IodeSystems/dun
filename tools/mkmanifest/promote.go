package main

// -promote: a final's manifest from its rc's signed release, for
// release.yml's promote job (docs/notes/build-once-promote.md "Promotion").
// No build: the final ships the rc's bytes.
//
//	mkmanifest -promote RCDIR -rc vX.Y.Z-rc.N -keys release/minisign.pub \
//	  -version vX.Y.Z -commit SHA -url https://…/releases/download/vX.Y.Z \
//	  -o dist/dun-manifest.json
//
// RCDIR holds the rc release's dun-manifest.json, its .minisig and its
// dun and dun-acp archives. Checked, or nothing is written:
//   - the signature, with -keys, as an updater checks it
//     (update.VerifyManifest: "dun <rc> manifest", the product, key_next);
//   - the signed manifest's version is -rc (the route's rc: the release
//     downloaded is the one asked for), an rc of -version;
//   - dun's and dun-acp's artifacts are built at the rc's tag and name
//     -commit (an rc whose artifacts name no commit was built before
//     increment 1: refused; release.yml builds it, tools/release-route.sh);
//   - every archive the manifest names is in RCDIR with its sha256 and
//     size, and RCDIR has no other.
//
// Each archive is copied beside -o (hashed as it is copied: the bytes
// written are the bytes checked). The final's manifest is the rc's with
// "version" the final, a new "published" (after the rc's: a beta client
// refuses one published before a manifest it saw), and each archive's URL
// in the final's own folder; every artifact keeps its build tag, commit,
// sha256 and size, and the tools' entries and key_next are the rc's.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

type promoteOpts struct {
	rcDir, rc, keys, version, commit, base, out string
	now                                         time.Time
}

// errBuiltBefore: the rc's manifest names no commit (built before
// increment 1). Its final is built, not promoted.
var errBuiltBefore = errors.New("built before increment 1 (its artifacts name no commit): the final is built from source, not promoted")

func promote(o promoteOpts) (*update.Manifest, error) {
	if o.rcDir == "" || o.rc == "" || o.keys == "" || o.commit == "" || o.base == "" || o.out == "" {
		return nil, errors.New("-promote needs -rc, -keys, -version, -commit, -url and -o")
	}
	if _, err := update.ParseVersion(o.version); err != nil {
		return nil, err
	}
	if update.IsRC(o.version) || update.IsUnstable(o.version) {
		return nil, fmt.Errorf("-version %s: a final (vX.Y.Z) is promoted, not an rc or a dev build", o.version)
	}
	kb, err := os.ReadFile(o.keys)
	if err != nil {
		return nil, err
	}
	keys, err := update.ParseKeys(string(kb))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", o.keys, err)
	}
	body, err := os.ReadFile(filepath.Join(o.rcDir, "dun-manifest.json"))
	if err != nil {
		return nil, err
	}
	sig, err := os.ReadFile(filepath.Join(o.rcDir, "dun-manifest.json.minisig"))
	if err != nil {
		return nil, fmt.Errorf("the rc's signature: %w", err)
	}
	rc, _, err := update.VerifyManifest(body, string(sig), keys)
	if err != nil {
		return nil, fmt.Errorf("the rc's manifest: %w", err)
	}
	if rc.Version != o.rc {
		return nil, fmt.Errorf("the rc's signed manifest is %s's, not %s's", rc.Version, o.rc)
	}
	if !update.IsRC(rc.Version) || update.FinalOf(rc.Version) != o.version {
		return nil, fmt.Errorf("the rc's manifest is %s's, not an rc of %s", rc.Version, o.version)
	}
	now := o.now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if !now.After(rc.PublishedAt()) {
		return nil, fmt.Errorf("now (%s) is not after the rc's publication (%s)", now.Format(time.RFC3339), rc.Published)
	}
	m := *rc
	m.Version = o.version
	m.Published = now.Format(time.RFC3339)
	m.Artifacts = map[string]update.Artifact{}
	for n, a := range rc.Artifacts {
		m.Artifacts[n] = a // the tools' entries: the tag's release/deps.json, the same commit's
	}
	outDir := filepath.Dir(o.out)
	if a, b := absPath(outDir), absPath(o.rcDir); a == b {
		return nil, fmt.Errorf("-o is in %s, the rc's folder: the copies would overwrite what they are checked against", o.rcDir)
	}
	base := strings.TrimSuffix(o.base, "/")
	for _, prod := range Products {
		a, ok := rc.Artifacts[prod]
		switch {
		case !ok:
			return nil, fmt.Errorf("the rc's manifest names no %s", prod)
		case a.Commit == "":
			return nil, fmt.Errorf("%s %s: %w", rc.Version, prod, errBuiltBefore)
		case a.Version != rc.Version:
			return nil, fmt.Errorf("the rc's %s is built as %s, not %s", prod, a.Version, rc.Version)
		case a.Commit != o.commit:
			return nil, fmt.Errorf("the rc's %s names commit %s, not the tag's %s", prod, a.Commit, o.commit)
		}
		if archives, _ := filepath.Glob(filepath.Join(o.rcDir, prod+"_*_*.tar.gz")); len(archives) != len(a.Files) {
			return nil, fmt.Errorf("%d %s archives in %s, %d in the rc's manifest", len(archives), prod, o.rcDir, len(a.Files))
		}
		files := map[string]update.File{}
		for plat, f := range a.Files {
			name := prod + "_" + plat + ".tar.gz"
			if !strings.HasSuffix(f.URL, "/"+name) {
				return nil, fmt.Errorf("%s %s: the rc's url %s is not …/%s", prod, plat, f.URL, name)
			}
			sum, size, err := copyHashed(filepath.Join(o.rcDir, name), filepath.Join(outDir, name))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			if sum != f.SHA256 || size != f.Size {
				_ = os.Remove(filepath.Join(outDir, name))
				return nil, fmt.Errorf("%s is sha256 %s, %d bytes; the rc's signed manifest says %s, %d", name, sum, size, f.SHA256, f.Size)
			}
			files[plat] = update.File{URL: base + "/" + name, SHA256: f.SHA256, Size: f.Size}
		}
		a.Files = files
		m.Artifacts[prod] = a
	}
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, err
	}
	if _, err := update.ParseManifest(out); err != nil { // what clients will read
		return nil, err
	}
	if err := os.WriteFile(o.out, append(out, '\n'), 0o644); err != nil {
		return nil, err
	}
	return &m, nil
}

// copyHashed copies src to dst and returns the sha256 and size of the
// bytes written.
func copyHashed(src, dst string) (string, int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", 0, err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return filepath.Clean(a)
	}
	return filepath.Clean(p)
}
