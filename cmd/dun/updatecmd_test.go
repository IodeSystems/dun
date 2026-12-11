package main

import (
	"bytes"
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
