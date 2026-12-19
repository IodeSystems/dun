// Package buildinfo says which build this is and where it came from. The
// -X stamps stay on package main (main.version, main.channel, main.srcDir are
// what update.FromBuildInfo, the Makefile and the self-rebuild read); main
// copies them here before anything runs.
package buildinfo

import (
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/iodesystems/dun/internal/update"
	"github.com/iodesystems/dun/release"
)

// Version is main.version.
var Version = "dev"

// Channel is main.channel.
var Channel = ""

// Commit is main.commit: the commit a release build was made from, stamped
// by make dist (-X main.commit=<sha>). Empty for other builds, whose version
// already names its origin: an unstable build's vX.Y.Z-dev.N.g<sha> and a source
// build's git describe both carry it.
var Commit = ""

// Detail is what a build's version does not say: " (built from g<sha>)"
// when a commit was stamped, "" when there is none. dun --version and
// dun-acp's versionLine end their first line with it, so a release says
// where it came from without changing the version itself (which release
// clients compare and stamp into update.json).
func Detail() string {
	if Commit == "" {
		return ""
	}
	c := Commit
	if len(c) > 7 {
		c = c[:7]
	}
	return " (built from g" + c + ")"
}

// IsRelease: stamped release AND built with the tag that carries the
// manifest's location and the key.
func IsRelease() bool { return Channel == "release" && release.Built }

// IsUnstable: stamped unstable, or dev (its new name, docs/decisions.md
// "Channels dev, rc, release"): ci.yml's build of a dev that passed CI,
// unsigned (docs/relay.md "Channels"), built with the release tag.
func IsUnstable() bool { return (Channel == "unstable" || Channel == "dev") && release.Built }

// SelfOrigin is how this binary was built.
func SelfOrigin() update.Origin {
	o := update.Origin{Kind: update.GoBuild}
	if bi, ok := debug.ReadBuildInfo(); ok {
		o = update.FromBuildInfo(bi)
	}
	switch {
	case Channel == "release":
		o.Kind, o.Version = update.Release, Version
	case SrcDir != "":
		o.Kind = update.Checkout
		if o.Revision == "" {
			o.Revision = Version
		}
	}
	return o
}

// SrcDir is main.srcDir.
var SrcDir = ""

// SelfExe is this binary's file, symlinks resolved.
func SelfExe() (string, error) {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	return exe, err
}
