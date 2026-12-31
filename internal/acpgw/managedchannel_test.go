package acpgw

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/std/testwait"
)

// publishUnstable puts an unsigned unstable build of a fake dun (and a dun-acp entry) at version beside
// /download/unstable/dun-unstable-manifest.json, as ci.yml's unstable job does.
func (r *release) publishUnstable(version string) {
	exe, _ := os.Executable()
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	tb := targzOf(map[string]string{"dun": fakeDunScript(exe, version, ""), "LICENSE": "MIT"})
	sum := sha256.Sum256(tb)
	arch := "/download/unstable/dun_" + plat + ".tar.gz"
	m := update.Manifest{Schema: update.Schema, Version: version, Channel: update.ChannelUnstable, Published: time.Now().UTC().Format(time.RFC3339),
		Artifacts: map[string]update.Artifact{
			"dun": {Version: version, Files: map[string]update.File{plat: {URL: r.srv.URL + arch, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(tb))}}},
			// dun-acp's, for the self row (never downloaded here).
			"dun-acp": {Version: version, Files: map[string]update.File{plat: {URL: r.srv.URL + "/download/unstable/dun-acp_" + plat + ".tar.gz", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(tb))}}},
		}}
	body, _ := json.MarshalIndent(m, "", "  ")
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files[arch] = tb
	r.files["/download/unstable/"+update.UnstableManifestName] = body
}

// The managed dun follows the gateway's channel (update.json in its home),
// and goes back to the newest release, lower though it is, on release.
func TestManagedDun_FollowsChannel(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	m.UnstableURL = rel.srv.URL + "/download/unstable/" + update.UnstableManifestName
	rel.publish(t, "v0.20.3", "", nil)
	rel.publishUnstable("v0.20.4-dev.7.g1a2b3c4")

	// A release gateway with no channel set: the release.
	if res, err := m.Install(context.Background(), nil); err != nil || res.To != "v0.20.3" {
		t.Fatalf("release: %+v %v", res, err)
	}
	// An unstable gateway's build follows unstable by default.
	m.Version = "v0.20.4-dev.7.g1a2b3c4"
	if res, err := m.Install(context.Background(), nil); err != nil || res.To != "v0.20.4-dev.7.g1a2b3c4" {
		t.Fatalf("unstable: %+v %v", res, err)
	}
	if v, _, ok := m.Current(); !ok || v != "v0.20.4-dev.7.g1a2b3c4" {
		t.Fatalf("current %s %v", v, ok)
	}
	// dun-acp update --channel release: back to v0.20.3, below the unstable build.
	if err := update.SetChannel(home, update.ChannelRelease); err != nil {
		t.Fatal(err)
	}
	res, err := m.Install(context.Background(), nil)
	if err != nil || res.To != "v0.20.3" || res.Previous != "v0.20.4-dev.7.g1a2b3c4" {
		t.Fatalf("leaving unstable: %+v %v", res, err)
	}
	if res, err := m.Install(context.Background(), nil); err != nil || res.Staged {
		t.Fatalf("on release again: %+v %v", res, err)
	}
}

// rcPath is where publishRC puts the beta channel's manifest.
const rcPath = "/download/beta-channel/dun-manifest.json"

