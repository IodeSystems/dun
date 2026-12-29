package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/update"
)

const unstableURL = "https://github.com/IodeSystems/dun/releases/download/unstable"

// dist is a make dist-unstable folder: fake archives for linux_amd64.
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

// A dry run of what ci.yml's unstable job writes: the unstable manifest, as
// an unstable client reads it (update.ParseUnstable), each archive's sha256 and size and its
// URL beside the manifest; no key_next though one is there.
func TestUnstableManifest(t *testing.T) {
	d := dist(t)
	keyNext := filepath.Join(t.TempDir(), "key_next.json")
	if err := os.WriteFile(keyNext, []byte(`{"key":"RWQx","signature":"sig"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(d, update.UnstableManifestName)
	err := run(opts{version: "v0.20.4-dev.12.g1a2b3c4", dist: d, deps: "../../release/deps.json", base: unstableURL,
		keyNext: keyNext, channel: "unstable", commit: "1a2b3c4d5e6f7a8b", out: out})
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	m, err := update.ParseUnstable(body, unstableURL+"/"+update.UnstableManifestName)
	if err != nil {
		t.Fatalf("an unstable client refuses it: %v\n%s", err, body)
	}
	if m.Channel != "unstable" || m.Commit != "1a2b3c4d5e6f7a8b" || m.KeyNext != nil || m.Version != "v0.20.4-dev.12.g1a2b3c4" {
		t.Fatalf("manifest: %+v", m)
	}
	for _, p := range Products {
		a, f, ok := m.File(p, "linux_amd64")
		sum := sha256.Sum256([]byte(p + " archive"))
		if !ok || a.Version != m.Version || f.SHA256 != hex.EncodeToString(sum[:]) || f.Size != int64(len(p+" archive")) || f.URL != unstableURL+"/"+p+"_linux_amd64.tar.gz" {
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
	base := opts{dist: d, deps: "../../release/deps.json", base: unstableURL, keyNext: "/nonexistent", out: out}
	for _, c := range []struct {
		name string
		mut  func(*opts)
		want string
	}{
		{"unstable without a dev version", func(o *opts) { o.version, o.channel, o.commit = "v0.20.4", "unstable", "abc" }, "not a dev version"},
		{"a dev version as a release", func(o *opts) { o.version = "v0.20.4-dev.1.gabc" }, "-channel unstable"},
		{"an rc's dev version as a release", func(o *opts) { o.version = "v0.26.0-rc.2.dev.1.gabc" }, "-channel unstable"},
		{"an rc as unstable", func(o *opts) { o.version, o.channel, o.commit = "v0.26.0-rc.2", "unstable", "abc" }, "not a dev version"},
		{"unstable without a commit", func(o *opts) { o.version, o.channel = "v0.20.4-dev.1.gabc", "unstable" }, "-commit"},
		{"another channel", func(o *opts) { o.version, o.channel = "v0.20.4", "nightly" }, "only unstable"},
		{"an rc is a release", func(o *opts) { o.version, o.channel = "v0.20.4-rc.1", "beta" }, "only unstable"},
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

// make dist passes -commit: each of dun's and dun-acp's artifacts names it
// beside its build tag (docs/notes/build-once-promote.md); the top stays a
// release's (no channel, no commit), and the tools' entries are as pinned.
func TestReleaseManifest_Commit(t *testing.T) {
	d := dist(t)
	out := filepath.Join(d, "dun-manifest.json")
	if err := run(opts{version: "v0.27.0-rc.2", dist: d, deps: "../../release/deps.json", base: "https://example.com/v0.27.0-rc.2",
		keyNext: "/nonexistent", commit: "1a2b3c4d5e6f7a8b", out: out}); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(out)
	m, err := update.ParseManifest(body)
	if err != nil || m.Channel != "" || m.Commit != "" || m.Version != "v0.27.0-rc.2" {
		t.Fatalf("manifest: %+v %v", m, err)
	}
	for _, p := range Products {
		if a := m.Artifacts[p]; a.Version != "v0.27.0-rc.2" || a.Commit != "1a2b3c4d5e6f7a8b" {
			t.Fatalf("%s: %+v", p, a)
		}
	}
	for name, a := range m.Artifacts {
		if !slices.Contains(Products, name) && a.Commit != "" {
			t.Fatalf("the tool %s names a commit: %+v", name, a)
		}
	}
}
