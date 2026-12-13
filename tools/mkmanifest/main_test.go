package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/update"
)

const betaURL = "https://github.com/IodeSystems/dun/releases/download/beta"

// dist is a make dist-beta folder: fake archives for linux_amd64.
func dist(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	for _, p := range Products {
		if err := os.WriteFile(filepath.Join(d, p+"_linux_amd64.tar.gz"), []byte(p+" archive"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// A dry run of what ci.yml's beta job writes: the beta manifest, as a beta
// client reads it (update.ParseBeta), each archive's sha256 and size and its
// URL beside the manifest; no key_next though one is there.
func TestBetaManifest(t *testing.T) {
	d := dist(t)
	keyNext := filepath.Join(t.TempDir(), "key_next.json")
	if err := os.WriteFile(keyNext, []byte(`{"key":"RWQx","signature":"sig"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(d, update.BetaManifestName)
	err := run(opts{version: "v0.20.4-beta.12.g1a2b3c4", dist: d, deps: "../../release/deps.json", base: betaURL,
		keyNext: keyNext, channel: "beta", commit: "1a2b3c4d5e6f7a8b", out: out})
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	m, err := update.ParseBeta(body, betaURL+"/"+update.BetaManifestName)
	if err != nil {
		t.Fatalf("a beta client refuses it: %v\n%s", err, body)
	}
	if m.Channel != "beta" || m.Commit != "1a2b3c4d5e6f7a8b" || m.KeyNext != nil || m.Version != "v0.20.4-beta.12.g1a2b3c4" {
		t.Fatalf("manifest: %+v", m)
	}
	for _, p := range Products {
		a, f, ok := m.File(p, "linux_amd64")
		sum := sha256.Sum256([]byte(p + " archive"))
		if !ok || a.Version != m.Version || f.SHA256 != hex.EncodeToString(sum[:]) || f.Size != int64(len(p+" archive")) || f.URL != betaURL+"/"+p+"_linux_amd64.tar.gz" {
			t.Fatalf("%s: %+v %+v %v", p, a, f, ok)
		}
	}
	// A release client never takes it: it is refused even if signed.
	if _, _, err := update.VerifyManifest(body, "", nil); err == nil {
		t.Fatal("verified with no key")
	}
}

func TestManifestRefuses(t *testing.T) {
	d := dist(t)
	out := filepath.Join(d, "m.json")
	base := opts{dist: d, deps: "../../release/deps.json", base: betaURL, keyNext: "/nonexistent", out: out}
	for _, c := range []struct {
		name string
		mut  func(*opts)
		want string
	}{
		{"beta without a beta version", func(o *opts) { o.version, o.channel, o.commit = "v0.20.4", "beta", "abc" }, "not a beta version"},
		{"a beta version as a release", func(o *opts) { o.version = "v0.20.4-beta.1.gabc" }, "-channel beta"},
		{"beta without a commit", func(o *opts) { o.version, o.channel = "v0.20.4-beta.1.gabc", "beta" }, "-commit"},
		{"another channel", func(o *opts) { o.version, o.channel = "v0.20.4", "nightly" }, "only beta"},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := base
			c.mut(&o)
			if err := run(o); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
		})
	}
	// A release is as before: no channel, no commit.
	o := base
	o.version = "v0.20.4"
	if err := run(o); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(out)
	if m, err := update.ParseManifest(body); err != nil || m.Channel != "" || m.Commit != "" {
		t.Fatalf("release manifest: %+v %v", m, err)
	}
}
