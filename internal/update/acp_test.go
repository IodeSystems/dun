package update

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// acpRelease publishes a release that ships dun and dun-acp (as make dist
// does since 2026-12-11) and returns the manifest's bytes.
func acpRelease(t *testing.T, srv *server, key testKey, version string, mut func(*Manifest)) []byte {
	t.Helper()
	dunTB := tarball(t, map[string]string{"dun": "dun " + version})
	acpTB := tarball(t, map[string]string{"dun-acp": "dun-acp " + version, "LICENSE": "MIT"})
	dunURL := srv.put("/"+version+"/dun_linux_amd64.tar.gz", dunTB)
	acpURL := srv.put("/"+version+"/dun-acp_linux_amd64.tar.gz", acpTB)
	m := Manifest{Schema: Schema, Version: version, Published: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
		Summary: "the gateway ships", Artifacts: map[string]Artifact{
			"dun":     {Version: version, Files: map[string]File{"linux_amd64": fileFor(dunURL, dunTB)}},
			"dun-acp": {Version: version, Files: map[string]File{"linux_amd64": fileFor(acpURL, acpTB)}},
		}}
	if mut != nil {
		mut(&m)
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	srv.put("/latest/dun-manifest.json", b)
	srv.put("/latest/dun-manifest.json.minisig", []byte(Sign(key.priv, key.pub.ID, b, "dun "+version+" manifest")))
	return b
}

func acpSetup(t *testing.T) (*server, testKey, *Updater) {
	srv := newServer(t)
	exe := filepath.Join(t.TempDir(), "dun-acp")
	if err := os.WriteFile(exe, []byte("dun-acp v0.19.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	key := newKey(t)
	u := newUpdater(srv, []PublicKey{key.pub}, "v0.19.0", exe, t.TempDir())
	u.Artifact, u.KeepPrevious = "dun-acp", true
	return srv, key, u
}

// Old clients read a manifest that lists dun-acp. The schema is unchanged,
// every entry passes the per-entry check every client since v0.1.1 makes
// (ParseManifest: a release version, files with a URL, sha256 and size),
// and dun's own update takes dun's archive, never dun-acp's.
func TestManifest_OldClients(t *testing.T) {
	if Schema != 1 {
		t.Fatalf("Schema is %d: a new schema strands every dun before it (they refuse it); add an artifact instead", Schema)
	}
	srv, key, exe, home := setup(t)
	b := acpRelease(t, srv, key, "v0.20.0", nil)
	m, err := ParseManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, f, ok := m.File("dun-acp", "linux_amd64"); !ok || !strings.HasSuffix(f.URL, "/dun-acp_linux_amd64.tar.gz") {
		t.Fatalf("dun-acp entry: %+v %v", f, ok)
	}
	// The JSON an old client decodes: the same field names, nothing renamed.
	var old struct {
		Schema    int    `json:"schema"`
		Version   string `json:"version"`
		Published string `json:"published"`
		Product   string `json:"product"`
		Summary   string `json:"summary"`
		KeyNext   any    `json:"key_next"`
		Artifacts map[string]struct {
			Version string `json:"version"`
			Files   map[string]struct {
				URL    string `json:"url"`
				SHA256 string `json:"sha256"`
				Size   int64  `json:"size"`
			} `json:"files"`
		} `json:"artifacts"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&old); err != nil {
		t.Fatalf("a v0.19 reader: %v", err)
	}
	if old.Schema != 1 || old.Artifacts["dun"].Files["linux_amd64"].SHA256 == "" {
		t.Fatalf("old view: %+v", old)
	}
	// dun's daily update (Artifact unset) installs dun, not dun-acp.
	res, err := newUpdater(srv, []PublicKey{key.pub}, "v0.19.0", exe, home).Run(context.Background())
	if err != nil || !res.Staged {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "dun v0.20.0" {
		t.Fatalf("dun's update installed %q", b)
	}
}

func TestUpdater_DunACP(t *testing.T) {
	srv, key, u := acpSetup(t)
	acpRelease(t, srv, key, "v0.20.0", nil)
	if v, newer, err := u.Available(context.Background()); err != nil || v != "v0.20.0" || !newer {
		t.Fatalf("available: %s %v %v", v, newer, err)
	}
	if b, _ := os.ReadFile(u.Exe); string(b) != "dun-acp v0.19.0" {
		t.Fatalf("--check installed: %q", b)
	}
	res, err := u.RunNow(context.Background())
	if err != nil || !res.Staged || res.To != "v0.20.0" || res.Previous != u.Exe+PrevSuffix {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(u.Exe); string(b) != "dun-acp v0.20.0" {
		t.Fatalf("exe is %q", b)
	}
	if b, _ := os.ReadFile(u.Exe + PrevSuffix); string(b) != "dun-acp v0.19.0" {
		t.Fatalf("prev is %q", b)
	}
	if st, _ := os.Stat(u.Exe); st.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", st.Mode())
	}
	// Not daily: RunNow checks again at once, and stays put.
	u.Current = "v0.20.0"
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged {
		t.Fatalf("again: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(u.Exe + PrevSuffix); string(b) != "dun-acp v0.19.0" {
		t.Fatalf("an update that did nothing touched prev: %q", b)
	}
	// Rollback swaps, and a second one swaps back.
	if err := Rollback(u.Exe); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(u.Exe); string(b) != "dun-acp v0.19.0" {
		t.Fatalf("rolled back to %q", b)
	}
	if b, _ := os.ReadFile(u.Exe + PrevSuffix); string(b) != "dun-acp v0.20.0" {
		t.Fatalf("prev after rollback %q", b)
	}
	if err := Rollback(u.Exe); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(u.Exe); string(b) != "dun-acp v0.20.0" {
		t.Fatalf("rolled forward to %q", b)
	}
	if err := Rollback(filepath.Join(t.TempDir(), "dun-acp")); err == nil {
		t.Fatal("a rollback with nothing kept")
	}
}

func TestUpdater_DunACPRefuses(t *testing.T) {
	for _, c := range []struct {
		name    string
		version string
		mut     func(*Manifest)
		publish func(srv *server, key testKey, b []byte)
		want    string
	}{
		{name: "unsigned", version: "v0.20.0", publish: func(srv *server, _ testKey, _ []byte) {
			srv.mu.Lock()
			delete(srv.files, "/latest/dun-manifest.json.minisig")
			srv.mu.Unlock()
		}, want: "404"},
		{name: "signed by another key", version: "v0.20.0", publish: func(srv *server, _ testKey, b []byte) {
			k := newKey(&testing.T{})
			srv.put("/latest/dun-manifest.json.minisig", []byte(Sign(k.priv, k.pub.ID, b, "dun v0.20.0 manifest")))
		}, want: "does not trust"},
		{name: "tampered body", version: "v0.20.0", publish: func(srv *server, _ testKey, b []byte) {
			srv.put("/latest/dun-manifest.json", bytes.Replace(b, []byte("the gateway ships"), []byte("the gateway shipz"), 1))
		}, want: "signature"},
		{name: "wrong sha256", version: "v0.20.0", mut: func(m *Manifest) {
			a := m.Artifacts["dun-acp"]
			f := a.Files["linux_amd64"]
			f.SHA256 = strings.Repeat("ab", 32)
			a.Files["linux_amd64"] = f
		}, want: "sha256"},
		{name: "wrong size", version: "v0.20.0", mut: func(m *Manifest) {
			a := m.Artifacts["dun-acp"]
			f := a.Files["linux_amd64"]
			f.Size++
			a.Files["linux_amd64"] = f
		}, want: "bytes, the manifest says"},
		{name: "downgrade", version: "v0.18.0", want: "older than this build"},
		{name: "downgrade of dun-acp alone", version: "v0.20.0", mut: func(m *Manifest) {
			a := m.Artifacts["dun-acp"]
			a.Version = "v0.18.0"
			m.Artifacts["dun-acp"] = a
		}, want: "a downgrade is refused"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, key, u := acpSetup(t)
			b := acpRelease(t, srv, key, c.version, c.mut)
			if c.publish != nil {
				c.publish(srv, key, b)
			}
			_, err := u.RunNow(context.Background())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want %q, got %v", c.want, err)
			}
			if b, _ := os.ReadFile(u.Exe); string(b) != "dun-acp v0.19.0" {
				t.Fatalf("exe replaced: %q", b)
			}
			left, _ := filepath.Glob(filepath.Join(filepath.Dir(u.Exe), ".dun-acp.*"))
			if len(left) != 0 {
				t.Fatalf("temp files left: %v", left)
			}
		})
	}
	// A development build (no release version) never updates.
	srv, key, u := acpSetup(t)
	acpRelease(t, srv, key, "v0.20.0", nil)
	u.Current = "dev"
	if _, err := u.RunNow(context.Background()); err == nil {
		t.Fatal("a dev build updated")
	}
}

// InstallNew puts each version in a file of its own (the managed dun,
// internal/acpgw/managed.go), with every check RunNow makes.
func TestInstallNew(t *testing.T) {
	srv, key, u := acpSetup(t)
	u.Artifact, u.KeepPrevious, u.Current = "dun", false, ""
	dir := t.TempDir()
	dst := func(v string) string { return filepath.Join(dir, v, "dun") }
	acpRelease(t, srv, key, "v0.20.0", nil)
	res, err := u.InstallNew(context.Background(), dst)
	if err != nil || !res.Staged || res.To != "v0.20.0" {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(dst("v0.20.0")); string(b) != "dun v0.20.0" {
		t.Fatalf("installed %q", b)
	}
	u.Current = "v0.20.0"
	if res, err := u.InstallNew(context.Background(), dst); err != nil || res.Staged {
		t.Fatalf("the same version again: %+v %v", res, err)
	}
	acpRelease(t, srv, key, "v0.21.0", nil)
	if res, err := u.InstallNew(context.Background(), dst); err != nil || !res.Staged {
		t.Fatalf("v0.21.0: %+v %v", res, err)
	}
	if b, _ := os.ReadFile(dst("v0.20.0")); string(b) != "dun v0.20.0" {
		t.Fatal("the old version was touched")
	}
	u.Current = "v0.22.0"
	if _, err := u.InstallNew(context.Background(), dst); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("downgrade: %v", err)
	}
	// A version that is no folder name is refused before it names a path.
	u.Current = ""
	acpRelease(t, srv, key, "v0.23.0", func(m *Manifest) {
		a := m.Artifacts["dun"]
		a.Version = "v0.23.0-x/../../evil"
		m.Artifacts["dun"] = a
	})
	if _, err := u.InstallNew(context.Background(), dst); err == nil {
		t.Fatal("an unsafe version installed")
	}
	for v, ok := range map[string]bool{"v0.20.0": true, "v0.19.0-27": true, "v1.2.3-rc.1": true, "0.20.0": false, "v0.20.0-../x": false, "v0.20.0/x": false, "": false} {
		if SafeVersion(v) != ok {
			t.Errorf("SafeVersion(%q) = %v", v, !ok)
		}
	}
}