// publishRC signs a release of a fake dun at version (an rc's) and serves
// its manifest on the beta channel's rolling release, as sign-release.sh
// does; a dun-acp entry beside it, for the self row.
func (r *release) publishRC(version string) {
	exe, _ := os.Executable()
	fs := makeRelease(exe, r.srv.URL, version, "", r.priv, r.pub.ID, func(m *update.Manifest) {
		m.Artifacts["dun-acp"] = m.Artifacts["dun"]
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, v := range fs {
		switch k {
		case "/dun-manifest.json":
			r.files[rcPath] = v
		case "/dun-manifest.json.minisig":
			r.files[rcPath+".minisig"] = v
		default:
			r.files[k] = v
		}
	}
}

// The beta channel at the gateway: an rc gateway follows beta by default,
// its managed dun too, and a release dun switched to beta (its dun home's
// update.json) is compared with the newest rc, not the older release.
func TestUpdatesBetaChannel(t *testing.T) {
	t.Parallel()
	uh, home, dunHome := t.TempDir(), t.TempDir(), t.TempDir()
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	const rc1, rc2 = "v0.27.0-rc.1", "v0.27.0-rc.2"
	m.RCURL, m.Version = rel.srv.URL+rcPath, rc1
	rel.publish(t, "v0.26.0", "", nil)
	rel.publishRC(rc1)
	relDir := filepath.Join(uh, "rel")
	dun := fakeDun(t, "rel", filepath.Join(relDir, "dun"))
	_ = os.WriteFile(dun+".version", []byte(rc1), 0o644)
	if err := update.SetChannel(dunHome, update.ChannelBeta); err != nil {
		t.Fatal(err)
	}

	g := newDetGW(t, Config{}, home, uh, relDir, m)
	if _, code, body := g.do(t, "POST", "/agents/install", `{"kind":"dun"}`); code != 200 {
		t.Fatalf("install: %d %s", code, body)
	}
	if a := waitInstall(t, g); a.Install.State != "done" || a.Install.Version != rc1 {
		t.Fatalf("managed on beta: %+v", a.Install)
	}
	rel.publishRC(rc2)
	g.s.Version, g.s.Release = rc1, true
	fetch := &update.Fetcher{AllowHTTP: true}
	c := &update.Checker{ManifestURL: rel.srv.URL + "/dun-manifest.json", Keys: []update.PublicKey{rel.pub}, Home: home, Fetch: fetch}
	bc := &update.Checker{Channel: update.ChannelBeta, RCURL: m.RCURL, Keys: []update.PublicKey{rel.pub}, Home: home, Fetch: fetch}
	g.s.EnableUpdates(&Updates{Checker: c, Beta: bc, DunHome: dunHome, Platform: update.Platform(runtime.GOOS, runtime.GOARCH), Env: cleanEnv(os.Environ())})

	var ans UpdatesAnswer
	var raw string
	testwait.Until(t, "the beta's check", 0, func() bool {
		_, _, raw = g.do(t, "GET", "/updates", "")
		_ = json.Unmarshal([]byte(raw), &ans)
		return ans.Beta != "" && ans.Release != ""
	})
	if ans.Release != "v0.26.0" || ans.Beta != rc2 || ans.NoBeta != "" {
		t.Fatalf("answer: %s", raw)
	}
	ins := map[string]InstallUpdate{}
	for _, u := range ans.Installs {
		ins[u.Origin] = u
	}
	if mu := ins[OriginManaged]; mu.Channel != update.ChannelBeta || mu.Latest != rc2 || mu.State != "available" {
		t.Fatalf("managed: %+v", mu)
	}
	if ru := ins[OriginRelease]; ru.Channel != update.ChannelBeta || ru.Latest != rc2 || ru.State != "available" || !ru.CanChannel || !strings.Contains(ru.Note, "release candidate") {
		t.Fatalf("release dun on beta: %+v", ru)
	}
	if s := ans.Self; s.Channel != update.ChannelBeta || s.Latest != rc2 || s.State != "available" || !s.CanChannel {
		t.Fatalf("self: %+v", s)
	}
}

// A dun from before three channels: its update.json "beta" is unstable,
// its rc builds follow release, and a switch speaks its words (unstable is
// its "beta"; beta it does not know).
func TestOldDunChannels(t *testing.T) {
	t.Parallel()
	dunHome := t.TempDir()
	if err := os.WriteFile(update.StateFile(dunHome), []byte(`{"channel":"beta"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for v, want := range map[string]string{"v0.25.0": update.ChannelUnstable, "v0.26.0-rc.1": update.ChannelUnstable, "v0.26.1-beta.40.gabc": update.ChannelUnstable} {
		if ch := installChannel(Detected{Version: v}, nil, dunHome); ch != want {
			t.Errorf("%s: %q, want %q", v, ch, want)
		}
	}
	if b, _ := os.ReadFile(update.StateFile(dunHome)); string(b) != `{"channel":"beta"}` {
		t.Fatalf("another dun's update.json rewritten: %s", b)
	}
	if ch := installChannel(Detected{Version: "v0.25.0"}, nil, t.TempDir()); ch != update.ChannelRelease {
		t.Errorf("an old release: %q", ch)
	}
	if ch := installChannel(Detected{Version: "v0.26.0-rc.2"}, nil, t.TempDir()); ch != update.ChannelBeta {
		t.Errorf("a new rc: %q", ch)
	}
	for _, c := range []struct{ v, ch, arg, err string }{
		{"v0.25.0", update.ChannelUnstable, "beta", ""},
		{"v0.26.0-rc.1", update.ChannelUnstable, "beta", ""},
		{"v0.25.0", update.ChannelRelease, "release", ""},
		{"v0.26.0-rc.1", update.ChannelBeta, "", "predates the beta channel"},
		{"v0.26.0-rc.2", update.ChannelUnstable, "unstable", ""},
		{"v0.26.0", update.ChannelBeta, "beta", ""},
		{"v0.26.1-beta.40.gabc", update.ChannelUnstable, "beta", ""},
		{"v0.27.0", update.ChannelBeta, "beta", ""},
		{"v0.27.0-rc.1", update.ChannelUnstable, "unstable", ""},
		{"v0.26.1-dev.3.gabc", update.ChannelBeta, "beta", ""},
		{"v0.26.0-rc.2.dev.5.gabc", update.ChannelUnstable, "unstable", ""},
		{"v0.26.0-rc.2.dev.5.gabc", update.ChannelBeta, "beta", ""},
	} {
		arg, err := dunChannelArg(c.v, c.ch)
		if arg != c.arg || (c.err == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s to %s: %q %v", c.v, c.ch, arg, err)
		}
	}
}
