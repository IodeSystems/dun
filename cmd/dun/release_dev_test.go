//go:build !release

package main

import (
	"testing"

	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/release"
)

// A build without -tags release has no update key or pinned tools, and
// would not check for updates. That no non-release source file names a
// download location is tools/srclint's (it reads the whole tree).
func TestDevBuildHasNoReleaseData(t *testing.T) {
	if release.Built || release.PublicKey != "" || release.Deps != nil {
		t.Fatal("a dev build carries release data")
	}
	if buildinfo.IsRelease() {
		t.Fatal("a dev build would check for updates")
	}
	if _, _, ok := pinnedTool("mcpshell"); ok {
		t.Fatal("a dev build has a pinned tool")
	}
}
