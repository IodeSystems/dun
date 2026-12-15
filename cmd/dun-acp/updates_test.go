package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// The desk is told whether dun-acp's update timer is installed (and how
// often it runs), and its Update now starts the timer's unit: what service
// install writes is what is read.
func TestUpdateTimer(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		f := newFake(t, goos)
		if on, _ := f.timer("dun-acp"); on {
			t.Fatalf("%s: a timer with nothing installed", goos)
		}
		s := service{unit: "dun-acp", exe: "/bin/dun-acp", args: []string{"serve"}, updates: true, every: 2 * time.Hour}
		files, dir := systemdUnits(s), f.unitDir
		if goos == "darwin" {
			files, dir = launchdPlists(s), f.agentsDir
		}
		_ = os.MkdirAll(dir, 0o755)
		for n, b := range files {
			_ = os.WriteFile(filepath.Join(dir, n), []byte(b), 0o644)
		}
		if on, every := f.timer("dun-acp"); !on || every != "every 2h0m0s" {
			t.Fatalf("%s: %v %q", goos, on, every)
		}
		if err := f.startUpdate("dun-acp"); err != nil {
			t.Fatal(err)
		}
		want, spawned := [][]string{{"systemctl", "--user", "start", "--no-block", "dun-acp-update.service"}}, [][]string(nil)
		if goos == "darwin" { // Update now runs the update itself on macOS
			want, spawned = nil, [][]string{{"/bin/dun-acp", "update", "--restart", "launchd", "--unit", "dun-acp"}}
		}
		if !reflect.DeepEqual(f.ran, want) || !reflect.DeepEqual(f.spawned, spawned) {
			t.Fatalf("%s: ran %v, spawned %v", goos, f.ran, f.spawned)
		}
	}
}

// On Linux, when systemd will not start the timer's unit, Update now runs
// the update itself rather than do nothing.
func TestUpdateNowWithoutTheUnit(t *testing.T) {
	f := newFake(t, "linux")
	f.fail = errors.New("Unit dun-acp-update.service not found")
	if err := f.startUpdate("dun-acp"); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{{"/bin/dun-acp", "update", "--restart", "systemd", "--unit", "dun-acp"}}; !reflect.DeepEqual(f.spawned, want) {
		t.Fatalf("spawned %v", f.spawned)
	}
}
