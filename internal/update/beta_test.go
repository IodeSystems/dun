package update

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const betaPath = "/download/beta/" + BetaManifestName

// betaRelease publishes an unsigned beta (as ci.yml's beta job does): the
// archives beside the manifest, in the rolling release's folder.
func betaRelease(t *testing.T, srv *server, version string, published time.Time, mut func(*Manifest)) []byte {
	t.Helper()
	dunTB := tarball(t, map[string]string{"dun": "dun " + version})
	acpTB := tarball(t, map[string]string{"dun-acp": "dun-acp " + version})
	dunURL := srv.put("/download/beta/dun_linux_amd64.tar.gz", dunTB)
	acpURL := srv.put("/download/beta/dun-acp_linux_amd64.tar.gz", acpTB)
	m := Manifest{Schema: Schema, Version: version, Channel: ChannelBeta, Commit: "1a2b3c4d5e6f",
		Published: published.UTC().Format(time.RFC3339), Artifacts: map[string]Artifact{
			"dun":     {Version: version, Files: map[string]File{"linux_amd64": fileFor(dunURL, dunTB)}},
			"dun-acp": {Version: version, Files: map[string]File{"linux_amd64": fileFor(acpURL, acpTB)}},
		}}
	if mut != nil {
		mut(&m)
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	srv.put(betaPath, b)
	return b
}

var betaDay = time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)

// betaSetup is a dun-acp at current, following channel, with a beta URL.
func betaSetup(t *testing.T, current, channel string) (*server, testKey, *Updater) {
	srv, key, u := acpSetup(t)
	if err := os.WriteFile(u.Exe, []byte("dun-acp "+current), 0o755); err != nil {
		t.Fatal(err)
	}
	u.Current, u.Channel, u.BetaURL = current, channel, srv.URL+betaPath
	return srv, key, u
}

func exeIs(t *testing.T, u *Updater, want string) {
	t.Helper()
	if b, _ := os.ReadFile(u.Exe); string(b) != want {
		t.Fatalf("exe is %q, want %q", b, want)
	}
}

func TestChannelOf(t *testing.T) {
	home := t.TempDir()
	if c := ChannelOf(home, "release"); c != ChannelRelease {
		t.Fatalf("a release build with no state: %q", c)
	}
	if c := ChannelOf(home, "beta"); c != ChannelBeta {
		t.Fatalf("a beta build with no state: %q", c)
	}
	if c := ChannelOf(home, ""); c != ChannelRelease {
		t.Fatalf("a development build with no state: %q", c)
	}
	if err := SetChannel(home, "nightly"); err == nil {
		t.Fatal("an unknown channel was set")
	}
	if err := SetChannel(home, ChannelBeta); err != nil {
		t.Fatal(err)
	}
	if c := ChannelOf(home, "release"); c != ChannelBeta {
		t.Fatalf("the persisted channel is not followed: %q", c)
	}
	// The rest of the state is kept, and survives an update's save.
	st := LoadState(StateFile(home))
	st.Version = "v0.20.3"
	if err := saveState(StateFile(home), st); err != nil {
		t.Fatal(err)
	}
	if err := SetChannel(home, ChannelRelease); err != nil {
		t.Fatal(err)
	}
	if st := LoadState(StateFile(home)); st.Channel != ChannelRelease || st.Version != "v0.20.3" {
		t.Fatalf("state after switching back: %+v", st)
	}
	if c := ChannelOf(home, "beta"); c != ChannelRelease {
		t.Fatalf("a beta build switched to release: %q", c)
	}
}

func TestIsBetaAndCompare(t *testing.T) {
	for v, want := range map[string]bool{
		"v0.20.4-beta.12.g1a2b3c4": true, "v0.20.4-beta": true, "v0.20.4": false,
		"v0.20.4-rc.1": false, "v0.20.4-betamax": false, "dev": false,
	} {
		if IsBeta(v) != want {
			t.Errorf("IsBeta(%q) = %v", v, !want)
		}
	}
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"v0.20.4-beta.9.gaaaaaaa", "v0.20.4-beta.10.g0000000", -1},
		{"v0.20.4-beta.10", "v0.20.4-beta.10.g1", -1},
		{"v0.20.4-beta.12.gabc", "v0.20.4", -1},
		{"v0.20.4-beta.12.gabc", "v0.20.3", 1},
		{"v0.20.5-beta.1.gabc", "v0.20.4-beta.99.gabc", 1},
		{"v1.0.0-alpha.1", "v1.0.0-alpha.beta", -1},
		{"v1.0.0-rc1", "v1.0.0-rc2", -1},
	} {
		a, _ := ParseVersion(c.a)
		b, _ := ParseVersion(c.b)
		if got := a.Compare(b); got != c.want {
			t.Errorf("%s vs %s = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := b.Compare(a); got != -c.want {
			t.Errorf("%s vs %s = %d, want %d", c.b, c.a, got, -c.want)
		}
	}
}

