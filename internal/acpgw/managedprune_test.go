package acpgw

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/iodesystems/dun/internal/managedrun"
)

// An update keeps a version folder a running dund or engine uses
// (managedrun.Hold), beside current and previous: a dund started from
// v0.20.0 spawned its engines from there after the updater removed it
// (2026-12-23), and every prompt failed. A folder let go is removed by the
// next update.
func TestManagedPruneKeepsAVersionInUse(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no flock: current and previous only")
	}
	home := t.TempDir()
	starts := filepath.Join(t.TempDir(), "starts")
	rel := newRelease(t)
	m := rel.managed(t, filepath.Join(home, "agents"), home)
	install := func(v string) {
		t.Helper()
		rel.publish(t, v, starts, nil)
		if res, err := m.Install(context.Background(), nil); err != nil || !res.Staged || res.To != v {
			t.Fatalf("install %s: %+v %v", v, res, err)
		}
	}
	there := func(v string) bool {
		_, err := os.Stat(m.DunPath(v))
		return err == nil
	}
	install("v0.20.0")
	release := managedrun.Hold(m.DunPath("v0.20.0")) // dund serve's, at its start
	t.Cleanup(release)
	install("v0.21.0")
	install("v0.22.0") // v0.20.0 is neither current nor previous now
	if !there("v0.20.0") {
		t.Fatal("v0.20.0 was removed while a dund ran from it")
	}
	// What that dund moves to (dund.Service.FollowManaged).
	if p, v, ok := managedrun.Target(m.DunPath("v0.20.0")); !ok || v != "v0.22.0" || p != m.DunPath("v0.22.0") {
		t.Fatalf("target = %q %q %v", p, v, ok)
	}
	release() // it moved (a re-exec closes the lock)
	install("v0.23.0")
	if there("v0.20.0") || there("v0.21.0") || !there("v0.22.0") || !there("v0.23.0") {
		t.Fatalf("after the next update: 20 %v 21 %v 22 %v 23 %v", there("v0.20.0"), there("v0.21.0"), there("v0.22.0"), there("v0.23.0"))
	}
}
