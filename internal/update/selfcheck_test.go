package update

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// signedRelease builds a signed manifest body and its .minisig text for one
// dun archive (plat) whose content is body, returning the body, the signature
// text, the archive's on-disk name, and the archive bytes.
func signedRelease(t *testing.T, key testKey, version, plat, body string) (manifestBody []byte, sigText, archName string, arch []byte) {
	t.Helper()
	arch = tarball(t, map[string]string{"dun": body})
	archName = "dun_" + plat + ".tar.gz"
	url := "https://example.com/" + version + "/" + archName
	m := Manifest{Schema: Schema, Version: version,
		Published: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
		Summary:   "faster startup",
		Artifacts: map[string]Artifact{"dun": {Version: version, Files: map[string]File{plat: fileFor(url, arch)}}}}
	b, _ := json.Marshal(m)
	return b, Sign(key.priv, key.pub.ID, b, "dun "+version+" manifest"), archName, arch
}

// The desk self-check: given a signed release manifest and the directory an
// installation lives in, the desk checks its own installation against that
// manifest — the signature first, then every archive the manifest names for
// the platform present with the manifest's sha256 and size.
func TestDeskSelfCheckVerifiesOwnInstallationAgainstSignedManifest(t *testing.T) {
	key := newKey(t)
	const version, plat = "v0.4.0", "linux_amd64"
	body, sigText, archName, arch := signedRelease(t, key, version, plat, "v0.4.0 binary")

	// A matching installation passes.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, archName), arch, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SelfCheck(dir, body, sigText, []PublicKey{key.pub}, plat); err != nil {
		t.Fatalf("a matching installation was refused: %v", err)
	}

	// A tampered archive — same name, different bytes — is refused on sha256.
	tampered := t.TempDir()
	if err := os.WriteFile(filepath.Join(tampered, archName), []byte("not the release"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SelfCheck(tampered, body, sigText, []PublicKey{key.pub}, plat); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("tampered installation: want a sha256 refusal, got %v", err)
	}

	// An archive the manifest names but that is not installed is refused.
	empty := t.TempDir()
	if err := SelfCheck(empty, body, sigText, []PublicKey{key.pub}, plat); err == nil {
		t.Fatal("a missing archive passed the self-check")
	}

	// A manifest signed by a key this build does not trust is refused before
	// any file is checked.
	other := newKey(t)
	otherSig := Sign(other.priv, other.pub.ID, body, "dun "+version+" manifest")
	untrusted := t.TempDir()
	if err := os.WriteFile(filepath.Join(untrusted, archName), arch, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SelfCheck(untrusted, body, otherSig, []PublicKey{key.pub}, plat); err == nil || !IsVerify(err) {
		t.Fatalf("untrusted signature: want a verify refusal, got %v", err)
	}
}