// A beta installs from the beta URL with no signature, its archive's sha256
// and size checked; the release's record is left alone.
func TestUpdater_Beta(t *testing.T) {
	srv, key, u := betaSetup(t, "v0.20.3", ChannelBeta)
	acpRelease(t, srv, key, "v0.20.3", nil) // the release, which channel beta does not read
	betaRelease(t, srv, "v0.20.4-beta.7.g1a2b3c4", betaDay, nil)
	if v, newer, err := u.Available(context.Background()); err != nil || v != "v0.20.4-beta.7.g1a2b3c4" || !newer {
		t.Fatalf("available: %s %v %v", v, newer, err)
	}
	res, err := u.RunNow(context.Background())
	if err != nil || !res.Staged || res.To != "v0.20.4-beta.7.g1a2b3c4" {
		t.Fatalf("%+v %v", res, err)
	}
	exeIs(t, u, "dun-acp v0.20.4-beta.7.g1a2b3c4")
	if srv.hits["/latest/dun-manifest.json"] != 0 || srv.hits["/latest/dun-manifest.json.minisig"] != 0 {
		t.Fatalf("channel beta read the release manifest: %v", srv.hits)
	}
	st := LoadState(StateFile(u.Home))
	if st.BetaVersion != "v0.20.4-beta.7.g1a2b3c4" || st.Version != "" {
		t.Fatalf("state: %+v (a beta must not be recorded as a release seen)", st)
	}
	// The next beta, and nothing for the same one again.
	u.Current = res.To
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged {
		t.Fatalf("the same beta again: %+v %v", res, err)
	}
	betaRelease(t, srv, "v0.20.4-beta.10.g9f8e7d6", betaDay.Add(time.Hour), nil)
	if res, err := u.RunNow(context.Background()); err != nil || res.To != "v0.20.4-beta.10.g9f8e7d6" {
		t.Fatalf("beta.10 after beta.7: %+v %v", res, err)
	}
	exeIs(t, u, "dun-acp v0.20.4-beta.10.g9f8e7d6")
}

func TestUpdater_BetaRefuses(t *testing.T) {
	for _, c := range []struct {
		name, version string
		mut           func(*Manifest)
		want          string
	}{
		{name: "not marked beta", version: "v0.20.4-beta.7.gabc", mut: func(m *Manifest) { m.Channel = "" }, want: "not beta"},
		{name: "a release version", version: "v0.20.4", want: "not a beta's"},
		{name: "an archive elsewhere", version: "v0.20.4-beta.7.gabc", mut: func(m *Manifest) {
			a := m.Artifacts["dun-acp"]
			f := a.Files["linux_amd64"]
			f.URL = strings.Replace(f.URL, "/download/beta/", "/download/other/", 1)
			a.Files["linux_amd64"] = f
		}, want: "not beside the manifest"},
		{name: "wrong sha256", version: "v0.20.4-beta.7.gabc", mut: func(m *Manifest) {
			a := m.Artifacts["dun-acp"]
			f := a.Files["linux_amd64"]
			f.SHA256 = strings.Repeat("cd", 32)
			a.Files["linux_amd64"] = f
		}, want: "sha256"},
		{name: "wrong size", version: "v0.20.4-beta.7.gabc", mut: func(m *Manifest) {
			a := m.Artifacts["dun-acp"]
			f := a.Files["linux_amd64"]
			f.Size--
			a.Files["linux_amd64"] = f
		}, want: "bytes, the manifest says"},
		{name: "another product", version: "v0.20.4-beta.7.gabc", mut: func(m *Manifest) { m.Product = "para" }, want: "product"},
		{name: "older than this beta", version: "v0.20.4-beta.2.gabc", want: "a downgrade is refused"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, _, u := betaSetup(t, "v0.20.4-beta.5.g0000000", ChannelBeta)
			betaRelease(t, srv, c.version, betaDay, c.mut)
			_, err := u.RunNow(context.Background())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
			exeIs(t, u, "dun-acp v0.20.4-beta.5.g0000000")
		})
	}
	// A beta older than one seen before is refused (the record is the beta's).
	srv, _, u := betaSetup(t, "v0.20.3", ChannelBeta)
	betaRelease(t, srv, "v0.20.4-beta.9.gabc", betaDay, nil)
	if _, err := u.RunNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	u.Current = "v0.20.3"
	betaRelease(t, srv, "v0.20.4-beta.8.gabc", betaDay, nil)
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "seen before") {
		t.Fatalf("an older beta: %v", err)
	}
	// No beta URL in the build: no beta.
	srv, _, u = betaSetup(t, "v0.20.3", ChannelBeta)
	betaRelease(t, srv, "v0.20.4-beta.9.gabc", betaDay, nil)
	u.BetaURL = ""
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "no beta channel") {
		t.Fatalf("no beta URL: %v", err)
	}
}

