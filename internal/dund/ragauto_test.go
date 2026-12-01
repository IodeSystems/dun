package dund

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/ragd"
)

func TestRagAutoPinnedSchedule(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	clock := time.Unix(1_700_000_000, 0)
	var got []string
	queued := false
	var size int64
	au := &ragAuto{due: map[string]time.Time{}, now: func() time.Time { return clock }, logf: func(string, ...any) {},
		load: func() ragAutoCfg {
			return ragAutoCfg{Caps: ragd.Caps{}, Pinned: []string{a, b, filepath.Join(a, "gone")}, Every: time.Hour, MaxMB: 1024}
		},
		index:   func(root string) error { got = append(got, filepath.Base(root)); return nil },
		queued:  func() bool { return queued },
		size:    func(string) int64 { return size },
		setCaps: func(ragd.Caps) {}}
	check := func(when string, want ...string) {
		t.Helper()
		got = nil
		au.tick()
		if len(got) != len(want) || (len(want) == 1 && got[0] != want[0]) {
			t.Fatalf("%s: indexed %v, want %v", when, got, want)
		}
	}
	check("start, first", filepath.Base(a))
	check("start, second (one per tick)", filepath.Base(b))
	check("the missing one is skipped, nothing else is due")
	queued = true
	clock = clock.Add(61 * time.Minute)
	check("an hour on, but a session job waits")
	queued = false
	check("the job is done: first again", filepath.Base(a))
	size = 2048 << 20
	check("second is due but its index is over autoload_max_mb")
	if _, err := os.Stat(a); err != nil {
		t.Fatal(err)
	}
}
