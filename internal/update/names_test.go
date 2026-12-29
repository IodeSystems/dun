package update

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The readers of the two names (docs/notes/build-once-promote.md "Who
// reads which"), one test each: an updater decides by release names and
// fetches by build.

const dunACPArchive = "/v0.27.0/dun-acp_linux_amd64.tar.gz"

// A newer updater reading a promoted final: from an older release it
// installs the rc's bytes and names them the final; on those bytes it
// takes nothing, and the archive is not fetched again.
func TestNames_RunNowPromoted(t *testing.T) {
	srv, key, u := acpSetup(t)
	acpRelease(t, srv, key, "v0.27.0", promoted("v0.27.0-rc.2", "c272"))
	res, err := u.RunNow(context.Background())
	if err != nil || !res.Staged || res.To != "v0.27.0-rc.2" {
		t.Fatalf("%+v %v", res, err)
	}
	u.Current, u.Commit = "v0.27.0-rc.2", "c272"
	if got := u.ReleaseName(); got != "v0.27.0" {
		t.Fatalf("release name after the install: %q", got)
	}
	hits := srv.hits[dunACPArchive]
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged || res.Named != "" {
		t.Fatalf("the same final again: %+v %v", res, err)
	}
	if srv.hits[dunACPArchive] != hits {
		t.Fatal("the archive was fetched again")
	}
	if v, newer, err := u.Available(context.Background()); err != nil || v != "v0.27.0" || newer {
		t.Fatalf("available: %s %v %v", v, newer, err)
	}
}

// The rc's own build, with no record (installed from the rc, or by hand),
// meets its final: renamed, nothing downloaded.
func TestNames_RunNowRelabels(t *testing.T) {
	srv, key, u := acpSetup(t)
	u.Current, u.Commit = "v0.27.0-rc.2", "c272"
	acpRelease(t, srv, key, "v0.27.0", promoted("v0.27.0-rc.2", "c272"))
	if v, newer, err := u.Available(context.Background()); err != nil || v != "v0.27.0" || newer {
		t.Fatalf("available: %s %v %v", v, newer, err)
	}
	res, err := u.RunNow(context.Background())
	if err != nil || res.Staged || res.Named != "v0.27.0" {
		t.Fatalf("%+v %v", res, err)
	}
	if srv.hits[dunACPArchive] != 0 {
		t.Fatal("a relabel downloaded the archive")
	}
	if b, _ := os.ReadFile(u.Exe); string(b) != "dun-acp v0.19.0" {
		t.Fatalf("a relabel touched the binary: %q", b)
	}
	if r, ok := ReadInstalled(u.Exe); !ok || r.Release != "v0.27.0" || r.Build != "v0.27.0-rc.2" || r.Commit != "c272" {
		t.Fatalf("record: %+v %v", r, ok)
	}
	if res, err := u.RunNow(context.Background()); err != nil || res.Named != "" || res.Staged {
		t.Fatalf("again: %+v %v", res, err)
	}
	// Another commit's build of the same tag is not this build.
	u.Commit = "other"
	if o, err := u.judge(&Manifest{Version: "v0.27.0"}, Artifact{Version: "v0.27.0-rc.2", Commit: "c272"}, u.Exe); err != nil || o != offerInstall {
		t.Fatalf("another commit: %v %v", o, err)
	}
}

// Leaving, the floor and the downgrade refusal read the release name: a
// final built as an rc is a final on the release channel, not an rc
// leaving it, so an older final is refused; without its name it would be
// replaced by the channel's newest, whatever its version.
func TestNames_LeavingByName(t *testing.T) {
	srv, key, u := acpSetup(t)
	u.Current, u.Commit = "v0.27.0-rc.2", "c272"
	if !u.leaving() {
		t.Fatal("an rc's build with no name is not leaving the release channel")
	}
	if err := WriteInstalled(u.Exe, Installed{Release: "v0.27.0", Build: "v0.27.0-rc.2", Commit: "c272"}); err != nil {
		t.Fatal(err)
	}
	if u.leaving() {
		t.Fatal("a final built as an rc is leaving the release channel")
	}
	acpRelease(t, srv, key, "v0.26.0", nil)
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "older than this build v0.27.0") {
		t.Fatalf("an older final: %v", err)
	}
	if b, _ := os.ReadFile(u.Exe); string(b) != "dun-acp v0.19.0" {
		t.Fatalf("installed %q", b)
	}
	// A manifest naming another release's build under a newer name.
	acpRelease(t, srv, key, "v0.28.0", promoted("v0.26.0-rc.1", ""))
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "a build of another release") {
		t.Fatalf("another release's build: %v", err)
	}
}

