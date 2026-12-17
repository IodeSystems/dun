package harness

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/dunhome"
)

// A session archived and restored is where it was, file for file; the
// session beside it is never touched.
func TestArchiveSessionRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DUN_HOME", home)
	ws := t.TempDir()
	id, other := "20261211-100000", "20261211-100001"
	dir := newEmptySession(t, ws, id)
	newEmptySession(t, ws, other)
	if err := os.WriteFile(PendingFile(SessionFile(ws, id)), []byte(`{"call_id":"c1","ask_id":"a1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := SessionOpenWork(ws, id); len(got) != 1 {
		t.Fatalf("open work %v", got)
	}
	before := lsTree(t, dir)
	paths := SessionPaths(ws, id)
	if len(paths) < 5 {
		t.Fatalf("paths %v", paths)
	}
	archive := filepath.Join(dunhome.Dir(), "sessions-archive")
	day := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	dst, err := ArchiveSession(archive, dunhome.Dir(), ws, id, day)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		if _, err := os.Lstat(p); err == nil {
			t.Fatalf("%s still there", p)
		}
	}
	if len(SessionPaths(ws, other)) == 0 {
		t.Fatal("the other session went too")
	}
	list := ArchivedSessions(archive)
	if len(list) != 1 || list[0].Manifest.ID != id || list[0].Day != "2026-12-17" || list[0].Dir != dst {
		t.Fatalf("archived %+v", list)
	}
	if _, err := RestoreSession(dst); err != nil {
		t.Fatal(err)
	}
	if after := lsTree(t, dir); !slices.Equal(before, after) {
		t.Fatalf("restored %v, was %v", after, before)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("archive left: %v", err)
	}
}

// A delete removes exactly the session's paths.
func TestDeleteSessionRemovesItsFiles(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	id, other := "20261211-100000", "20261211-100001"
	newEmptySession(t, ws, id)
	newEmptySession(t, ws, other)
	keep := SessionPaths(ws, other)
	removed, err := DeleteSession(ws, id)
	if err != nil || len(removed) == 0 {
		t.Fatalf("removed %v, %v", removed, err)
	}
	if left := SessionPaths(ws, id); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
	if got := SessionPaths(ws, other); !slices.Equal(got, keep) {
		t.Fatalf("the other session: %v, was %v", got, keep)
	}
}
