package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

const (
	rcURL    = "https://github.com/IodeSystems/dun/releases/download/v0.27.0-rc.2"
	finalURL = "https://github.com/IodeSystems/dun/releases/download/v0.27.0"
	rcCommit = "1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b"
)

type signer struct {
	priv ed25519.PrivateKey
	pub  update.PublicKey
}

func newSigner(t *testing.T) signer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var id [8]byte
	_, _ = rand.Read(id[:])
	return signer{priv, update.PublicKey{ID: id, Key: pub}}
}

// keyFile is release/minisign.pub holding s's key.
func (s signer) keyFile(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "minisign.pub")
	if err := os.WriteFile(p, []byte("untrusted comment: test key\n"+s.pub.Line()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// rcRelease is a fake signed rc release, as gh release download leaves it:
// make dist's manifest (this tool's run) for v0.27.0-rc.2 at commit, the
// archives, and the manifest's signature by s.
func rcRelease(t *testing.T, s signer, commit string) string {
	t.Helper()
	d := dist(t)
	out := filepath.Join(d, "dun-manifest.json")
	if err := run(opts{version: "v0.27.0-rc.2", dist: d, deps: "../../release/deps.json", base: rcURL,
		keyNext: filepath.Join(d, "none"), commit: commit, out: out}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	sig := update.Sign(s.priv, s.pub.ID, b, "dun v0.27.0-rc.2 manifest")
	if err := os.WriteFile(out+".minisig", []byte(sig), 0o644); err != nil {
		t.Fatal(err)
	}
	return d
}

func promoteTo(t *testing.T, rc, keys string) (*update.Manifest, string, error) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "dist", "dun-manifest.json")
	m, err := promote(promoteOpts{rcDir: rc, rc: "v0.27.0-rc.2", keys: keys, version: "v0.27.0", commit: rcCommit, base: finalURL, out: out,
		now: time.Now().UTC().Add(time.Minute)})
	return m, out, err
}

// The ok case: the final's manifest names the rc's builds (build tag,
// commit, sha256, size), in the final's folder, and the archives are
// copied beside it byte for byte; the rc's folder is not touched.
func TestPromote(t *testing.T) {
	s := newSigner(t)
	rc := rcRelease(t, s, rcCommit)
	rcBody, _ := os.ReadFile(filepath.Join(rc, "dun-manifest.json"))
	rcm, err := update.ParseManifest(rcBody)
	if err != nil {
		t.Fatal(err)
	}
	m, out, err := promoteTo(t, rc, s.keyFile(t))
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got, err := update.ParseManifest(body)
	if err != nil {
		t.Fatalf("a client refuses it: %v", err)
	}
	if got.Version != "v0.27.0" || m.Version != "v0.27.0" || !got.PublishedAt().After(rcm.PublishedAt()) || got.Summary != rcm.Summary {
		t.Fatalf("final: %+v", got)
	}
	for _, p := range Products {
		ra, fa := rcm.Artifacts[p], got.Artifacts[p]
		if fa.Version != "v0.27.0-rc.2" || fa.Commit != rcCommit || len(fa.Files) != len(ra.Files) {
			t.Fatalf("%s: %+v", p, fa)
		}
		for plat, rf := range ra.Files {
			ff := fa.Files[plat]
			name := p + "_" + plat + ".tar.gz"
			if ff.SHA256 != rf.SHA256 || ff.Size != rf.Size || ff.URL != finalURL+"/"+name {
				t.Fatalf("%s %s: %+v, rc's %+v", p, plat, ff, rf)
			}
			a, _ := os.ReadFile(filepath.Join(rc, name))
			b, _ := os.ReadFile(filepath.Join(filepath.Dir(out), name))
			if string(a) != string(b) {
				t.Fatalf("%s: the copy differs", name)
			}
		}
	}
	for n, a := range rcm.Artifacts { // the tools' entries: the rc's
		if p := n; p != "dun" && p != "dun-acp" && !reflect.DeepEqual(got.Artifacts[n], a) {
			t.Fatalf("%s: %+v, rc's %+v", n, got.Artifacts[n], a)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(rc, "dun-manifest.json")); string(b) != string(rcBody) {
		t.Fatal("the rc's manifest was touched")
	}
}

// A tampered archive, a signature by another key, a signature of other
// bytes, an rc of another final, another commit, and an rc built before
// increment 1 (no commit): refused, and no manifest written.
func TestPromote_Refuses(t *testing.T) {
	s := newSigner(t)
	for _, c := range []struct {
		name, want string
		mut        func(t *testing.T, rc string) (keys string)
	}{
		{"tampered archive", "the rc's signed manifest says", func(t *testing.T, rc string) string {
			if err := os.WriteFile(filepath.Join(rc, "dun-acp_linux_amd64.tar.gz"), []byte("dun-acp archiv3"), 0o644); err != nil {
				t.Fatal(err)
			}
			return s.keyFile(t)
		}},
		{"another key", "signature", func(t *testing.T, rc string) string {
			return newSigner(t).keyFile(t)
		}},
		{"manifest edited after signing", "signature", func(t *testing.T, rc string) string {
			p := filepath.Join(rc, "dun-manifest.json")
			b, _ := os.ReadFile(p)
			if err := os.WriteFile(p, []byte(strings.Replace(string(b), rcCommit, "ffffffff", 1)), 0o644); err != nil {
				t.Fatal(err)
			}
			return s.keyFile(t)
		}},
		{"no signature", "the rc's signature", func(t *testing.T, rc string) string {
			_ = os.Remove(filepath.Join(rc, "dun-manifest.json.minisig"))
			return s.keyFile(t)
		}},
		{"an archive more", "2 dun archives", func(t *testing.T, rc string) string {
			if err := os.WriteFile(filepath.Join(rc, "dun_linux_arm64.tar.gz"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			return s.keyFile(t)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			rc := rcRelease(t, s, rcCommit)
			keys := c.mut(t, rc)
			_, out, err := promoteTo(t, rc, keys)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want %q", err, c.want)
			}
			if _, err := os.Stat(out); err == nil {
				t.Fatal("a manifest was written")
			}
		})
	}
	t.Run("another commit", func(t *testing.T) {
		rc := rcRelease(t, s, "0000000000000000000000000000000000000000")
		if _, _, err := promoteTo(t, rc, s.keyFile(t)); err == nil || !strings.Contains(err.Error(), "not the tag's") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("built before increment 1", func(t *testing.T) {
		rc := rcRelease(t, s, "")
		if _, _, err := promoteTo(t, rc, s.keyFile(t)); !errors.Is(err, errBuiltBefore) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("an rc of another final", func(t *testing.T) {
		rc := rcRelease(t, s, rcCommit)
		out := filepath.Join(t.TempDir(), "dun-manifest.json")
		_, err := promote(promoteOpts{rcDir: rc, rc: "v0.27.0-rc.2", keys: s.keyFile(t), version: "v0.28.0", commit: rcCommit, base: finalURL, out: out})
		if err == nil || !strings.Contains(err.Error(), "not an rc of v0.28.0") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("another rc than the route's", func(t *testing.T) {
		rc := rcRelease(t, s, rcCommit)
		out := filepath.Join(t.TempDir(), "dun-manifest.json")
		_, err := promote(promoteOpts{rcDir: rc, rc: "v0.27.0-rc.3", keys: s.keyFile(t), version: "v0.27.0", commit: rcCommit, base: finalURL, out: out})
		if err == nil || !strings.Contains(err.Error(), "not v0.27.0-rc.3's") {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("into the rc's folder", func(t *testing.T) {
		rc := rcRelease(t, s, rcCommit)
		_, err := promote(promoteOpts{rcDir: rc, rc: "v0.27.0-rc.2", keys: s.keyFile(t), version: "v0.27.0", commit: rcCommit, base: finalURL,
			out: filepath.Join(rc, "dun-manifest.json")})
		if err == nil || !strings.Contains(err.Error(), "the rc's folder") {
			t.Fatalf("err %v", err)
		}
	})
}
