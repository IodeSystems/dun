package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/dun/internal/update/updatetest"
)

func withUpdateWorld(t *testing.T, release bool, o update.Origin, exe string, nu func(string) (*update.Updater, error), dund *[]string) {
	t.Helper()
	ir, or, ex, nw, ad, ver := updIsRelease, updOrigin, updExe, updNewUpdater, updAskDund, buildinfo.Version
	t.Cleanup(func() {
		updIsRelease, updOrigin, updExe, updNewUpdater, updAskDund, buildinfo.Version = ir, or, ex, nw, ad, ver
	})
	updIsRelease = func() bool { return release }
	updOrigin = func() update.Origin { return o }
	updExe = func() (string, error) { return exe, nil }
	updNewUpdater = nu
	updAskDund = func(exe, v string) bool { *dund = append(*dund, exe+" "+v); return true }
	buildinfo.Version = "v0.20.0"
}

func runUpdate(args ...string) (int, updateResult, string) {
	var out, errb bytes.Buffer
	code := updateCmd(args, &out, &errb)
	var r updateResult
	_ = json.Unmarshal(out.Bytes(), &r)
	return code, r, out.String() + errb.String()
}

// dun update on a release build: the newest signed release over this
// binary, now; dund asked to move to it.
func TestUpdateCmd_Release(t *testing.T) {
	srv := updatetest.NewServer()
	defer srv.Close()
	key := updatetest.NewKey()
	exe := filepath.Join(t.TempDir(), "dun")
	_ = os.WriteFile(exe, []byte("old dun"), 0o755)
	home := t.TempDir()
	nu := func(target string) (*update.Updater, error) {
		return &update.Updater{ManifestURL: srv.ManifestURL(), Keys: []update.PublicKey{key.Pub}, Current: buildinfo.Version, Exe: target,
			Home: home, Platform: "linux_amd64", Fetch: &update.Fetcher{AllowHTTP: true}}, nil
	}
	var dund []string
	withUpdateWorld(t, true, update.Origin{Kind: update.Release}, exe, nu, &dund)

	updatetest.Release{Version: "v0.20.0", Binaries: map[string][]byte{"dun": []byte("old dun")}}.Publish(srv, key)
	if code, r, out := runUpdate("--json"); code != 0 || r.Updated || r.Current != "v0.20.0" || r.Latest != "v0.20.0" {
		t.Fatalf("nothing newer: %d %s", code, out)
	}
	updatetest.Release{Version: "v0.21.0", Binaries: map[string][]byte{"dun": []byte("new dun")}}.Publish(srv, key)
	if code, r, out := runUpdate("--check", "--json"); code != 0 || !r.Available || r.Latest != "v0.21.0" || r.Updated {
		t.Fatalf("check: %d %s", code, out)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old dun" {
		t.Fatal("--check installed")
	}
	code, r, out := runUpdate("--json")
	if code != 0 || !r.Updated || r.To != "v0.21.0" || r.Path != exe || !r.Dund || !strings.Contains(r.Note, "running sessions keep") {
		t.Fatalf("update: %d %s", code, out)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new dun" {
		t.Fatalf("exe: %q", b)
	}
	if len(dund) != 1 || dund[0] != exe+" v0.21.0" {
		t.Fatalf("dund asked: %v", dund)
	}

	// Another key's release: refused, nothing installed.
	other := updatetest.NewKey()
	updatetest.Release{Version: "v0.22.0", Binaries: map[string][]byte{"dun": []byte("evil")}}.Publish(srv, other)
	buildinfo.Version = "v0.21.0"
	if code, r, out := runUpdate("--json"); code != 1 || r.Updated || r.Error == "" {
		t.Fatalf("bad key: %d %s", code, out)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new dun" {
		t.Fatalf("installed anyway: %q", b)
	}
}

