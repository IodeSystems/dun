package update

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func newChecker(srv *server, key testKey, home string, now *time.Time) *Checker {
	return &Checker{ManifestURL: srv.URL + "/latest/dun-manifest.json", Keys: []PublicKey{key.pub}, Home: home,
		Fetch: fetch, Every: 6 * time.Hour, Backoff: 15 * time.Minute, Now: func() time.Time { return *now }}
}

// One check, cached: fetched when due and never in between; a failure
// backs off, doubling, up to Every.
func TestChecker_CachesAndBacksOff(t *testing.T) {
	srv, key, _, home := setup(t)
	acpRelease(t, srv, key, "v0.20.0", nil)
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	c := newChecker(srv, key, home, &now)
	ctx := context.Background()
	got := c.Get(ctx)
	if got.Err != nil || got.Manifest == nil || got.Manifest.Version != "v0.20.0" {
		t.Fatalf("first: %+v", got)
	}
	hits := func() int { srv.mu.Lock(); defer srv.mu.Unlock(); return srv.hits["/latest/dun-manifest.json"] }
	if hits() != 1 {
		t.Fatalf("%d fetches", hits())
	}
	now = now.Add(time.Hour)
	if c.Due() || c.Get(ctx).Manifest == nil || hits() != 1 {
		t.Fatalf("not due: %d fetches", hits())
	}
	// Forced: at most once a minute.
	c.Force(ctx)
	if hits() != 2 {
		t.Fatalf("forced: %d", hits())
	}
	c.Force(ctx)
	if hits() != 2 {
		t.Fatalf("forced twice within a minute: %d", hits())
	}
	now = now.Add(6 * time.Hour)
	if !c.Due() {
		t.Fatal("due after Every")
	}
	// The network fails: the manifest is kept (still right), the next try
	// backs off 15m, 30m, 1h…
	srv.mu.Lock()
	delete(srv.files, "/latest/dun-manifest.json")
	srv.mu.Unlock()
	got = c.Get(ctx)
	if got.Err == nil || got.Manifest == nil || got.Next.Sub(now) != 15*time.Minute {
		t.Fatalf("offline: %+v", got)
	}
	now = now.Add(15 * time.Minute)
	if got = c.Get(ctx); got.Next.Sub(now) != 30*time.Minute {
		t.Fatalf("second failure: next in %s", got.Next.Sub(now))
	}
	for range 10 {
		now = got.Next
		got = c.Get(ctx)
	}
	if got.Next.Sub(now) != 6*time.Hour {
		t.Fatalf("capped at Every: %s", got.Next.Sub(now))
	}
}

// A manifest that does not verify leaves no update info, not wrong info.
func TestChecker_BadSignatureForgets(t *testing.T) {
	srv, key, _, home := setup(t)
	acpRelease(t, srv, key, "v0.20.0", nil)
	now := time.Now()
	c := newChecker(srv, key, home, &now)
	if c.Get(context.Background()).Manifest == nil {
		t.Fatal("no manifest")
	}
	other := newKey(t)
	acpRelease(t, srv, other, "v0.21.0", nil) // signed by a key this build does not trust
	now = now.Add(7 * time.Hour)
	got := c.Get(context.Background())
	if got.Manifest != nil || got.Err == nil || !IsVerify(got.Err) {
		t.Fatalf("bad signature: %+v", got)
	}
}

// A manifest older than the one the update timer saw is a replay.
func TestChecker_Replay(t *testing.T) {
	srv, key, _, home := setup(t)
	acpRelease(t, srv, key, "v0.20.0", nil)
	if err := saveState(StateFile(home), State{Version: "v0.21.0"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	got := newChecker(srv, key, home, &now).Get(context.Background())
	if got.Manifest != nil || !IsVerify(got.Err) {
		t.Fatalf("replay: %+v", got)
	}
	if b, _ := os.ReadFile(StateFile(home)); len(b) == 0 {
		t.Fatal("state removed")
	}
	if LoadState(StateFile(home)).Version != "v0.21.0" {
		t.Fatal("the checker records nothing")
	}
}

// Callers at once share one check.
func TestChecker_OneAtATime(t *testing.T) {
	srv, key, _, home := setup(t)
	acpRelease(t, srv, key, "v0.20.0", nil)
	c := &Checker{ManifestURL: srv.URL + "/latest/dun-manifest.json", Keys: []PublicKey{key.pub}, Home: home, Fetch: fetch}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); c.Get(context.Background()) }()
	}
	wg.Wait()
	srv.mu.Lock()
	n := srv.hits["/latest/dun-manifest.json"]
	srv.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d fetches", n)
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct{ cur, latest, want string }{
		{"v0.19.0", "v0.20.0", "available"},
		{"v0.20.0", "v0.20.0", "current"},
		{"v0.21.0", "v0.20.0", "newer"},
		{"v0.19.0-27-gabc1234", "v0.20.0", "available"},
		{"dev", "v0.20.0", "unknown"},
		{"v0.20.0", "", "unknown"},
	} {
		if got := Compare(c.cur, c.latest); got != c.want {
			t.Errorf("Compare(%q, %q) = %q, want %q", c.cur, c.latest, got, c.want)
		}
	}
}

