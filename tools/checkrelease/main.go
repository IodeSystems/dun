// checkrelease checks a release draft that CI built, before and after it is
// signed (make release, tools/sign-release.sh). The signing key is not
// in CI: the person signs on their own machine, so this is what they sign.
//
// Before signing (no -sig): the manifest in -dir is for -version; every dun
// and dun-acp archive it names is in -dir with that sha256 and size, at
// -url/<archive>, and every such archive in -dir is named; the tools' entries are -deps's (the
// tag's release/deps.json) exactly; a key_next is endorsed by one of -keys.
//
// After signing (-sig): the signature verifies with -keys the way a client
// verifies it (update.VerifyManifest: the trusted comment "dun <version>
// manifest", the product, key_next's endorsement).
//
// A promoted final (docs/notes/build-once-promote.md "Promotion"): dun's and
// dun-acp's artifacts may be built as an rc of -version, when they name
// -commit, the final tag's commit (release.yml's promote job copied them),
// and only against -rc: the rc release's dun-manifest.json and .minisig,
// verified with -keys as an updater verifies them, must name the same build,
// commit, sha256 and size for every archive, and the draft's
// THIRD_PARTY_NOTICES.md must be the rc release's (same sha256). The
// draft's own manifest is not trusted to say what the rc was.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/iodesystems/dun/internal/update"
)

func main() {
	version := flag.String("version", "", "the release version, vX.Y.Z")
	dir := flag.String("dir", "", "the draft's assets, downloaded")
	deps := flag.String("deps", "", "the tag's release/deps.json")
	keys := flag.String("keys", "", "the public key file clients trust (release/minisign.pub)")
	base := flag.String("url", "", "the release's download URL")
	sig := flag.String("sig", "", "check this signature of the manifest instead")
	commit := flag.String("commit", "", "the tag's commit: an artifact built as an rc of -version on it is a promoted final's")
	rcDir := flag.String("rc", "", "a promoted final's rc release, downloaded: its dun-manifest.json, .minisig and THIRD_PARTY_NOTICES.md")
	flag.Parse()
	var err error
	if *sig != "" {
		err = checkSig(*version, *dir, *keys, *sig)
	} else {
		err = checkDraft(*version, *commit, *rcDir, *dir, *deps, *keys, *base)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "checkrelease:", err)
		os.Exit(1)
	}
}

func readKeys(p string) ([]update.PublicKey, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return update.ParseKeys(string(b))
}

func checkDraft(version, commit, rcDir, dir, depsFile, keysFile, base string) error {
	if _, err := update.ParseVersion(version); err != nil {
		return err
	}
	if dir == "" || depsFile == "" || keysFile == "" || base == "" {
		return errors.New("-dir, -deps, -keys and -url are required")
	}
	body, err := os.ReadFile(filepath.Join(dir, "dun-manifest.json"))
	if err != nil {
		return err
	}
	m, err := update.ParseManifest(body)
	if err != nil {
		return err
	}
	if m.Version != version {
		return fmt.Errorf("the manifest is for %s, not %s", m.Version, version)
	}
	if m.Product != "" && m.Product != "dun" {
		return fmt.Errorf("the manifest is for product %q", m.Product)
	}
	if m.PublishedAt().IsZero() {
		return errors.New("the manifest has no publication time")
	}
	base = strings.TrimSuffix(base, "/")
	promoted := 0
	for _, prod := range products {
		if err := checkProduct(m, prod, version, commit, dir, base); err != nil {
			return err
		}
		if m.Artifacts[prod].Version != version {
			promoted++
		}
	}
	switch {
	case promoted > 0 && rcDir == "":
		return errors.New("the manifest names an rc's builds (a promoted final): check it against the rc's signed release (-rc)")
	case promoted > 0 && promoted != len(products):
		return errors.New("the manifest names an rc's builds for some products only")
	case promoted > 0:
		if err := checkAgainstRC(m, rcDir, dir, keysFile); err != nil {
			return err
		}
	case rcDir != "":
		return fmt.Errorf("-rc given, and the manifest names %s's own builds", version)
	}
	db, err := os.ReadFile(depsFile)
	if err != nil {
		return err
	}
	dm, err := update.ParseManifest(db)
	if err != nil {
		return fmt.Errorf("%s: %w", depsFile, err)
	}
	for name, a := range dm.Artifacts {
		if !reflect.DeepEqual(m.Artifacts[name], a) {
			return fmt.Errorf("the manifest's %s entry is not the tag's release/deps.json", name)
		}
	}
	if len(m.Artifacts) != len(dm.Artifacts)+len(products) {
		return fmt.Errorf("the manifest names artifacts %v; want %v and the tag's release/deps.json", names(m.Artifacts), products)
	}
	if m.KeyNext != nil {
		keys, err := readKeys(keysFile)
		if err != nil {
			return err
		}
		if _, err := update.ParsePublicKey(m.KeyNext.Key); err != nil {
			return fmt.Errorf("key_next: %w", err)
		}
		if _, err := update.VerifyAny([]byte(m.KeyNext.Key), m.KeyNext.Signature, keys); err != nil {
			return fmt.Errorf("key_next is not endorsed by a trusted key: %w", err)
		}
	}
	fmt.Printf("dun %s, published %s\n", m.Version, m.Published)
	if m.Summary != "" {
		fmt.Printf("  %s\n", m.Summary)
	}
	for _, n := range names(m.Artifacts) {
		a := m.Artifacts[n]
		fmt.Printf("  %-13s %s (%d files)\n", n, a.Version, len(a.Files))
	}
	if m.KeyNext != nil {
		fmt.Printf("  key_next      %s (endorsed)\n", m.KeyNext.Key)
	}
	return nil
}

