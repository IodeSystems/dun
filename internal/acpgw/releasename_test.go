package acpgw

import (
	"path/filepath"
	"testing"

	"github.com/iodesystems/dun/internal/update"
)

// The channel a dun or this gateway follows by default reads its release
// name (docs/notes/build-once-promote.md): a final that ships an rc's
// bytes follows release; the same build with no name follows beta.
func TestChannelByReleaseName(t *testing.T) {
	t.Parallel()
	bin := filepath.Join(t.TempDir(), "dun")
	r := Detected{Version: "v0.27.0-rc.2", Path: bin}
	if ch := installChannel(r, nil, t.TempDir()); ch != update.ChannelBeta {
		t.Fatalf("an rc's build, no record: %q", ch)
	}
	if err := update.WriteInstalled(bin, update.Installed{Release: "v0.27.0", Build: "v0.27.0-rc.2"}); err != nil {
		t.Fatal(err)
	}
	if ch := installChannel(r, nil, t.TempDir()); ch != update.ChannelRelease {
		t.Fatalf("a final built as an rc: %q", ch)
	}
	if ch := installChannel(r, nil, ""); ch != update.ChannelRelease {
		t.Fatalf("a final built as an rc, no home: %q", ch)
	}

	s := &Server{Version: "v0.27.0-rc.2"}
	if ch := s.selfChannel(); ch != update.ChannelBeta {
		t.Fatalf("this gateway, an rc's build: %q", ch)
	}
	s.ChannelName = func() string { return "v0.27.0" }
	if ch := s.selfChannel(); ch != update.ChannelRelease {
		t.Fatalf("this gateway, a final built as an rc: %q", ch)
	}
	s.Home = t.TempDir()
	if ch := s.selfChannel(); ch != update.ChannelRelease {
		t.Fatalf("this gateway with a home: %q", ch)
	}
	if err := update.SetChannel(s.Home, update.ChannelBeta); err != nil {
		t.Fatal(err)
	}
	if ch := s.selfChannel(); ch != update.ChannelBeta {
		t.Fatalf("a recorded channel: %q", ch)
	}

	m := &Managed{Home: t.TempDir(), Version: "v0.27.0"} // the gateway's release name
	if ch := m.channel(); ch != update.ChannelRelease {
		t.Fatalf("the managed dun: %q", ch)
	}
}
