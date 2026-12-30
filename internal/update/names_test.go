package update

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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

// A --user install (install.sh --user, trust-setup.sh) has no record:
// root places the binary and reads no file the user could write. dun-acp's
// first check, run as the user, writes it: the user's bin folder (0755,
// the user's), a final built at its own tag or a promoted rc's bytes,
// nothing downloaded, the binary untouched, the record the running user's.
func TestNames_SeparateUserFirstCheckRecords(t *testing.T) {
	for _, c := range []struct{ name, build, commit string }{
		{"final", "v0.27.0", ""},
		{"promoted", "v0.27.0-rc.2", "c272"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, key, u := acpSetup(t)
			home := t.TempDir() // /var/lib/dun
			bin := filepath.Join(home, ".local", "bin")
			if err := os.MkdirAll(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			u.Exe, u.Home = filepath.Join(bin, "dun-acp"), filepath.Join(home, ".config", "dun-acp")
			if err := os.WriteFile(u.Exe, []byte("dun-acp "+c.build), 0o755); err != nil {
				t.Fatal(err)
			}
			u.Current, u.Commit = c.build, c.commit
			var mut func(*Manifest)
			if c.build != "v0.27.0" {
				mut = promoted(c.build, c.commit)
			}
			acpRelease(t, srv, key, "v0.27.0", mut)
			if _, ok := ReadInstalled(u.Exe); ok {
				t.Fatal("a record before the check")
			}
			res, err := u.RunNow(context.Background())
			if err != nil || res.Staged {
				t.Fatalf("%+v %v", res, err)
			}
			if srv.hits[dunACPArchive] != 0 {
				t.Fatal("the first check downloaded the archive")
			}
			if b, _ := os.ReadFile(u.Exe); string(b) != "dun-acp "+c.build {
				t.Fatalf("the first check touched the binary: %q", b)
			}
			r, ok := ReadInstalled(u.Exe)
			if !ok || r.Release != "v0.27.0" || r.Build != c.build || r.Commit != c.commit {
				t.Fatalf("record: %+v %v", r, ok)
			}
			if got := u.ReleaseName(); got != "v0.27.0" {
				t.Fatalf("release name: %q", got)
			}
			fi, err := os.Stat(InstalledFile(u.Exe))
			if err != nil || fi.Mode().Perm() != 0o644 {
				t.Fatalf("record mode: %v %v", fi, err)
			}
			if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Getuid() {
				t.Fatalf("the record is not the running user's: %+v", fi.Sys())
			}
		})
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
	// The publish check release.yml's promote job runs (tools/check-accepts.sh,
	// on release and on rc): the rc's own published updater and the
	// unstable channel's take it on both, as a rename or an install.
	for _, c := range []struct{ cur, commit, ch string }{
		{"v0.27.0-rc.2", "c272", ChannelRelease}, {"v0.27.0-rc.2", "c272", ChannelRC},
		{"v0.27.0-rc.1", "c271", ChannelRC},
		{"v0.27.0-rc.2.dev.4.g1a2b3c4", "", ChannelRelease}, {"v0.27.0-rc.2.dev.4.g1a2b3c4", "", ChannelRC},
		{"v0.27.1-dev.1.g1a2b3c4", "", ChannelRelease},
	} {
		_, _, v := acpSetup(t)
		v.Current, v.Commit, v.Channel = c.cur, c.commit, c.ch
		if err := v.Accepts("v0.27.0", b, ""); err != nil {
			t.Errorf("%s on %s: %v", c.cur, c.ch, err)
		}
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

// The replay floor (docs/notes/build-once-promote.md "Promotion"): a host
// on rc.2's bytes renamed v0.27.0 (its record, from the release) follows
// beta, and beta-channel still serves rc.2 until the final's manifest
// replaces it there. Its own bytes are no replay: nothing is refused,
// staged or renamed. A build that is not that manifest's is held to its
// release name: v0.27.0 built at its own tag refuses rc.2 as a replay.
func TestNames_FloorIsTheBuildForItsOwnBytes(t *testing.T) {
	srv, key, u := chanSetup(t, "v0.27.0-rc.2", ChannelBeta)
	u.Commit = "c272"
	if err := WriteInstalled(u.Exe, Installed{Release: "v0.27.0", Build: "v0.27.0-rc.2", Commit: "c272"}); err != nil {
		t.Fatal(err)
	}
	rcRelease(t, srv, key, "v0.27.0-rc.2", unstableDay, promoted("v0.27.0-rc.2", "c272"))
	res, err := u.RunNow(context.Background())
	if err != nil || res.Staged || res.Named != "" {
		t.Fatalf("its own bytes on beta: %+v %v", res, err)
	}
	if got := u.ReleaseName(); got != "v0.27.0" {
		t.Fatalf("the name after: %q", got)
	}
	exeIs(t, u, "dun-acp v0.27.0-rc.2")
	// The final's manifest on beta-channel: its own bytes again, nothing to do.
	rcRelease(t, srv, key, "v0.27.0", unstableDay.Add(time.Hour), promoted("v0.27.0-rc.2", "c272"))
	if res, err := u.RunNow(context.Background()); err != nil || res.Staged || res.Named != "" {
		t.Fatalf("the final on beta: %+v %v", res, err)
	}
	// Another commit's rc.2 is not this build: the release name is the floor.
	srv, key, u = chanSetup(t, "v0.27.0-rc.2", ChannelBeta)
	u.Commit = "c272"
	if err := WriteInstalled(u.Exe, Installed{Release: "v0.27.0", Build: "v0.27.0-rc.2", Commit: "c272"}); err != nil {
		t.Fatal(err)
	}
	rcRelease(t, srv, key, "v0.27.0-rc.2", unstableDay, promoted("v0.27.0-rc.2", "other"))
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "older than this build v0.27.0 (a replay?)") {
		t.Fatalf("another commit's rc.2: %v", err)
	}
	// v0.27.0 built at its own tag: rc.2 is a replay.
	srv, key, u = chanSetup(t, "v0.27.0", ChannelBeta)
	rcRelease(t, srv, key, "v0.27.0-rc.2", unstableDay, nil)
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "older than this build v0.27.0 (a replay?)") {
		t.Fatalf("a final's own build: %v", err)
	}
	exeIs(t, u, "dun-acp v0.27.0")
}
