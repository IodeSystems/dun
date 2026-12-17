package acpgw

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/update"
)

// publishBeta puts an unsigned beta of a fake dun (and a dun-acp entry) at version beside
// /download/beta/dun-beta-manifest.json, as ci.yml's beta job does.
func (r *release) publishBeta(version string) {
	exe, _ := os.Executable()
	plat := update.Platform(runtime.GOOS, runtime.GOARCH)
	tb := targzOf(map[string]string{"dun": fakeDunScript(exe, version, ""), "LICENSE": "MIT"})
	sum := sha256.Sum256(tb)
	arch := "/download/beta/dun_" + plat + ".tar.gz"
	m := update.Manifest{Schema: update.Schema, Version: version, Channel: update.ChannelBeta, Published: time.Now().UTC().Format(time.RFC3339),
		Artifacts: map[string]update.Artifact{
			"dun": {Version: version, Files: map[string]update.File{plat: {URL: r.srv.URL + arch, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(tb))}}},
			// dun-acp's, for the self row (never downloaded here).
			"dun-acp": {Version: version, Files: map[string]update.File{plat: {URL: r.srv.URL + "/download/beta/dun-acp_" + plat + ".tar.gz", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(tb))}}},
		}}
	body, _ := json.MarshalIndent(m, "", "  ")
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files[arch] = tb
	r.files["/download/beta/"+update.BetaManifestName] = body
}

// The managed dun follows the gateway's channel (update.json in its home),
// and goes back to the newest release, lower though it is, on release.
func TestManagedDun_FollowsChannel(t *testing.T) {
	home := t.TempDir()
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	m.BetaURL = rel.srv.URL + "/download/beta/" + update.BetaManifestName
	rel.publish(t, "v0.20.3", "", nil)
	rel.publishBeta("v0.20.4-beta.7.g1a2b3c4")

	// A release gateway with no channel set: the release.
	if res, err := m.Install(context.Background(), nil); err != nil || res.To != "v0.20.3" {
		t.Fatalf("release: %+v %v", res, err)
	}
	// A beta gateway's build follows beta by default.
	m.Stamp = update.ChannelBeta
	if res, err := m.Install(context.Background(), nil); err != nil || res.To != "v0.20.4-beta.7.g1a2b3c4" {
		t.Fatalf("beta: %+v %v", res, err)
	}
	if v, _, ok := m.Current(); !ok || v != "v0.20.4-beta.7.g1a2b3c4" {
		t.Fatalf("current %s %v", v, ok)
	}
	// dun-acp update --channel release: back to v0.20.3, below the beta.
	if err := update.SetChannel(home, update.ChannelRelease); err != nil {
		t.Fatal(err)
	}
	res, err := m.Install(context.Background(), nil)
	if err != nil || res.To != "v0.20.3" || res.Previous != "v0.20.4-beta.7.g1a2b3c4" {
		t.Fatalf("leaving beta: %+v %v", res, err)
	}
	if res, err := m.Install(context.Background(), nil); err != nil || res.Staged {
		t.Fatalf("on release again: %+v %v", res, err)
	}
}
