package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

const base = "https://github.com/IodeSystems/dun/releases/download/v0.27.0"

// draft is a draft's assets: one archive per product holding content, the
// notices, and a manifest for v0.27.0 whose dun and dun-acp are built as
// build at commit.
func draft(t *testing.T, build, commit, content string) string {
	t.Helper()
	d := t.TempDir()
	db, err := os.ReadFile("../../release/deps.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := update.ParseManifest(db)
	if err != nil {
		t.Fatal(err)
	}
	m.Version, m.Published = "v0.27.0", time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	for _, p := range products {
		name := p + "_linux_amd64.tar.gz"
		body := []byte(p + " " + content)
		if err := os.WriteFile(filepath.Join(d, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		m.Artifacts[p] = update.Artifact{Version: build, Commit: commit, Files: map[string]update.File{
			"linux_amd64": {URL: base + "/" + name, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}}}
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	write(t, filepath.Join(d, "dun-manifest.json"), b)
	write(t, filepath.Join(d, "THIRD_PARTY_NOTICES.md"), []byte("notices\n"))
	return d
}

func write(t *testing.T, p string, b []byte) {
	t.Helper()
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

type key struct {
	priv ed25519.PrivateKey
	pub  update.PublicKey
}

func newKey(t *testing.T) key {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	return key{priv, update.PublicKey{ID: id, Key: pub}}
}

func (k key) file(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "minisign.pub")
	write(t, p, []byte("untrusted comment: test\n"+k.pub.Line()+"\n"))
	return p
}

// rcRelease is the rc's published release, as sign-release.sh downloads it:
// the manifest of the rc's own run (from's builds, the rc's version and
// folder), signed by k, and the notices.
func rcRelease(t *testing.T, k key, from string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(from, "dun-manifest.json"))
	m, err := update.ParseManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	m.Version = m.Artifacts["dun"].Version
	for n, a := range m.Artifacts {
		for plat, f := range a.Files {
			f.URL = strings.Replace(f.URL, "/v0.27.0/", "/"+m.Version+"/", 1)
			a.Files[plat] = f
		}
		m.Artifacts[n] = a
	}
	body, _ := json.MarshalIndent(m, "", "  ")
	d := t.TempDir()
	write(t, filepath.Join(d, "dun-manifest.json"), body)
	write(t, filepath.Join(d, "dun-manifest.json.minisig"), []byte(update.Sign(k.priv, k.pub.ID, body, "dun "+m.Version+" manifest")))
	write(t, filepath.Join(d, "THIRD_PARTY_NOTICES.md"), []byte("notices\n"))
	return d
}

// A final built at its tag passes. A promoted final (its rc's builds)
// passes only with the tag's commit and the rc's signed release, and only
// when every archive and the notices are the rc's: a draft whose archives
// were swapped (its manifest rewritten to match) is refused.
func TestCheckDraft_Promoted(t *testing.T) {
	k := newKey(t)
	keys := k.file(t)
	check := func(dir, commit, rc string) error {
		return checkDraft("v0.27.0", commit, rc, dir, "../../release/deps.json", keys, base)
	}
	if err := check(draft(t, "v0.27.0", "c27", "archive"), "", ""); err != nil {
		t.Fatalf("built at its tag: %v", err)
	}
	ok := draft(t, "v0.27.0-rc.2", "c27", "archive")
	rc := rcRelease(t, k, ok)
	if err := check(ok, "c27", rc); err != nil {
		t.Fatalf("promoted: %v", err)
	}
	for _, c := range []struct{ name, dir, commit string }{
		{"no commit given", ok, ""},
		{"another commit", ok, "other"},
		{"another line's rc", draft(t, "v0.26.0-rc.2", "c27", "archive"), "c27"},
		{"an rc with no commit", draft(t, "v0.27.0-rc.2", "", "archive"), "c27"},
	} {
		if err := check(c.dir, c.commit, rc); err == nil || !strings.Contains(err.Error(), "nor an rc of it") {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	tampered := draft(t, "v0.27.0-rc.2", "c27", "archive, swapped")
	notices := draft(t, "v0.27.0-rc.2", "c27", "archive")
	write(t, filepath.Join(notices, "THIRD_PARTY_NOTICES.md"), []byte("other notices\n"))
	for _, c := range []struct{ name, dir, rc, want string }{
		{"no -rc", ok, "", "(-rc)"},
		{"archives swapped, the draft's manifest to match", tampered, rc, "the rc's signed manifest says"},
		{"the rc signed by another key", ok, rcRelease(t, newKey(t), ok), "signature"},
		{"the notices not the rc's", notices, rc, "THIRD_PARTY_NOTICES.md"},
	} {
		if err := check(c.dir, "c27", c.rc); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if err := check(draft(t, "v0.27.0", "c27", "archive"), "c27", rc); err == nil || !strings.Contains(err.Error(), "-rc given") {
		t.Errorf("-rc on a final built at its tag: %v", err)
	}
}