// The channel a build follows when update.json names none reads its
// release name (the callers pass ReleaseName to ChannelOf).
func TestNames_ChannelDefault(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(t.TempDir(), "dun-acp")
	if ch := ChannelOf(home, ChannelName(bin, home, "v0.27.0-rc.2", "c272")); ch != ChannelBeta {
		t.Fatalf("an rc with no record: %s", ch)
	}
	if err := WriteInstalled(bin, Installed{Release: "v0.27.0", Build: "v0.27.0-rc.2", Commit: "c272"}); err != nil {
		t.Fatal(err)
	}
	if ch := ChannelOf(home, ChannelName(bin, home, "v0.27.0-rc.2", "c272")); ch != ChannelRelease {
		t.Fatalf("a final built as an rc: %s", ch)
	}
	if err := SetChannel(home, ChannelBeta); err != nil {
		t.Fatal(err)
	}
	if ch := ChannelOf(home, ChannelName(bin, home, "v0.27.0-rc.2", "c272")); ch != ChannelBeta {
		t.Fatalf("a recorded channel: %s", ch)
	}
}

// An updater from before the record installed a promoted final: its
// update.json staged this build and saw the final on the release channel,
// so the final is the name. Anything else is the build tag.
func TestNames_InferredFromAnOlderUpdater(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "dun")
	for _, c := range []struct {
		staged, seen, build, want string
	}{
		{"v0.27.0-rc.2", "v0.27.0", "v0.27.0-rc.2", "v0.27.0"},
		{"v0.27.0-rc.2", "v0.26.0", "v0.27.0-rc.2", "v0.27.0-rc.2"}, // an rc installed from beta; the release seen is older
		{"v0.27.0-rc.1", "v0.27.0", "v0.27.0-rc.2", "v0.27.0-rc.2"}, // another build staged
		{"v0.27.0", "v0.27.0", "v0.27.0", "v0.27.0"},                // a final built as itself
		{"", "", "v0.27.0-rc.2", "v0.27.0-rc.2"},
	} {
		home := t.TempDir()
		if err := EditState(home, func(s *State) { s.Staged, s.Version = c.staged, c.seen }); err != nil {
			t.Fatal(err)
		}
		if got := ChannelName(bin, home, c.build, ""); got != c.want {
			t.Errorf("staged %s, seen %s, build %s: %q, want %q", c.staged, c.seen, c.build, got, c.want)
		}
	}
}

// Accepts (the publish check) by the release name: the release channel
// publishes a promoted final; an updater on an older release takes it; the
// rc's own build takes it as a rename; the final's takes nothing.
func TestNames_Accepts(t *testing.T) {
	srv, key, u := acpSetup(t)
	b := acpRelease(t, srv, key, "v0.27.0", promoted("v0.27.0-rc.2", "c272"))
	if err := u.Accepts("v0.27.0", b, ""); err != nil {
		t.Fatalf("from v0.19.0: %v", err)
	}
	u.Current, u.Commit = "v0.27.0-rc.2", "c272"
	if err := u.Accepts("v0.27.0", b, ""); err != nil {
		t.Fatalf("the rc's build: %v", err)
	}
	if err := WriteInstalled(u.Exe, Installed{Release: "v0.27.0", Build: "v0.27.0-rc.2", Commit: "c272"}); err != nil {
		t.Fatal(err)
	}
	if err := u.Accepts("v0.27.0", b, ""); err == nil || !strings.Contains(err.Error(), "nothing to take") {
		t.Fatalf("the final's build: %v", err)
	}
	bad := acpRelease(t, srv, key, "v0.28.0", promoted("v0.26.0-rc.1", ""))
	if err := u.Accepts("v0.28.0", bad, ""); err == nil || !strings.Contains(err.Error(), "another release") {
		t.Fatalf("another release's build: %v", err)
	}
}