// Any other build installs nothing and says how it updates.
func TestUpdateCmd_NotRelease(t *testing.T) {
	var dund []string
	nu := func(string) (*update.Updater, error) { t.Fatal("no updater for a non-release"); return nil, nil }
	for _, c := range []struct {
		o    update.Origin
		want string
	}{
		{update.Origin{Kind: update.GoInstall, Module: "github.com/iodesystems/dun"}, "go install github.com/iodesystems/dun/cmd/dun@latest"},
		{update.Origin{Kind: update.Checkout, SrcDir: "/src/dun"}, "make install in /src/dun"},
		{update.Origin{Kind: update.GoBuild}, "the way it was installed"},
	} {
		withUpdateWorld(t, false, c.o, "/x/dun", nu, &dund)
		code, r, out := runUpdate("--json")
		if code != 3 || r.Updated || !strings.Contains(r.How, c.want) {
			t.Errorf("%s: %d %s", c.o.Kind, code, out)
		}
	}
	if code, _, _ := runUpdate("--bogus"); code != 2 {
		t.Errorf("usage: %d", code)
	}
}

// putUnstable serves an unsigned unstable build of dun for plat beside
// the unstable manifest, as ci.yml's unstable job does; it returns the
// manifest's URL.
func putUnstable(srv *updatetest.Server, version, plat string, bin []byte) string {
	tb := updatetest.Tarball(map[string][]byte{"dun": bin, "LICENSE": []byte("MIT")})
	url := srv.Put("/download/unstable/dun_"+plat+".tar.gz", tb)
	h := sha256.Sum256(tb)
	m := update.Manifest{Schema: update.Schema, Version: version, Channel: update.ChannelUnstable, Published: "2026-12-17T00:00:00Z",
		Artifacts: map[string]update.Artifact{"dun": {Version: version, Files: map[string]update.File{plat: {URL: url, SHA256: hex.EncodeToString(h[:]), Size: int64(len(tb))}}}}}
	b, _ := json.Marshal(m)
	return srv.Put("/download/unstable/"+update.UnstableManifestName, b)
}

// dun update --channel, three ways: unstable records the channel and
// installs the unstable build, refused (nothing recorded) where there is
// none; beta installs the newest signed rc, though lower than the unstable
// build; release goes back to the newest signed release, lower than the rc.
func TestUpdateCmd_Channel(t *testing.T) {
	srv := updatetest.NewServer()
	defer srv.Close()
	key := updatetest.NewKey()
	exe := filepath.Join(t.TempDir(), "dun")
	_ = os.WriteFile(exe, []byte("old dun"), 0o755)
	home := t.TempDir()
	const unst, rc = "v0.21.1-dev.7.g1a2b3c4", "v0.21.0-rc.2"
	unstURL := putUnstable(srv, unst, "linux_amd64", []byte("unstable dun"))
	rcURL := updatetest.Release{Version: rc, Platform: "darwin_arm64", Binaries: map[string][]byte{"dun": []byte("rc dun")}}.PublishRC(srv, key)
	plat := "darwin_arm64"
	nu := func(target string) (*update.Updater, error) {
		return &update.Updater{ManifestURL: srv.ManifestURL(), Keys: []update.PublicKey{key.Pub}, Current: buildinfo.Version, Exe: target,
			Home: home, Platform: plat, Fetch: &update.Fetcher{AllowHTTP: true}, RCURL: rcURL, UnstableURL: unstURL}, nil
	}
	var dund []string
	withUpdateWorld(t, true, update.Origin{Kind: update.Release}, exe, nu, &dund)
	iu := updIsUnstable
	t.Cleanup(func() { updIsUnstable = iu })
	updatetest.Release{Version: "v0.20.0", Platform: "darwin_arm64", Binaries: map[string][]byte{"dun": []byte("old dun")}}.Publish(srv, key)

	// No unstable build for this platform: refused, the channel not recorded.
	if code, r, out := runUpdate("--channel", "unstable", "--json"); code != 1 || !strings.Contains(r.Error, "no unstable build for darwin/arm64") || r.Updated {
		t.Fatalf("darwin: %d %s", code, out)
	}
	if update.ChannelOf(home, "v0.20.0") != update.ChannelRelease {
		t.Fatal("the refused channel was recorded")
	}
	if code, _, out := runUpdate("--channel", "bogus"); code != 2 {
		t.Fatalf("bogus: %d %s", code, out)
	}

	// Beta, on darwin too: the signed rc.
	code, r, out := runUpdate("--channel", "beta", "--json")
	if code != 0 || !r.Updated || r.To != rc || r.Channel != update.ChannelBeta || update.ChannelOf(home, "v0.20.0") != update.ChannelBeta {
		t.Fatalf("to beta: %d %s", code, out)
	}
	if b, _ := os.ReadFile(exe); string(b) != "rc dun" {
		t.Fatalf("exe: %q", b)
	}
	buildinfo.Version = rc
	if code, _, out := runUpdate(); code != 0 || !strings.Contains(out, "is the newest beta") {
		t.Fatalf("beta, current, said: %d %s", code, out)
	}

	// On linux/amd64: recorded, and the unstable build installed.
	plat = "linux_amd64"
	code, r, out = runUpdate("--channel=dev", "--json") // dev: unstable's new name
	if code != 0 || !r.Updated || r.To != unst || r.Channel != update.ChannelUnstable {
		t.Fatalf("to unstable: %d %s", code, out)
	}
	if update.ChannelOf(home, rc) != update.ChannelUnstable {
		t.Fatal("channel unstable not recorded")
	}
	if b, _ := os.ReadFile(exe); string(b) != "unstable dun" {
		t.Fatalf("exe: %q", b)
	}
	// Now the unstable build: a plain dun update follows unstable, and is current.
	buildinfo.Version = unst
	updIsRelease, updIsUnstable = func() bool { return false }, func() bool { return true }
	if code, r, out := runUpdate("--json"); code != 0 || r.Updated || r.Channel != update.ChannelUnstable {
		t.Fatalf("unstable, current: %d %s", code, out)
	}
	if code, _, out := runUpdate(); code != 0 || !strings.Contains(out, "is the newest unstable build") {
		t.Fatalf("unstable, current, said: %d %s", code, out)
	}
	// Back to release: the newest signed release, though lower.
	plat = "darwin_arm64"
	code, r, out = runUpdate("--channel", "release", "--json")
	if code != 0 || !r.Updated || r.To != "v0.20.0" || r.Channel != update.ChannelRelease || update.ChannelOf(home, unst) != update.ChannelRelease {
		t.Fatalf("back to release: %d %s", code, out)
	}
	if b, _ := os.ReadFile(exe); string(b) != "old dun" {
		t.Fatalf("exe: %q", b)
	}
}

