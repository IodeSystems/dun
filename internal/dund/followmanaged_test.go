package dund

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// managedLayout is dun-acp's managed dun folders (internal/managedrun):
// <root>/<v>/dun for each version, managed.json naming cur. It returns
// each version's dun.
func managedLayout(t *testing.T, cur string, versions ...string) map[string]string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "dun")
	out := map[string]string{}
	for _, v := range versions {
		p := filepath.Join(root, v, "dun")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		out[v] = p
	}
	if err := os.WriteFile(filepath.Join(root, "managed.json"), []byte(`{"current": "`+cur+`"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return out
}

// A dund running an old managed dun (its folder already removed by the
// updater, as on 2026-12-23) moves onto managed.json's current: the
// upgrade waits while a turn runs and restarts into current once the
// session is idle. It is asked once.
func TestFollowManagedRestartsAnIdleOldBuild(t *testing.T) {
	fastUpgrade(t)
	svc, _, _ := newSvc(t)
	dun := managedLayout(t, "v0.26.0", "v0.25.0", "v0.26.0")
	if err := os.RemoveAll(filepath.Dir(dun["v0.25.0"])); err != nil {
		t.Fatal(err)
	}
	id := working(t, svc, false)

	asked := 0
	ask := func(exe, ver string) error { asked++; return svc.RequestUpgrade(exe, ver) }
	ver, err := svc.FollowManaged(dun["v0.25.0"], ask)
	if err != nil || ver != "v0.26.0" || asked != 1 {
		t.Fatalf("follow = %q %v (asked %d)", ver, err, asked)
	}
	if st := svc.UpgradeStatus(); st == nil || st.Exe != dun["v0.26.0"] || st.Version != "v0.26.0" {
		t.Fatalf("pending: %+v", st)
	}
	upgradePasses(t, svc, 2)
	select {
	case <-svc.UpgradeReady():
		t.Fatal("restarted during a turn")
	default:
	}
	// The watch's next passes ask nothing more.
	if ver, _ := svc.FollowManaged(dun["v0.25.0"], ask); ver != "" || asked != 1 {
		t.Fatalf("asked again: %q (asked %d)", ver, asked)
	}

	_ = svc.Send(alice, id, proto.NewCommand("", &proto.User{Content: "finish"}))
	var exe string
	waitFor(t, func() bool {
		select {
		case exe = <-svc.UpgradeReady():
			return true
		default:
			return false
		}
	})
	if exe != dun["v0.26.0"] {
		t.Fatalf("restarted into %q, want %q", exe, dun["v0.26.0"])
	}
}

// Current, or not a managed dun: nothing is asked.
func TestFollowManagedLeavesCurrentAndUnmanaged(t *testing.T) {
	svc, _, _ := newSvc(t)
	dun := managedLayout(t, "v0.26.0", "v0.26.0")
	ask := func(string, string) error { t.Fatal("asked"); return nil }
	for _, self := range []string{dun["v0.26.0"], filepath.Join(t.TempDir(), "dun"), "/usr/local/bin/dun"} {
		if ver, err := svc.FollowManaged(self, ask); ver != "" || err != nil {
			t.Fatalf("%s: %q %v", self, ver, err)
		}
	}
}

// An engine spawn after the folder of the dun engines run was removed
// says so, and what to do, instead of systemd-run's "Failed to find
// executable" (2026-12-23); nothing is started.
func TestSpawnAfterItsBuildFolderVanished(t *testing.T) {
	dun := managedLayout(t, "v0.26.0", "v0.25.0", "v0.26.0")
	if err := os.RemoveAll(filepath.Dir(dun["v0.25.0"])); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	for _, sp := range []ExecSpawner{
		{Bin: dun["v0.25.0"], EnginesDir: filepath.Join(home, "dund", "engines")}, // on the link
		{Bin: dun["v0.25.0"]}, // over stdio
	} {
		eng, err := sp.Spawn(t.TempDir(), nil)
		if eng != nil {
			eng.Kill()
		}
		if err == nil {
			t.Fatal("spawned from a removed folder")
		}
		msg := err.Error()
		for _, want := range []string{"is gone: " + dun["v0.25.0"], "replaced it with v0.26.0", "restarts onto v0.26.0 by itself", "send the prompt again"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("%+v: %q lacks %q", sp, msg, want)
			}
		}
		if sp.EnginesDir != "" && !strings.Contains(msg, "kill $(cat "+filepath.Join(home, "dund.pid")+")") {
			t.Fatalf("no kill line: %q", msg)
		}
	}
	// Not a managed dun: the fix without the move.
	_, err := ExecSpawner{Bin: filepath.Join(t.TempDir(), "gone", "dun")}.Spawn(t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "is gone") || strings.Contains(err.Error(), "by itself") {
		t.Fatalf("unmanaged: %v", err)
	}
}