// The managed dun (InstallNew): its folder is its build tag, and its
// record there names the release; a promoted final over the rc's folder
// renames it.
func TestNames_InstallNewRelabels(t *testing.T) {
	srv, key, u := acpSetup(t)
	u.Artifact, u.KeepPrevious = "dun", false
	dir := t.TempDir()
	dst := func(v string) string { return filepath.Join(dir, v, "dun") }
	if err := os.MkdirAll(filepath.Dir(dst("v0.27.0-rc.2")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst("v0.27.0-rc.2"), []byte("dun rc.2"), 0o755); err != nil {
		t.Fatal(err)
	}
	u.Current = "v0.27.0-rc.2"
	acpRelease(t, srv, key, "v0.27.0", promoted("v0.27.0-rc.2", "c272"))
	res, err := u.InstallNew(context.Background(), dst)
	if err != nil || res.Staged || res.Named != "v0.27.0" {
		t.Fatalf("%+v %v", res, err)
	}
	if got := ReleaseOf(dst("v0.27.0-rc.2"), "v0.27.0-rc.2", ""); got != "v0.27.0" {
		t.Fatalf("the managed dun's name: %q", got)
	}
	if b, _ := os.ReadFile(dst("v0.27.0-rc.2")); string(b) != "dun rc.2" {
		t.Fatalf("the relabel touched the binary: %q", b)
	}
}

// A newer updater reading an older manifest (equal versions, no commit):
// as before the two names.
func TestNames_OlderManifest(t *testing.T) {
	srv, key, u := acpSetup(t)
	acpRelease(t, srv, key, "v0.20.0", nil)
	if res, err := u.RunNow(context.Background()); err != nil || !res.Staged || res.To != "v0.20.0" || res.Named != "" {
		t.Fatalf("%+v %v", res, err)
	}
	u.Current = "v0.20.0"
	if u.ReleaseName() != "v0.20.0" {
		t.Fatalf("name %q", u.ReleaseName())
	}
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged || res.Named != "" {
		t.Fatalf("again: %+v %v", res, err)
	}
	// A record from before (none) and an older manifest: no rename either.
	_ = os.Remove(InstalledFile(u.Exe))
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged || res.Named != "" {
		t.Fatalf("no record: %+v %v", res, err)
	}
	if r, ok := ReadInstalled(u.Exe); !ok || r.Release != "v0.20.0" {
		t.Fatalf("the record written where there was none: %+v %v", r, ok)
	}
}

// An rc host with no record whose update.json saw a final built at its own
// tag (v0.26.0, the old way) is not named that final: on --channel release
// it installs it. (The inference names only the default channel.)
func TestNames_RCHostTakesAFinalBuiltTheOldWay(t *testing.T) {
	for _, seenBefore := range []bool{false, true} {
		srv, key, u := acpSetup(t)
		u.Current = "v0.26.0-rc.2"
		if err := EditState(u.Home, func(s *State) {
			s.Staged = "v0.26.0-rc.2"
			if seenBefore {
				s.Version, s.Published = "v0.26.0", "2026-12-11T00:00:00Z"
			}
		}); err != nil {
			t.Fatal(err)
		}
		if err := SetChannel(u.Home, ChannelRelease); err != nil {
			t.Fatal(err)
		}
		u.Channel = ChannelRelease
		acpRelease(t, srv, key, "v0.26.0", nil)
		res, err := u.RunNow(context.Background())
		if err != nil || !res.Staged || res.To != "v0.26.0" || res.Named != "" || res.Latest != "v0.26.0" {
			t.Fatalf("seen before %v: %+v %v", seenBefore, res, err)
		}
		if b, _ := os.ReadFile(u.Exe); string(b) != "dun-acp v0.26.0" {
			t.Fatalf("seen before %v: exe %q", seenBefore, b)
		}
		u.Current = "v0.26.0"
		if v, newer, err := u.Available(context.Background()); err != nil || v != "v0.26.0" || newer {
			t.Fatalf("seen before %v: after: %s %v %v", seenBefore, v, newer, err)
		}
	}
}

// A relabel whose record cannot be written fails the check and names
// nothing, so it is not reported as done.
func TestNames_RelabelWriteFails(t *testing.T) {
	srv, key, u := acpSetup(t)
	u.Current, u.Commit = "v0.27.0-rc.2", "c272"
	acpRelease(t, srv, key, "v0.27.0", promoted("v0.27.0-rc.2", "c272"))
	if err := os.Mkdir(InstalledFile(u.Exe), 0o755); err != nil { // a directory where the record goes
		t.Fatal(err)
	}
	res, err := u.RunNow(context.Background())
	if err == nil || res.Named != "" || res.Staged {
		t.Fatalf("%+v %v", res, err)
	}
}
