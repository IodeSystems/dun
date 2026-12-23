package managedrun

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// layout makes <root>/<v>/dun for each version and managed.json naming cur.
func layout(t *testing.T, cur string, versions ...string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "dun")
	for _, v := range versions {
		if err := os.MkdirAll(filepath.Join(root, v), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, v, "dun"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, StateFile), []byte(`{"current": "`+cur+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestTarget(t *testing.T) {
	root := layout(t, "v0.2.0", "v0.1.0", "v0.2.0")
	old := filepath.Join(root, "v0.1.0", "dun")
	if p, v, ok := Target(old); !ok || v != "v0.2.0" || p != filepath.Join(root, "v0.2.0", "dun") {
		t.Fatalf("Target(old) = %q %q %v", p, v, ok)
	}
	if _, _, ok := Target(filepath.Join(root, "v0.2.0", "dun")); ok {
		t.Fatal("current moves nowhere")
	}
	// Its own folder gone (the updater removed it): still moves.
	if err := os.RemoveAll(filepath.Join(root, "v0.1.0")); err != nil {
		t.Fatal(err)
	}
	if _, v, ok := Target(old); !ok || v != "v0.2.0" {
		t.Fatalf("Target(removed) = %q %v", v, ok)
	}
	// Not a managed dun: a person's install, a build tree.
	if _, _, ok := Target(filepath.Join(t.TempDir(), "v0.1.0", "dun")); ok {
		t.Fatal("unmanaged moved")
	}
	// Current's file missing: nowhere to move.
	if err := os.Remove(filepath.Join(root, "v0.2.0", "dun")); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := Target(old); ok {
		t.Fatal("moved to a missing current")
	}
}

func TestHoldMakesInUse(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no flock")
	}
	root := layout(t, "v0.2.0", "v0.1.0", "v0.2.0")
	dir := filepath.Join(root, "v0.1.0")
	if busy, unlock := InUse(dir); busy {
		t.Fatal("in use before any hold")
	} else {
		unlock()
	}
	release := Hold(filepath.Join(dir, "dun"))
	if busy, _ := InUse(dir); !busy {
		t.Fatal("held, not in use")
	}
	release()
	busy, unlock := InUse(dir)
	if busy {
		t.Fatal("in use after release")
	}
	unlock()
	// An unmanaged dun makes no file beside it.
	plain := filepath.Join(t.TempDir(), "dun")
	Hold(plain)()
	if _, err := os.Stat(filepath.Join(filepath.Dir(plain), lockName)); err == nil {
		t.Fatal("a lock file beside an unmanaged dun")
	}
}
