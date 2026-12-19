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

const (
	unstablePath = "/download/" + UnstableTag + "/" + UnstableManifestName
	legacyPath   = "/download/" + legacyUnstableTag + "/" + legacyUnstableName
	rcPath       = "/download/beta-channel/dun-manifest.json"
)

// unstableAt publishes an unsigned manifest at path (as ci.yml's unstable
// job does): the archives beside it, in the rolling release's folder, the
// manifest saying channel.
func unstableAt(t *testing.T, srv *server, path, channel, version string, published time.Time, mut func(*Manifest)) []byte {
	t.Helper()
	dir := path[:strings.LastIndex(path, "/")+1]
	dunTB := tarball(t, map[string]string{"dun": "dun " + version})
	acpTB := tarball(t, map[string]string{"dun-acp": "dun-acp " + version})
	dunURL := srv.put(dir+"dun_linux_amd64.tar.gz", dunTB)
	acpURL := srv.put(dir+"dun-acp_linux_amd64.tar.gz", acpTB)
	m := Manifest{Schema: Schema, Version: version, Channel: channel, Commit: "1a2b3c4d5e6f",
		Published: published.UTC().Format(time.RFC3339), Artifacts: map[string]Artifact{
			"dun":     {Version: version, Files: map[string]File{"linux_amd64": fileFor(dunURL, dunTB)}},
			"dun-acp": {Version: version, Files: map[string]File{"linux_amd64": fileFor(acpURL, acpTB)}},
		}}
	if mut != nil {
		mut(&m)
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	srv.put(path, b)
	return b
}

func unstableRelease(t *testing.T, srv *server, version string, published time.Time, mut func(*Manifest)) []byte {
	t.Helper()
	return unstableAt(t, srv, unstablePath, ChannelUnstable, version, published, mut)
}

// rcRelease signs a release (an rc's, or the final newer than every rc) and
// puts its manifest on the beta channel's rolling release, as
// sign-release.sh does; the archives stay in the version's own folder.
func rcRelease(t *testing.T, srv *server, key testKey, version string, published time.Time, mut func(*Manifest)) []byte {
	t.Helper()
	dunTB := tarball(t, map[string]string{"dun": "dun " + version})
	acpTB := tarball(t, map[string]string{"dun-acp": "dun-acp " + version})
	dunURL := srv.put("/"+version+"/dun_linux_amd64.tar.gz", dunTB)
	acpURL := srv.put("/"+version+"/dun-acp_linux_amd64.tar.gz", acpTB)
	m := Manifest{Schema: Schema, Version: version, Published: published.UTC().Format(time.RFC3339),
		Artifacts: map[string]Artifact{
			"dun":     {Version: version, Files: map[string]File{"linux_amd64": fileFor(dunURL, dunTB)}},
			"dun-acp": {Version: version, Files: map[string]File{"linux_amd64": fileFor(acpURL, acpTB)}},
		}}
	if mut != nil {
		mut(&m)
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	srv.put(rcPath, b)
	srv.put(rcPath+".minisig", []byte(Sign(key.priv, key.pub.ID, b, "dun "+version+" manifest")))
	return b
}

var unstableDay = time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)

// chanSetup is a dun-acp at current, following channel, with every
// channel's URL.
func chanSetup(t *testing.T, current, channel string) (*server, testKey, *Updater) {
	srv, key, u := acpSetup(t)
	if err := os.WriteFile(u.Exe, []byte("dun-acp "+current), 0o755); err != nil {
		t.Fatal(err)
	}
	u.Current, u.Channel = current, channel
	u.UnstableURL, u.RCURL = srv.URL+unstablePath, srv.URL+rcPath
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
	for v, want := range map[string]string{
		"v0.27.0": ChannelRelease, "v0.27.0-rc.2": ChannelBeta, "v0.27.1-dev.12.g1a2b3c4": ChannelUnstable,
		"v0.26.1-beta.7.g1a2b3c4": ChannelUnstable, "dev": ChannelRelease, "v0.4.1-30-gabcdef0": ChannelRelease,
	} {
		if c := ChannelOf(home, v); c != want {
			t.Errorf("a build of %s with no state follows %q, want %q", v, c, want)
		}
	}
	if err := SetChannel(home, "nightly"); err == nil {
		t.Fatal("an unknown channel was set")
	}
	for _, ch := range Channels {
		if err := SetChannel(home, ch); err != nil {
			t.Fatal(err)
		}
		if c := ChannelOf(home, "v0.27.0"); c != ch {
			t.Fatalf("the persisted channel %s is not followed: %q", ch, c)
		}
		if st := loadRawState(StateFile(home)); st.Channel != ch || st.Channels != 3 {
			t.Fatalf("written: %+v", st)
		}
	}
	// beta set on a home with no channel yet is beta (not a "beta" from
	// before three channels), and an update's save keeps it so.
	fresh := t.TempDir()
	if err := SetChannel(fresh, ChannelBeta); err != nil {
		t.Fatal(err)
	}
	st0 := LoadState(StateFile(fresh))
	st0.Staged = "v0.27.0-rc.1"
	if err := saveState(StateFile(fresh), st0); err != nil {
		t.Fatal(err)
	}
	if c := ChannelOf(fresh, "v0.27.0"); c != ChannelBeta {
		t.Fatalf("beta set on a fresh home: %q", c)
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
	if c := ChannelOf(home, "v0.27.1-dev.3.gabc"); c != ChannelRelease {
		t.Fatalf("an unstable build switched to release: %q", c)
	}
}

// update.json from before three channels: its "beta" is unstable, rewritten
// so by its owner's first read (ChannelOf), never by another's
// (ReadChannel); its beta record is the unstable one.
func TestChannelOf_Migrates(t *testing.T) {
	old := `{"checked":"2026-12-16T00:00:00Z","version":"v0.26.0","channel":"beta","beta_version":"v0.26.1-beta.40.gabc","beta_published":"2026-12-16T00:00:00Z"}`
	for _, v := range []string{"v0.26.1-beta.40.gabc", "v0.26.0", "v0.27.1-dev.2.gdef"} {
		home := t.TempDir()
		if err := os.WriteFile(StateFile(home), []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		if c := ReadChannel(home, v); c != ChannelUnstable {
			t.Fatalf("%s: read %q", v, c)
		}
		if b, _ := os.ReadFile(StateFile(home)); string(b) != old {
			t.Fatalf("%s: ReadChannel wrote %s", v, b)
		}
		if c := ChannelOf(home, v); c != ChannelUnstable {
			t.Fatalf("%s: %q", v, c)
		}
		raw := loadRawState(StateFile(home))
		if raw.Channel != ChannelUnstable || raw.Channels != 3 || raw.UnstableVersion != "v0.26.1-beta.40.gabc" ||
			raw.LegacyBetaVersion != "" || raw.Version != "v0.26.0" {
			t.Fatalf("%s: migrated to %+v", v, raw)
		}
		// An old update unit's --channel beta still means unstable here,
		// until a channel is chosen.
		if !raw.FromOldBeta || !OldBetaUnit(home) {
			t.Fatalf("%s: not marked from the old beta: %+v", v, raw)
		}
		// Once migrated, a "beta" set now is the rc channel and stays so.
		if err := SetChannel(home, ChannelBeta); err != nil {
			t.Fatal(err)
		}
		if c := ChannelOf(home, v); c != ChannelBeta {
			t.Fatalf("%s: beta after migration: %q", v, c)
		}
		if OldBetaUnit(home) {
			t.Fatalf("%s: still the old beta after a choice", v)
		}
	}
	// A home from three channels' days is never the old beta's.
	home := t.TempDir()
	_ = SetChannel(home, ChannelUnstable)
	if OldBetaUnit(home) {
		t.Fatal("a fresh unstable home is the old beta's")
	}
}

func TestVersionKinds(t *testing.T) {
	for v, want := range map[string][3]bool{ // unstable, legacy, rc
		"v0.27.1-dev.12.g1a2b3c4": {true, false, false}, "v0.20.4-beta.12.g1a2b3c4": {true, true, false},
		"v0.20.4-beta": {true, true, false}, "v0.20.4": {}, "v0.20.4-rc.1": {false, false, true},
		"v0.20.4-betamax": {}, "v0.20.4-devx.1": {}, "v0.20.4-rcx": {}, "dev": {},
		"v0.26.0-rc.2.dev.5.g1a2b3c4": {true, false, false}, "v0.26.0-rc.2.dev.5": {true, false, false},
		"v0.26.0-rc.2.dev": {true, false, false}, "v0.26.0-rc.2.devx.5": {false, false, true},
		// A dev identifier anywhere is a dev build's (hasDev), whatever comes
		// before it: the next shape of a dev version must not strand the
		// installs that run this one (docs/decisions.md "Channels dev, rc,
		// release", step 1).
		"v0.26.0-rc.x.dev.5": {true, false, false}, "v0.26.0-rc.dev.5": {true, false, false},
		"v0.27.0-alpha.1.dev.3.gabc": {true, false, false}, "v0.27.0-rc.1.1.dev.3": {true, false, false},
	} {
		if got := [3]bool{IsUnstable(v), IsLegacyUnstable(v), IsRC(v)}; got != want {
			t.Errorf("%s: unstable, legacy, rc = %v, want %v", v, got, want)
		}
	}
	for _, c := range []struct {
		ch, v string
		want  bool
	}{
		{ChannelRelease, "v0.27.0", true}, {ChannelRelease, "v0.27.0-rc.1", false}, {ChannelRelease, "v0.27.1-dev.1.gabc", false},
		{ChannelBeta, "v0.27.0", true}, {ChannelBeta, "v0.27.0-rc.1", true}, {ChannelBeta, "v0.27.1-dev.1.gabc", false},
		{ChannelUnstable, "v0.27.0", false}, {ChannelUnstable, "v0.27.0-rc.1", false}, {ChannelUnstable, "v0.27.1-dev.1.gabc", true},
		{ChannelUnstable, "v0.26.1-beta.1.gabc", true},
		{ChannelRelease, "v0.26.0-rc.2.dev.5.gabc", false}, {ChannelBeta, "v0.26.0-rc.2.dev.5.gabc", false},
		{ChannelUnstable, "v0.26.0-rc.2.dev.5.gabc", true},
	} {
		if got := Publishes(c.ch, c.v); got != c.want {
			t.Errorf("Publishes(%s, %s) = %v", c.ch, c.v, got)
		}
	}
	for _, c := range []struct {
		a, b string
		want int
	}{
		// dev < rc < final for the same X.Y.Z.
		{"v0.27.0-dev.99.gabc", "v0.27.0-rc.1", -1},
		{"v0.27.0-rc.1", "v0.27.0", -1},
		{"v0.27.0-dev.99.gabc", "v0.27.0", -1},
		{"v0.27.0-rc.1", "v0.27.0-rc.2", -1},
		{"v0.27.0-rc.9", "v0.27.0-rc.10", -1},
		// the old dev builds are below the new ones of the same X.Y.Z.
		{"v0.26.1-beta.500.gabc", "v0.26.1-dev.501.gdef", -1},
		{"v0.26.1-beta.900.gabc", "v0.26.1-dev.1.gdef", -1},
		{"v0.20.4-dev.9.gaaaaaaa", "v0.20.4-dev.10.g0000000", -1},
		{"v0.20.4-dev.10", "v0.20.4-dev.10.g1", -1},
		{"v0.20.4-dev.12.gabc", "v0.20.3", 1},
		{"v0.20.5-dev.1.gabc", "v0.20.4-dev.99.gabc", 1},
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

// An unstable build installs from the unstable URL with no signature, its
// archive's sha256 and size checked; the release's record is left alone.
func TestUpdater_Unstable(t *testing.T) {
	srv, key, u := chanSetup(t, "v0.20.3", ChannelUnstable)
	acpRelease(t, srv, key, "v0.20.3", nil) // the release, which channel unstable does not read
	unstableRelease(t, srv, "v0.20.4-dev.7.g1a2b3c4", unstableDay, nil)
	if v, newer, err := u.Available(context.Background()); err != nil || v != "v0.20.4-dev.7.g1a2b3c4" || !newer {
		t.Fatalf("available: %s %v %v", v, newer, err)
	}
	res, err := u.RunNow(context.Background())
	if err != nil || !res.Staged || res.To != "v0.20.4-dev.7.g1a2b3c4" {
		t.Fatalf("%+v %v", res, err)
	}
	exeIs(t, u, "dun-acp v0.20.4-dev.7.g1a2b3c4")
	if srv.hits["/latest/dun-manifest.json"] != 0 || srv.hits[rcPath] != 0 {
		t.Fatalf("channel unstable read another channel's manifest: %v", srv.hits)
	}
	st := LoadState(StateFile(u.Home))
	if st.UnstableVersion != "v0.20.4-dev.7.g1a2b3c4" || st.Version != "" || st.RCVersion != "" {
		t.Fatalf("state: %+v (an unstable build must not be recorded as a release seen)", st)
	}
	// The next one, and nothing for the same one again.
	u.Current = res.To
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged {
		t.Fatalf("the same build again: %+v %v", res, err)
	}
	unstableRelease(t, srv, "v0.20.4-dev.10.g9f8e7d6", unstableDay.Add(time.Hour), nil)
	if res, err := u.RunNow(context.Background()); err != nil || res.To != "v0.20.4-dev.10.g9f8e7d6" {
		t.Fatalf("dev.10 after dev.7: %+v %v", res, err)
	}
	exeIs(t, u, "dun-acp v0.20.4-dev.10.g9f8e7d6")
}

// For one release, the old dev builds' manifest (tag beta,
// dun-beta-manifest.json, "channel": "beta", -beta.N) is read when the
// unstable one is not there, as unstable; an old -beta.N build moves on to
// the new -dev.N builds.
func TestUpdater_UnstableLegacy(t *testing.T) {
	srv, _, u := chanSetup(t, "v0.26.1-beta.40.g0000000", ChannelUnstable)
	unstableAt(t, srv, legacyPath, legacyUnstableChannel, "v0.26.1-beta.41.g1a2b3c4", unstableDay, nil)
	res, err := u.RunNow(context.Background())
	if err != nil || res.To != "v0.26.1-beta.41.g1a2b3c4" {
		t.Fatalf("the old manifest: %+v %v", res, err)
	}
	if srv.hits[unstablePath] != 1 || srv.hits[legacyPath] != 1 {
		t.Fatalf("fetches: %v", srv.hits)
	}
	u.Current = res.To
	unstableRelease(t, srv, "v0.26.1-dev.42.g9f8e7d6", unstableDay.Add(time.Hour), nil)
	if res, err := u.RunNow(context.Background()); err != nil || res.To != "v0.26.1-dev.42.g9f8e7d6" {
		t.Fatalf("on to the new builds: %+v %v", res, err)
	}
	if srv.hits[legacyPath] != 1 {
		t.Fatal("the old manifest was read with the new one there")
	}
	// The old manifest is only ever an unstable one: "channel": "unstable"
	// at the old name, or "beta" at the new, is refused.
	for _, c := range []struct{ path, channel string }{{legacyPath, ChannelUnstable}, {unstablePath, legacyUnstableChannel}} {
		b := unstableAt(t, srv, c.path, c.channel, "v0.26.1-beta.50.gabc", unstableDay, nil)
		if _, err := ParseUnstable(b, srv.URL+c.path); err == nil || !strings.Contains(err.Error(), "says channel") {
			t.Fatalf("%s at %s: %v", c.channel, c.path, err)
		}
	}
}

func TestUpdater_UnstableRefuses(t *testing.T) {
	for _, c := range []struct {
		name, version string
		mut           func(*Manifest)
		want          string
	}{
		{name: "not marked unstable", version: "v0.20.4-dev.7.gabc", mut: func(m *Manifest) { m.Channel = "" }, want: "not unstable"},
		{name: "a release version", version: "v0.20.4", want: "not an unstable build's"},
		{name: "an rc version", version: "v0.20.4-rc.1", want: "not an unstable build's"},
		{name: "an archive elsewhere", version: "v0.20.4-dev.7.gabc", mut: func(m *Manifest) {
			a := m.Artifacts["dun-acp"]
			f := a.Files["linux_amd64"]
			f.URL = strings.Replace(f.URL, "/download/unstable/", "/download/other/", 1)
			a.Files["linux_amd64"] = f
		}, want: "not beside the manifest"},
		{name: "wrong sha256", version: "v0.20.4-dev.7.gabc", mut: func(m *Manifest) {
			a := m.Artifacts["dun-acp"]
			f := a.Files["linux_amd64"]
			f.SHA256 = strings.Repeat("cd", 32)
			a.Files["linux_amd64"] = f
		}, want: "sha256"},
		{name: "wrong size", version: "v0.20.4-dev.7.gabc", mut: func(m *Manifest) {
			a := m.Artifacts["dun-acp"]
			f := a.Files["linux_amd64"]
			f.Size--
			a.Files["linux_amd64"] = f
		}, want: "bytes, the manifest says"},
		{name: "another product", version: "v0.20.4-dev.7.gabc", mut: func(m *Manifest) { m.Product = "para" }, want: "product"},
		{name: "older than this build", version: "v0.20.4-dev.2.gabc", want: "a downgrade is refused"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, _, u := chanSetup(t, "v0.20.4-dev.5.g0000000", ChannelUnstable)
			unstableRelease(t, srv, c.version, unstableDay, c.mut)
			_, err := u.RunNow(context.Background())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
			exeIs(t, u, "dun-acp v0.20.4-dev.5.g0000000")
		})
	}
	// One older than one seen before is refused (the record is unstable's).
	srv, _, u := chanSetup(t, "v0.20.3", ChannelUnstable)
	unstableRelease(t, srv, "v0.20.4-dev.9.gabc", unstableDay, nil)
	if _, err := u.RunNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	u.Current = "v0.20.3"
	unstableRelease(t, srv, "v0.20.4-dev.8.gabc", unstableDay, nil)
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "seen before") {
		t.Fatalf("an older one: %v", err)
	}
	// No unstable URL in the build: no unstable channel.
	srv, _, u = chanSetup(t, "v0.20.3", ChannelUnstable)
	unstableRelease(t, srv, "v0.20.4-dev.9.gabc", unstableDay, nil)
	u.UnstableURL = ""
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "no unstable channel") {
		t.Fatalf("no unstable URL: %v", err)
	}
}

// A release client reads neither other channel's URL, and refuses a
// manifest marked unstable at the release URL even when it is signed, and
// an rc's or a dev build's version there.
func TestUpdater_ReleaseIgnoresOthers(t *testing.T) {
	srv, key, u := chanSetup(t, "v0.20.3", ChannelRelease)
	acpRelease(t, srv, key, "v0.20.3", nil)
	unstableRelease(t, srv, "v0.20.4-dev.7.gabc", unstableDay, nil)
	rcRelease(t, srv, key, "v0.21.0-rc.1", unstableDay, nil)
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
	if srv.hits[unstablePath] != 0 || srv.hits[rcPath] != 0 {
		t.Fatalf("a release client fetched another channel: %v", srv.hits)
	}
	exeIs(t, u, "dun-acp v0.20.3")
	for _, c := range []struct {
		version string
		mut     func(*Manifest)
		want    string
	}{
		{"v0.20.4-dev.7.gabc", func(m *Manifest) { m.Channel = ChannelUnstable }, "not a release"},
		{"v0.20.4-beta.7.gabc", func(m *Manifest) { m.Channel = legacyUnstableChannel }, "not a release"},
		{"v0.21.0-rc.1", nil, "not a release's"},
		{"v0.20.4-dev.7.gabc", nil, "not a release's"},
	} {
		acpRelease(t, srv, key, c.version, c.mut)
		if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s signed at the release URL: %v", c.version, err)
		}
		exeIs(t, u, "dun-acp v0.20.3")
	}
}

// The beta channel: the signed manifest at the rc channel's URL, verified
// as a release's, its own replay record; an rc, then the final newer than
// every rc. Never a downgrade within it.
func TestUpdater_Beta(t *testing.T) {
	srv, key, u := chanSetup(t, "v0.20.3", ChannelBeta)
	acpRelease(t, srv, key, "v0.20.3", nil)
	unstableRelease(t, srv, "v0.20.4-dev.7.gabc", unstableDay, nil)
	rcRelease(t, srv, key, "v0.21.0-rc.1", unstableDay, nil)
	if v, newer, err := u.Available(context.Background()); err != nil || v != "v0.21.0-rc.1" || !newer {
		t.Fatalf("available: %s %v %v", v, newer, err)
	}
	res, err := u.RunNow(context.Background())
	if err != nil || res.To != "v0.21.0-rc.1" {
		t.Fatalf("%+v %v", res, err)
	}
	exeIs(t, u, "dun-acp v0.21.0-rc.1")
	st := LoadState(StateFile(u.Home))
	if st.RCVersion != "v0.21.0-rc.1" || st.Version != "" || st.UnstableVersion != "" {
		t.Fatalf("state: %+v", st)
	}
	if srv.hits["/latest/dun-manifest.json"] != 0 || srv.hits[unstablePath] != 0 {
		t.Fatalf("channel beta read another channel's manifest: %v", srv.hits)
	}
	u.Current = res.To
	rcRelease(t, srv, key, "v0.21.0-rc.2", unstableDay.Add(time.Hour), nil)
	if res, err := u.RunNow(context.Background()); err != nil || res.To != "v0.21.0-rc.2" {
		t.Fatalf("rc.2: %+v %v", res, err)
	}
	u.Current = "v0.21.0-rc.2"
	rcRelease(t, srv, key, "v0.21.0", unstableDay.Add(2*time.Hour), nil)
	if res, err := u.RunNow(context.Background()); err != nil || res.To != "v0.21.0" {
		t.Fatalf("the final, newer than every rc: %+v %v", res, err)
	}
	u.Current = "v0.21.0"
	// A replayed rc (signed, older than one seen) is refused.
	rcRelease(t, srv, key, "v0.21.0-rc.2", unstableDay.Add(3*time.Hour), nil)
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "seen before") {
		t.Fatalf("a replayed rc: %v", err)
	}
	exeIs(t, u, "dun-acp v0.21.0")
	// Signed as a release is: another key, or another product's comment, is refused.
	srv, key, u = chanSetup(t, "v0.20.3", ChannelBeta)
	other := newKey(t)
	b := rcRelease(t, srv, key, "v0.21.0-rc.1", unstableDay, nil)
	srv.put(rcPath+".minisig", []byte(Sign(other.priv, other.pub.ID, b, "dun v0.21.0-rc.1 manifest")))
	if _, err := u.RunNow(context.Background()); err == nil || !IsVerify(err) {
		t.Fatalf("another key: %v", err)
	}
	srv.put(rcPath+".minisig", []byte(Sign(key.priv, key.pub.ID, b, "para v0.21.0-rc.1 manifest")))
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "not dun") {
		t.Fatalf("another product's comment: %v", err)
	}
	exeIs(t, u, "dun-acp v0.20.3")
	// No rc URL in the build: no beta channel.
	u.RCURL = ""
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "no beta channel") {
		t.Fatalf("no rc URL: %v", err)
	}
}