// dun update on a final that ships this rc's bytes (docs/notes/build-once-promote.md):
// the channel by the release name, and the same build renamed, nothing
// downloaded.
func TestUpdateCmd_Promoted(t *testing.T) {
	srv := updatetest.NewServer()
	defer srv.Close()
	key := updatetest.NewKey()
	exe := filepath.Join(t.TempDir(), "dun")
	_ = os.WriteFile(exe, []byte("rc.2 dun"), 0o755)
	home := t.TempDir()
	nu := func(target string) (*update.Updater, error) {
		return &update.Updater{ManifestURL: srv.ManifestURL(), Keys: []update.PublicKey{key.Pub}, Current: buildinfo.Version, Exe: target,
			Home: home, Platform: "linux_amd64", Fetch: &update.Fetcher{AllowHTTP: true}, RCURL: srv.URL + updatetest.RCPath}, nil
	}
	var dund []string
	withUpdateWorld(t, true, update.Origin{Kind: update.Release}, exe, nu, &dund)
	buildinfo.Version = "v0.27.0-rc.2"
	rel := updatetest.Release{Version: "v0.27.0", Binaries: map[string][]byte{"dun": []byte("rc.2 dun")}, Versions: map[string]string{"dun": "v0.27.0-rc.2"}}
	rel.Publish(srv, key)
	rel.PublishRC(srv, key)

	// No record, no channel: an rc's build follows beta, whose newest is
	// the final; renamed, nothing downloaded.
	code, r, out := runUpdate("--json")
	if code != 0 || r.Updated || r.Channel != update.ChannelBeta || r.Named != "v0.27.0" || r.Release != "v0.27.0" {
		t.Fatalf("renamed: %d %s", code, out)
	}
	if srv.Hits("/v0.27.0/dun_linux_amd64.tar.gz") != 0 {
		t.Fatal("a rename downloaded the archive")
	}
	// Named: the channel is the release's now.
	code, r, out = runUpdate("--json")
	if code != 0 || r.Updated || r.Channel != update.ChannelRelease || r.Named != "" || r.Release != "v0.27.0" || r.Current != "v0.27.0-rc.2" {
		t.Fatalf("again: %d %s", code, out)
	}
	if b, _ := os.ReadFile(exe); string(b) != "rc.2 dun" {
		t.Fatalf("exe: %q", b)
	}
	if len(dund) != 0 {
		t.Fatalf("dund asked: %v", dund)
	}
}