// products are the binaries a release ships (tools/mkmanifest's Products):
// each an artifact at the release's version, with an archive
// <name>_<os>_<arch>.tar.gz per platform.
var products = []string{"dun", "dun-acp"}

// checkProduct: the manifest's prod entry is a build of version (built at
// version, or promoted: built as an rc of it on commit) and names exactly
// the draft's prod archives, each at base/<archive> with its sha256 and size.
func checkProduct(m *update.Manifest, prod, version, commit, dir, base string) error {
	a, ok := m.Artifacts[prod]
	promoted := ok && commit != "" && update.IsRC(a.Version) && update.FinalOf(a.Version) == version && a.Commit == commit
	if !ok || (a.Version != version && !promoted) {
		return fmt.Errorf("the manifest's %s entry is %q at commit %q, not %s (nor an rc of it at %q)", prod, a.Version, a.Commit, version, commit)
	}
	archives, _ := filepath.Glob(filepath.Join(dir, prod+"_*_*.tar.gz"))
	if len(archives) != len(a.Files) {
		return fmt.Errorf("%d %s archives in the draft, %d in the manifest", len(archives), prod, len(a.Files))
	}
	for plat, f := range a.Files {
		name := prod + "_" + plat + ".tar.gz"
		if f.URL != base+"/"+name {
			return fmt.Errorf("%s %s: url %s, want %s/%s", prod, plat, f.URL, base, name)
		}
		sum, size, err := hashFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("%s %s: %w", prod, plat, err)
		}
		if sum != f.SHA256 || size != f.Size {
			return fmt.Errorf("%s: the draft's archive is sha256 %s, %d bytes; the manifest says %s, %d", name, sum, size, f.SHA256, f.Size)
		}
	}
	return nil
}

// checkAgainstRC: the promoted draft m (its archives in dir, hashed against
// m by checkProduct) names exactly what the rc's signed manifest in rcDir
// names for dun and dun-acp, and its notices are the rc release's.
func checkAgainstRC(m *update.Manifest, rcDir, dir, keysFile string) error {
	keys, err := readKeys(keysFile)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(filepath.Join(rcDir, "dun-manifest.json"))
	if err != nil {
		return fmt.Errorf("the rc's manifest: %w", err)
	}
	sig, err := os.ReadFile(filepath.Join(rcDir, "dun-manifest.json.minisig"))
	if err != nil {
		return fmt.Errorf("the rc's signature: %w", err)
	}
	rc, _, err := update.VerifyManifest(body, string(sig), keys)
	if err != nil {
		return fmt.Errorf("the rc's manifest: %w", err)
	}
	for _, prod := range products {
		a, ra := m.Artifacts[prod], rc.Artifacts[prod]
		if rc.Version != a.Version || ra.Version != a.Version || ra.Commit != a.Commit {
			return fmt.Errorf("the draft's %s is %s at %q; the rc's signed manifest (%s) says %s at %q", prod, a.Version, a.Commit, rc.Version, ra.Version, ra.Commit)
		}
		if len(ra.Files) != len(a.Files) {
			return fmt.Errorf("the draft names %d %s archives, the rc's signed manifest %d", len(a.Files), prod, len(ra.Files))
		}
		for plat, f := range a.Files {
			rf, ok := ra.Files[plat]
			if !ok || rf.SHA256 != f.SHA256 || rf.Size != f.Size {
				return fmt.Errorf("%s_%s.tar.gz: the draft's is sha256 %s, %d bytes; the rc's signed manifest says %s, %d", prod, plat, f.SHA256, f.Size, rf.SHA256, rf.Size)
			}
		}
	}
	dn, _, err := hashFile(filepath.Join(dir, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		return fmt.Errorf("the draft's notices: %w", err)
	}
	rn, _, err := hashFile(filepath.Join(rcDir, "THIRD_PARTY_NOTICES.md"))
	if err != nil {
		return fmt.Errorf("the rc's notices: %w", err)
	}
	if dn != rn {
		return fmt.Errorf("THIRD_PARTY_NOTICES.md: the draft's is sha256 %s, the rc release's %s", dn, rn)
	}
	fmt.Printf("  promoted from %s: every archive the rc's signed sha256 and size; the notices the rc's\n", rc.Version)
	return nil
}

func checkSig(version, dir, keysFile, sigFile string) error {
	keys, err := readKeys(keysFile)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(filepath.Join(dir, "dun-manifest.json"))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(sigFile)
	if err != nil {
		return err
	}
	m, _, err := update.VerifyManifest(body, string(sig), keys)
	if err != nil {
		return err
	}
	if m.Version != version {
		return fmt.Errorf("the signed manifest is for %s, not %s", m.Version, version)
	}
	return nil
}

func names(m map[string]update.Artifact) []string {
	out := make([]string, 0, len(m))
	for n := range m {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}