// Leaving a channel: on release an rc or a dev build installs the newest
// final though its version is lower; on beta a dev build installs the
// newest rc; on unstable an rc installs the newest dev build. A build of
// the channel is never downgraded.
func TestUpdater_Leaving(t *testing.T) {
	for _, c := range []struct {
		from, to, ch string
	}{
		{"v0.21.0-rc.2", "v0.20.3", ChannelRelease},
		{"v0.20.4-dev.12.g1a2b3c4", "v0.20.3", ChannelRelease},
		{"v0.20.4-beta.12.g1a2b3c4", "v0.20.3", ChannelRelease},
		{"v0.21.1-dev.12.g1a2b3c4", "v0.21.0-rc.2", ChannelBeta},
		{"v0.21.0-rc.2", "v0.21.0-dev.12.g1a2b3c4", ChannelUnstable},
	} {
		srv, key, u := chanSetup(t, c.from, c.ch)
		acpRelease(t, srv, key, "v0.20.3", nil)
		rcRelease(t, srv, key, "v0.21.0-rc.2", unstableDay, nil)
		unstableRelease(t, srv, "v0.21.0-dev.12.g1a2b3c4", unstableDay, nil)
		if v, newer, err := u.Available(context.Background()); err != nil || v != c.to || !newer {
			t.Fatalf("%s → %s: available %s %v %v", c.from, c.ch, v, newer, err)
		}
		res, err := u.RunNow(context.Background())
		if err != nil || !res.Staged || res.To != c.to {
			t.Fatalf("%s → %s: %+v %v", c.from, c.ch, res, err)
		}
		exeIs(t, u, "dun-acp "+c.to)
		// Now a build of the channel: the higher version never pulls it back.
		u.Current = c.to
		if res, err := u.RunNow(context.Background()); err != nil || res.Staged {
			t.Fatalf("%s → %s, after: %+v %v", c.from, c.ch, res, err)
		}
	}
	// A build of the channel is never downgraded by the same path.
	for _, c := range []struct{ cur, ch string }{{"v0.20.4", ChannelRelease}, {"v0.21.0", ChannelBeta}, {"v0.21.0-rc.3", ChannelBeta}} {
		srv, key, u := chanSetup(t, c.cur, c.ch)
		acpRelease(t, srv, key, "v0.20.3", nil)
		rcRelease(t, srv, key, "v0.21.0-rc.2", unstableDay, nil)
		if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "older than this build") {
			t.Fatalf("%s on %s downgraded: %v", c.cur, c.ch, err)
		}
		exeIs(t, u, "dun-acp "+c.cur)
	}
}