// A release client never reads the beta URL, and refuses a manifest marked
// beta at the release URL even when it is signed.
func TestUpdater_ReleaseIgnoresBeta(t *testing.T) {
	srv, key, u := betaSetup(t, "v0.20.3", ChannelRelease)
	acpRelease(t, srv, key, "v0.20.3", nil)
	betaRelease(t, srv, "v0.20.4-beta.7.gabc", betaDay, nil)
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged {
		t.Fatalf("%+v %v", res, err)
	}
	if v, newer, err := u.Available(context.Background()); err != nil || v != "v0.20.3" || newer {
		t.Fatalf("available: %s %v %v", v, newer, err)
	}
	u.Channel = "" // the default is release too
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged {
		t.Fatalf("%+v %v", res, err)
	}
	if n := srv.hits[betaPath]; n != 0 {
		t.Fatalf("a release client fetched the beta manifest %d times", n)
	}
	exeIs(t, u, "dun-acp v0.20.3")
	// A beta signed with the release key and put at the release URL.
	acpRelease(t, srv, key, "v0.20.4-beta.7.gabc", func(m *Manifest) { m.Channel = ChannelBeta })
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "not a release") {
		t.Fatalf("a signed beta at the release URL: %v", err)
	}
	exeIs(t, u, "dun-acp v0.20.3")
}

// --channel release on a beta build installs the newest release, though its
// version is lower; a release build refuses the same as a downgrade.
func TestUpdater_LeavingBeta(t *testing.T) {
	srv, key, u := betaSetup(t, "v0.20.4-beta.12.g1a2b3c4", ChannelBeta)
	betaRelease(t, srv, "v0.20.4-beta.12.g1a2b3c4", betaDay, nil)
	if _, err := u.RunNow(context.Background()); err != nil { // the beta seen
		t.Fatal(err)
	}
	acpRelease(t, srv, key, "v0.20.3", nil)
	u.Channel = ChannelRelease
	if v, newer, err := u.Available(context.Background()); err != nil || v != "v0.20.3" || !newer {
		t.Fatalf("available leaving beta: %s %v %v", v, newer, err)
	}
	res, err := u.RunNow(context.Background())
	if err != nil || !res.Staged || res.To != "v0.20.3" {
		t.Fatalf("leaving beta: %+v %v", res, err)
	}
	exeIs(t, u, "dun-acp v0.20.3")
	// Now a release build: the beta's higher version never pulls it back.
	u.Current = "v0.20.3"
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged {
		t.Fatalf("after leaving: %+v %v", res, err)
	}
	if n := srv.hits[betaPath]; n != 1 {
		t.Fatalf("the beta manifest fetched %d times (once, on channel beta)", n)
	}
	// A release build is never downgraded by the same path.
	srv, key, u = betaSetup(t, "v0.20.4", ChannelRelease)
	acpRelease(t, srv, key, "v0.20.3", nil)
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "older than this build") {
		t.Fatalf("a release downgraded: %v", err)
	}
	exeIs(t, u, "dun-acp v0.20.4")
}

// The managed dun (InstallNew) follows the channel too, and leaves beta.
func TestInstallNew_Beta(t *testing.T) {
	srv, key, u := betaSetup(t, "", ChannelBeta)
	u.Artifact, u.KeepPrevious = "dun", false
	dir := t.TempDir()
	dst := func(v string) string { return filepath.Join(dir, v, "dun") }
	betaRelease(t, srv, "v0.20.4-beta.7.g1a2b3c4", betaDay, nil)
	res, err := u.InstallNew(context.Background(), dst)
	if err != nil || res.To != "v0.20.4-beta.7.g1a2b3c4" {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(dst(res.To)); string(b) != "dun v0.20.4-beta.7.g1a2b3c4" {
		t.Fatalf("installed %q", b)
	}
	acpRelease(t, srv, key, "v0.20.3", nil)
	u.Channel, u.Current = ChannelRelease, res.To
	if res, err := u.InstallNew(context.Background(), dst); err != nil || res.To != "v0.20.3" {
		t.Fatalf("leaving beta: %+v %v", res, err)
	}
}

// A switch to beta asks first whether the beta has a build here.
func TestCheckBeta(t *testing.T) {
	srv, _, _, _ := setup(t)
	betaRelease(t, srv, "v0.20.4-beta.9.gabc", betaDay, nil) // linux_amd64 only
	ctx := context.Background()
	if err := CheckBeta(ctx, fetch, srv.URL+betaPath, "dun", "linux_amd64"); err != nil {
		t.Fatalf("linux: %v", err)
	}
	if err := CheckBeta(ctx, fetch, srv.URL+betaPath, "dun-acp", "darwin_arm64"); err == nil || err.Error() != "no beta build for darwin/arm64" {
		t.Fatalf("darwin: %v", err)
	}
	if err := CheckBeta(ctx, fetch, "", "dun", "linux_amd64"); err == nil {
		t.Fatal("no beta URL")
	}
}
