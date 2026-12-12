// checkrelease checks a release draft that CI built, before and after it is
// signed (make release, tools/sign-release.sh). The signing key is not
// in CI: the person signs on their own machine, so this is what they sign.
//
// Before signing (no -sig): the manifest in -dir is for -version; every dun
// and dun-acp archive it names is in -dir with that sha256 and size, at
// -url/<archive>, and every dun / dun-acp archive in -dir is named; the
// tools' entries are -deps's (the tag's release/deps.json) exactly; a
// key_next is endorsed by one of -keys.
//
// After signing (-sig): the signature verifies with -keys the way a client
// verifies it (update.VerifyManifest: the trusted comment "dun <version>
// manifest", the product, key_next's endorsement).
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
	selfcheck := flag.String("selfcheck", "", "verify the installation in -dir against its signed manifest for this os_arch (e.g. linux_amd64)")
	flag.Parse()
	var err error
	switch {
	case *selfcheck != "":
		err = selfCheck(*dir, *keys, *selfcheck)
	case *sig != "":
		err = checkSig(*version, *dir, *keys, *sig)
	default:
		err = checkDraft(*version, *dir, *deps, *keys, *base)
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

func checkDraft(version, dir, depsFile, keysFile, base string) error {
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
	dun, ok := m.Artifacts["dun"]
	if !ok || dun.Version != version {
		return fmt.Errorf("the manifest's dun entry is %q, not %s", dun.Version, version)
	}
	acp, ok := m.Artifacts["dun-acp"]
	if !ok || acp.Version != version {
		return fmt.Errorf("the manifest's dun-acp entry is %q, not %s", acp.Version, version)
	}
	// dun_*_*.tar.gz also matches dun-acp_*; exclude it so the dun count
	// is only dun's own archives (dun-acp's are checked below).
	all, _ := filepath.Glob(filepath.Join(dir, "dun_*_*.tar.gz"))
	var archives []string
	for _, a := range all {
		if !strings.HasPrefix(filepath.Base(a), "dun-acp_") {
			archives = append(archives, a)
		}
	}
	if len(archives) != len(dun.Files) {
		return fmt.Errorf("%d dun archives in the draft, %d in the manifest", len(archives), len(dun.Files))
	}
	acpArchives, _ := filepath.Glob(filepath.Join(dir, "dun-acp_*_*.tar.gz"))
	if len(acpArchives) != len(acp.Files) {
		return fmt.Errorf("%d dun-acp archives in the draft, %d in the manifest", len(acpArchives), len(acp.Files))
	}
	base = strings.TrimSuffix(base, "/")
	if err := checkArchives(dir, base, "dun_", dun); err != nil {
		return err
	}
	if err := checkArchives(dir, base, "dun-acp_", acp); err != nil {
		return err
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
	if len(m.Artifacts) != len(dm.Artifacts)+2 {
		return fmt.Errorf("the manifest names artifacts %v; want dun, dun-acp and the tag's release/deps.json", names(m.Artifacts))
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

// selfCheck is the desk self-check entry point: the installation in dir, with
// its dun-manifest.json and dun-manifest.json.minisig beside it, is verified
// against the manifest it ships with — the signature first, then every archive
// the manifest names for plat present in dir with the manifest's sha256 and
// size. This is what the desk runs against the release it is about to trust.
func selfCheck(dir, keysFile, plat string) error {
	keys, err := readKeys(keysFile)
	if err != nil {
		return err
	}
	body, err := os.ReadFile(filepath.Join(dir, "dun-manifest.json"))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(filepath.Join(dir, "dun-manifest.json.minisig"))
	if err != nil {
		return err
	}
	return update.SelfCheck(dir, body, string(sig), keys, plat)
}

// checkArchives verifies one artifact's entries against the draft's archives:
// the URL names <base>/<prefix><plat>.tar.gz, and the file on disk hashes to
// what the manifest says.
func checkArchives(dir, base, prefix string, a update.Artifact) error {
	for plat, f := range a.Files {
		name := prefix + plat + ".tar.gz"
		if f.URL != base+"/"+name {
			return fmt.Errorf("%s: url %s, want %s/%s", plat, f.URL, base, name)
		}
		sum, size, err := hashFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("%s: %w", plat, err)
		}
		if sum != f.SHA256 || size != f.Size {
			return fmt.Errorf("%s: the draft's archive is sha256 %s, %d bytes; the manifest says %s, %d", name, sum, size, f.SHA256, f.Size)
		}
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