// The unstable channel's check: the unsigned manifest, checked as
// ParseUnstable checks it, one older than the timer saw refused, and
// nothing recorded.
func TestChecker_Unstable(t *testing.T) {
	srv, _, _, home := setup(t)
	unstableRelease(t, srv, "v0.20.4-dev.9.gabc", unstableDay, nil)
	now := time.Now()
	c := &Checker{Channel: ChannelUnstable, UnstableURL: srv.URL + unstablePath, Home: home, Fetch: fetch, Now: func() time.Time { return now }}
	got := c.Get(context.Background())
	if got.Err != nil || got.Manifest == nil || got.Manifest.Version != "v0.20.4-dev.9.gabc" {
		t.Fatalf("unstable: %+v", got)
	}
	if LoadState(StateFile(home)).UnstableVersion != "" {
		t.Fatal("the checker records nothing")
	}
	if err := saveState(StateFile(home), State{UnstableVersion: "v0.20.4-dev.10.gdef"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(7 * time.Hour)
	if got := c.Get(context.Background()); got.Manifest != nil || !IsVerify(got.Err) {
		t.Fatalf("an older one: %+v", got)
	}
	// A manifest that does not say unstable is refused.
	unstableRelease(t, srv, "v0.20.4-dev.11.g123", unstableDay, func(m *Manifest) { m.Channel = "" })
	now = now.Add(7 * time.Hour)
	if got := c.Get(context.Background()); got.Manifest != nil || !IsVerify(got.Err) {
		t.Fatalf("not marked unstable: %+v", got)
	}
}

// The beta channel's check: the signed rc manifest, verified as a
// release's, one older than the timer saw (rc_version) refused; the
// release's check refuses an rc at its URL.
func TestChecker_Beta(t *testing.T) {
	srv, key, _, home := setup(t)
	rcRelease(t, srv, key, "v0.21.0-rc.2", unstableDay, nil)
	now := time.Now()
	c := &Checker{Channel: ChannelBeta, RCURL: srv.URL + rcPath, Keys: []PublicKey{key.pub}, Home: home, Fetch: fetch, Now: func() time.Time { return now }}
	got := c.Get(context.Background())
	if got.Err != nil || got.Manifest == nil || got.Manifest.Version != "v0.21.0-rc.2" {
		t.Fatalf("beta: %+v", got)
	}
	if err := saveState(StateFile(home), State{RCVersion: "v0.21.0-rc.3"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(7 * time.Hour)
	if got := c.Get(context.Background()); got.Manifest != nil || !IsVerify(got.Err) {
		t.Fatalf("an older rc: %+v", got)
	}
	other := newKey(t)
	c = &Checker{Channel: ChannelBeta, RCURL: srv.URL + rcPath, Keys: []PublicKey{other.pub}, Home: t.TempDir(), Fetch: fetch}
	if got := c.Get(context.Background()); got.Manifest != nil || !IsVerify(got.Err) {
		t.Fatalf("signed with another key: %+v", got)
	}
	acpRelease(t, srv, key, "v0.21.0-rc.2", nil)
	r := &Checker{ManifestURL: srv.URL + "/latest/dun-manifest.json", Keys: []PublicKey{key.pub}, Home: t.TempDir(), Fetch: fetch}
	if got := r.Get(context.Background()); got.Manifest != nil || got.Err == nil || !strings.Contains(got.Err.Error(), "not a release's") {
		t.Fatalf("an rc at the release URL: %+v", got)
	}
}
