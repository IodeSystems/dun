package update

import (
	"context"
	"os"
	"strings"
	"testing"
)

// The new channel names (docs/decisions.md "Channels dev, rc, release",
// step 1): dev is unstable and rc is beta, wherever a channel is read; only
// the old names are written, so a build that knows only them reads it.
func TestChannelNames(t *testing.T) {
	for c, want := range map[string]string{
		ChannelDev: ChannelUnstable, ChannelRC: ChannelBeta, ChannelUnstable: ChannelUnstable,
		ChannelBeta: ChannelBeta, ChannelRelease: ChannelRelease, "nightly": "nightly", "": "",
	} {
		if got := CanonicalChannel(c); got != want {
			t.Errorf("CanonicalChannel(%q) = %q, want %q", c, got, want)
		}
		if valid := ValidChannel(c); valid != (want != "nightly" && want != "") {
			t.Errorf("ValidChannel(%q) = %v", c, valid)
		}
	}
	// --channel dev and --channel rc record the old names.
	for c, want := range map[string]string{ChannelDev: ChannelUnstable, ChannelRC: ChannelBeta} {
		home := t.TempDir()
		if err := SetChannel(home, c); err != nil {
			t.Fatal(err)
		}
		if raw := loadRawState(StateFile(home)); raw.Channel != want || raw.Channels != 3 || raw.FromOldBeta {
			t.Fatalf("SetChannel(%s) wrote %+v", c, raw)
		}
		if got := ChannelOf(home, "v0.27.0"); got != want {
			t.Fatalf("SetChannel(%s): follows %q", c, got)
		}
	}
	// An update.json naming the new names (as step 2 may write it) is read
	// so: ReadChannel leaves it as it is, its owner rewrites it in the old
	// words. "rc" is never the old "beta" (the dev builds), whatever
	// "channels" says.
	for c, want := range map[string]string{ChannelDev: ChannelUnstable, ChannelRC: ChannelBeta} {
		home := t.TempDir()
		raw := `{"checked":"2026-12-18T00:00:00Z","channel":"` + c + `"}`
		if err := os.WriteFile(StateFile(home), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ReadChannel(home, "v0.27.0"); got != want {
			t.Fatalf("ReadChannel of %q: %q", c, got)
		}
		if b, _ := os.ReadFile(StateFile(home)); string(b) != raw {
			t.Fatalf("ReadChannel wrote %s", b)
		}
		if got := ChannelOf(home, "v0.27.0"); got != want {
			t.Fatalf("ChannelOf of %q: %q", c, got)
		}
		if st := loadRawState(StateFile(home)); st.Channel != want || st.FromOldBeta {
			t.Fatalf("%q rewritten as %+v", c, st)
		}
	}
	for _, c := range []struct {
		ch, v string
		want  bool
	}{
		{ChannelDev, "v0.27.1-dev.1.gabc", true}, {ChannelDev, "v0.27.0-rc.1", false},
		{ChannelRC, "v0.27.0-rc.1", true}, {ChannelRC, "v0.27.0", true}, {ChannelRC, "v0.27.1-dev.1.gabc", false},
	} {
		if got := Publishes(c.ch, c.v); got != c.want {
			t.Errorf("Publishes(%s, %s) = %v", c.ch, c.v, got)
		}
	}
}

// An updater following dev is one following unstable; one following rc is
// one following beta.
func TestUpdater_NewNames(t *testing.T) {
	srv, _, u := chanSetup(t, "v0.20.3", ChannelDev)
	unstableRelease(t, srv, "v0.20.4-dev.7.g1a2b3c4", unstableDay, nil)
	if res, err := u.RunNow(context.Background()); err != nil || res.To != "v0.20.4-dev.7.g1a2b3c4" {
		t.Fatalf("on dev: %+v %v", res, err)
	}
	if err := u.CheckChannel(context.Background(), ChannelDev); err != nil {
		t.Fatalf("CheckChannel dev: %v", err)
	}
	srv, key, u := chanSetup(t, "v0.20.3", ChannelRC)
	rcRelease(t, srv, key, "v0.21.0-rc.1", unstableDay, nil)
	if res, err := u.RunNow(context.Background()); err != nil || res.To != "v0.21.0-rc.1" {
		t.Fatalf("on rc: %+v %v", res, err)
	}
	if srv.hits[unstablePath] != 0 || srv.hits["/latest/dun-manifest.json"] != 0 {
		t.Fatalf("rc read another channel: %v", srv.hits)
	}
}

// A manifest may say the new names: the unstable one "dev", a signed rc
// one "rc". The release channel refuses an "rc" manifest even with a
// final's version.
func TestManifest_NewNames(t *testing.T) {
	srv, _, u := chanSetup(t, "v0.20.3", ChannelUnstable)
	unstableAt(t, srv, unstablePath, ChannelDev, "v0.20.4-dev.7.g1a2b3c4", unstableDay, nil)
	if res, err := u.RunNow(context.Background()); err != nil || res.To != "v0.20.4-dev.7.g1a2b3c4" {
		t.Fatalf(`"channel": "dev": %+v %v`, res, err)
	}
	// Never at the old dev builds' name, which only the old code reads.
	b := unstableAt(t, srv, legacyPath, ChannelDev, "v0.26.1-beta.50.gabc", unstableDay, nil)
	if _, err := ParseUnstable(b, srv.URL+legacyPath); err == nil || !strings.Contains(err.Error(), "says channel") {
		t.Fatalf(`"dev" at the old name: %v`, err)
	}
	srv, key, u := chanSetup(t, "v0.20.3", ChannelBeta)
	rcRelease(t, srv, key, "v0.21.0-rc.1", unstableDay, func(m *Manifest) { m.Channel = ChannelRC })
	if res, err := u.RunNow(context.Background()); err != nil || res.To != "v0.21.0-rc.1" {
		t.Fatalf(`"channel": "rc" on beta: %+v %v`, res, err)
	}
	srv, key, u = chanSetup(t, "v0.20.3", ChannelRelease)
	acpRelease(t, srv, key, "v0.21.0", func(m *Manifest) { m.Channel = ChannelRC })
	if _, err := u.RunNow(context.Background()); err == nil || !strings.Contains(err.Error(), "not a release's") {
		t.Fatalf(`"channel": "rc" at the release URL: %v`, err)
	}
	exeIs(t, u, "dun-acp v0.20.3")
}

// Accepts: the publish check. dev.487 (2026-12-18) would have been asked
// whether it takes rc.2.dev.N; this code says yes, by name and by manifest,
// and says no to what an update refuses. Nothing is fetched or recorded.
func TestAccepts(t *testing.T) {
	srv, key, u := chanSetup(t, "v0.26.0-dev.487.g0f26ef1", ChannelUnstable)
	b := unstableRelease(t, srv, "v0.26.0-rc.2.dev.565.g0245469", unstableDay, nil)
	srv.hits = map[string]int{}
	if err := u.Accepts("v0.26.0-rc.2.dev.565.g0245469", nil, ""); err != nil {
		t.Fatalf("by name: %v", err)
	}
	if err := u.Accepts("v0.26.0-rc.2.dev.565.g0245469", b, ""); err != nil {
		t.Fatalf("by manifest: %v", err)
	}
	if len(srv.hits) != 0 {
		t.Fatalf("Accepts fetched: %v", srv.hits)
	}
	if _, err := os.Stat(StateFile(u.Home)); err == nil {
		t.Fatal("Accepts wrote update.json")
	}
	refuse := func(u *Updater, v string, body []byte, sig, want string) {
		t.Helper()
		if err := u.Accepts(v, body, sig); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: want %q, got %v", v, want, err)
		}
	}
	refuse(u, "v0.26.0-rc.2.dev.565.g0245469", b[:len(b)/2], "", "manifest")
	refuse(u, "v0.26.0-rc.2.dev.566.g0245469", b, "", "not v0.26.0-rc.2.dev.566.g0245469's")
	refuse(u, "v0.26.0-dev.400.gabc", nil, "", "a downgrade is refused")
	refuse(u, "v0.26.0-dev.487.g0f26ef1", nil, "", "nothing to take")
	refuse(u, "v0.26.0-rc.3", nil, "", "not a build the unstable channel publishes")
	refuse(u, "v0.26", nil, "", "the version")
	other := unstableRelease(t, srv, "v0.26.0-rc.2.dev.570.gabc", unstableDay, func(m *Manifest) { m.Channel = "" })
	refuse(u, "v0.26.0-rc.2.dev.570.gabc", other, "", "says channel")
	plat := *u
	plat.Platform = "plan9_mips"
	refuse(&plat, "v0.26.0-rc.2.dev.565.g0245469", b, "", "no dun-acp for plan9_mips")
	// A development build takes nothing.
	dev := *u
	dev.Current = "dev"
	refuse(&dev, "v0.26.0-rc.2.dev.565.g0245469", nil, "", "development build")
	// Leaving: a release switched to unstable takes any dev build.
	rel := *u
	rel.Current = "v0.27.0"
	if err := rel.Accepts("v0.26.0-rc.2.dev.565.g0245469", b, ""); err != nil {
		t.Fatalf("a release switching to unstable: %v", err)
	}
	// A signed channel: the signature when given, checked with the keys.
	srv, key, u = chanSetup(t, "v0.20.3", ChannelRC)
	rb := rcRelease(t, srv, key, "v0.21.0-rc.1", unstableDay, nil)
	sig := Sign(key.priv, key.pub.ID, rb, "dun v0.21.0-rc.1 manifest")
	if err := u.Accepts("v0.21.0-rc.1", rb, sig); err != nil {
		t.Fatalf("a signed rc: %v", err)
	}
	if err := u.Accepts("v0.21.0-rc.1", rb, ""); err != nil {
		t.Fatalf("an rc, unsigned yet: %v", err)
	}
	o := newKey(t)
	refuse(u, "v0.21.0-rc.1", rb, Sign(o.priv, o.pub.ID, rb, "dun v0.21.0-rc.1 manifest"), "signature")
	u.Channel = ChannelRelease
	refuse(u, "v0.21.0-rc.1", rb, sig, "not a release's")
}
