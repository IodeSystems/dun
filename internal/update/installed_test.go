package update

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// promoted is a final whose artifacts are an rc's bytes: the manifest names
// release final, each artifact built as rc at commit
// (docs/notes/build-once-promote.md).
func promoted(rc, commit string) func(*Manifest) {
	return func(m *Manifest) {
		for n, a := range m.Artifacts {
			a.Version, a.Commit = rc, commit
			m.Artifacts[n] = a
		}
	}
}

func TestInstalled_ReleaseOf(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "dun")
	if got := ReleaseOf(bin, "v0.27.0-rc.2", "abc"); got != "" {
		t.Fatalf("no record: %q", got)
	}
	if err := WriteInstalled(bin, Installed{Release: "v0.27.0", Build: "v0.27.0-rc.2", Commit: "abc"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ build, commit, want string }{
		{"v0.27.0-rc.2", "abc", "v0.27.0"},
		{"v0.27.0-rc.2", "", "v0.27.0"}, // a build with no commit stamped
		{"v0.27.0-rc.2", "def", ""},     // another commit's build
		{"v0.27.0-rc.3", "abc", ""},     // another build put there (make install, a copy)
		{"v0.28.0-dev.1.gabc", "", ""},  // a dev build over a release
	} {
		if got := ReleaseOf(bin, c.build, c.commit); got != c.want {
			t.Errorf("ReleaseOf(%s, %s) = %q, want %q", c.build, c.commit, got, c.want)
		}
	}
	if err := os.WriteFile(InstalledFile(bin), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ReleaseOf(bin, "v0.27.0-rc.2", "abc"); got != "" {
		t.Fatalf("a record that does not parse: %q", got)
	}
}

// Every install writes the record beside the binary: dun-acp's self-update
// (RunNow, with .prev), and Rollback swaps the records with the binaries.
func TestInstalled_RunNowAndRollback(t *testing.T) {
	srv, key, u := acpSetup(t)
	acpRelease(t, srv, key, "v0.20.0", func(m *Manifest) {
		a := m.Artifacts["dun-acp"]
		a.Commit = "c20"
		m.Artifacts["dun-acp"] = a
	})
	if res, err := u.RunNow(context.Background()); err != nil || !res.Staged {
		t.Fatalf("%+v %v", res, err)
	}
	r, ok := ReadInstalled(u.Exe)
	if !ok || r.Release != "v0.20.0" || r.Build != "v0.20.0" || r.Commit != "c20" || r.SHA256 == "" || r.At.IsZero() {
		t.Fatalf("record: %+v %v", r, ok)
	}
	if _, ok := ReadInstalled(u.Exe + PrevSuffix); ok {
		t.Fatal("the build kept had no record, and has one")
	}
	u.Current = "v0.20.0"
	acpRelease(t, srv, key, "v0.21.0", nil)
	if res, err := u.RunNow(context.Background()); err != nil || !res.Staged {
		t.Fatalf("%+v %v", res, err)
	}
	if r, _ := ReadInstalled(u.Exe); r.Release != "v0.21.0" {
		t.Fatalf("record after v0.21.0: %+v", r)
	}
	if r, _ := ReadInstalled(u.Exe + PrevSuffix); r.Release != "v0.20.0" || r.Commit != "c20" {
		t.Fatalf("prev's record: %+v", r)
	}
	if err := Rollback(u.Exe); err != nil {
		t.Fatal(err)
	}
	if r, _ := ReadInstalled(u.Exe); r.Release != "v0.20.0" {
		t.Fatalf("rolled back, record %+v", r)
	}
	if r, _ := ReadInstalled(u.Exe + PrevSuffix); r.Release != "v0.21.0" {
		t.Fatalf("rolled back, prev's record %+v", r)
	}
	if err := Rollback(u.Exe); err != nil {
		t.Fatal(err)
	}
	if r, _ := ReadInstalled(u.Exe); r.Release != "v0.21.0" {
		t.Fatalf("rolled forward, record %+v", r)
	}
}

// Rollback to a build that had no record leaves the binary with none.
func TestInstalled_RollbackToNoRecord(t *testing.T) {
	srv, key, u := acpSetup(t)
	acpRelease(t, srv, key, "v0.20.0", nil)
	if _, err := u.RunNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(u.Exe); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadInstalled(u.Exe); ok {
		t.Fatal("the build rolled back to had no record, and has one")
	}
	if r, _ := ReadInstalled(u.Exe + PrevSuffix); r.Release != "v0.20.0" {
		t.Fatalf("prev's record %+v", r)
	}
}

// InstallNew (the managed dun) and Switch (/upgrade --channel=release)
// write it too. A promoted final names release v0.27.0, build rc.2.
func TestInstalled_InstallNewAndSwitch(t *testing.T) {
	srv, key, u := acpSetup(t)
	u.Artifact, u.KeepPrevious, u.Current = "dun", false, ""
	dir := t.TempDir()
	dst := func(v string) string { return filepath.Join(dir, v, "dun") }
	acpRelease(t, srv, key, "v0.27.0", promoted("v0.27.0-rc.2", "c272"))
	if res, err := u.InstallNew(context.Background(), dst); err != nil || !res.Staged {
		t.Fatalf("%+v %v", res, err)
	}
	if got := ReleaseOf(dst("v0.27.0-rc.2"), "v0.27.0-rc.2", "c272"); got != "v0.27.0" {
		t.Fatalf("the managed dun's release name: %q", got)
	}
	exe := filepath.Join(t.TempDir(), "bin", "dun")
	s := newUpdater(srv, []PublicKey{key.pub}, "v0.27.0-dev.3.gabc", exe, t.TempDir())
	if res, err := s.Switch(context.Background()); err != nil || !res.Staged {
		t.Fatalf("switch: %+v %v", res, err)
	}
	if got := ReleaseOf(exe, "v0.27.0-rc.2", "c272"); got != "v0.27.0" {
		t.Fatalf("the switched dun's release name: %q", got)
	}
}

// A promoted manifest as an older client reads it: the same fields (an
// artifact's "commit" is new and ignored: ParseManifest has decoded without
// DisallowUnknownFields since v0.1.1, v0.25.0 and v0.26.0-rc.2 included),
// and its decision is theirs (oldDecides: the top version for the channel
// and the floor, the artifact's version against its own stamp). So it
// installs the rc's bytes once, from any older build, on release and on
// beta, and on the rc's build takes nothing: no reinstall loop. The next
// check runs the new build's code.
func TestPromoted_OldClients(t *testing.T) {
	srv, key, _ := acpSetup(t)
	b := acpRelease(t, srv, key, "v0.27.0", promoted("v0.27.0-rc.2", "c272"))
	var old struct {
		Version   string `json:"version"`
		Artifacts map[string]struct {
			Version string `json:"version"`
		} `json:"artifacts"`
	}
	if err := json.NewDecoder(bytes.NewReader(b)).Decode(&old); err != nil {
		t.Fatal(err)
	}
	if old.Version != "v0.27.0" || old.Artifacts["dun"].Version != "v0.27.0-rc.2" {
		t.Fatalf("old view: %+v", old)
	}
	if _, err := ParseManifest(b); err != nil {
		t.Fatalf("this build refuses it: %v", err)
	}
	m, err := ParseManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	// On release (releases/latest) and on beta (beta-channel, which
	// sign-release.sh republishes with the final's signed manifest).
	for _, c := range []struct {
		channel, cur string
		install      bool
	}{
		{ChannelRelease, "v0.25.0", true},
		{ChannelRelease, "v0.26.0-rc.2", true}, // an rc on release: leaving, any version
		{ChannelRelease, "v0.26.0", true},
		{ChannelBeta, "v0.26.0-rc.2", true},
		{ChannelBeta, "v0.27.0-rc.1", true},
		{ChannelRelease, "v0.27.0-rc.2", false}, // its own bytes: nothing, no loop
		{ChannelBeta, "v0.27.0-rc.2", false},
	} {
		got, err := oldDecides(c.channel, c.cur, m)
		if err != nil || got != c.install {
			t.Errorf("an older updater on %s, %s: installs %v (%v), want %v", c.cur, c.channel, got, err, c.install)
		}
	}
}

// oldDecides is what v0.25.0's and v0.26.0-rc.2's RunNow decide on the
// verified manifest m for dun-acp (git show v0.26.0-rc.2:internal/update/
// updater.go, verifiedSigned and RunNow; v0.25.0's release channel is
// the same): the release channel refuses an rc's or a dev build's top
// version; the floor is the top version against the build's stamp unless
// the build is leaving its channel; then the artifact's version against
// the stamp, equal is nothing, older a downgrade unless leaving.
func oldDecides(channel, cur string, m *Manifest) (bool, error) {
	cv, err := ParseVersion(cur)
	if err != nil {
		return false, err
	}
	publishes := func(ch, v string) bool { // v0.26.0-rc.2's Publishes
		if ch == ChannelBeta {
			return !IsUnstable(v)
		}
		return !IsUnstable(v) && !IsRC(v)
	}
	leaving := !publishes(channel, cur)
	if channel != ChannelBeta && (IsRC(m.Version) || IsUnstable(m.Version)) {
		return false, fmt.Errorf("the release manifest is %s's, not a release's", m.Version)
	}
	mv, _ := ParseVersion(m.Version)
	if !leaving && mv.Compare(cv) < 0 {
		return false, fmt.Errorf("the manifest is %s, older than this build %s (a replay?)", m.Version, cur)
	}
	av, err := ParseVersion(m.Artifacts["dun-acp"].Version)
	if err != nil {
		return false, err
	}
	switch c := av.Compare(cv); {
	case c == 0:
		return false, nil
	case c < 0 && !leaving:
		return false, fmt.Errorf("a downgrade is refused")
	}
	return true, nil
}