// The managed dun (InstallNew) follows the channel too, and leaves it.
func TestInstallNew_Channels(t *testing.T) {
	srv, key, u := chanSetup(t, "", ChannelUnstable)
	u.Artifact, u.KeepPrevious = "dun", false
	dir := t.TempDir()
	dst := func(v string) string { return filepath.Join(dir, v, "dun") }
	unstableRelease(t, srv, "v0.20.4-dev.7.g1a2b3c4", unstableDay, nil)
	res, err := u.InstallNew(context.Background(), dst)
	if err != nil || res.To != "v0.20.4-dev.7.g1a2b3c4" {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(dst(res.To)); string(b) != "dun v0.20.4-dev.7.g1a2b3c4" {
		t.Fatalf("installed %q", b)
	}
	acpRelease(t, srv, key, "v0.20.3", nil)
	rcRelease(t, srv, key, "v0.20.4-rc.1", unstableDay, nil)
	u.Channel, u.Current = ChannelBeta, res.To
	if res, err := u.InstallNew(context.Background(), dst); err != nil || res.To != "v0.20.4-rc.1" {
		t.Fatalf("unstable → beta: %+v %v", res, err)
	}
	u.Channel, u.Current = ChannelRelease, "v0.20.4-rc.1"
	if res, err := u.InstallNew(context.Background(), dst); err != nil || res.To != "v0.20.3" {
		t.Fatalf("beta → release: %+v %v", res, err)
	}
}

// A switch asks first whether the channel has a build here: beta does
// wherever the release builds; unstable for some platforms only.
func TestCheckChannel(t *testing.T) {
	srv, key, u := chanSetup(t, "v0.20.3", ChannelRelease)
	unstableRelease(t, srv, "v0.20.4-dev.9.gabc", unstableDay, nil) // linux_amd64 only
	rcRelease(t, srv, key, "v0.21.0-rc.1", unstableDay, func(m *Manifest) {
		a := m.Artifacts["dun-acp"]
		a.Files["darwin_arm64"] = a.Files["linux_amd64"]
		m.Artifacts["dun-acp"] = a
	})
	ctx := context.Background()
	for _, ch := range Channels {
		if err := u.CheckChannel(ctx, ch); err != nil {
			t.Fatalf("linux %s: %v", ch, err)
		}
	}
	u.Platform = "darwin_arm64"
	if err := u.CheckChannel(ctx, ChannelUnstable); err == nil || err.Error() != "no unstable build for darwin/arm64" {
		t.Fatalf("darwin unstable: %v", err)
	}
	if err := u.CheckChannel(ctx, ChannelBeta); err != nil {
		t.Fatalf("darwin beta: %v", err)
	}
	u.UnstableURL = ""
	if err := u.CheckChannel(ctx, ChannelUnstable); err == nil {
		t.Fatal("no unstable URL")
	}
	// A beta that does not verify is no beta to switch to.
	srv.put(rcPath+".minisig", []byte("untrusted comment: x\nRWQ\n"))
	if err := u.CheckChannel(ctx, ChannelBeta); err == nil {
		t.Fatal("a bad signature")
	}
}
