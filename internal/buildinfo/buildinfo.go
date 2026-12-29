// Package buildinfo says which build this is and where it came from. The
// -X stamps stay on package main (main.version, main.channel, main.srcDir are
// what update.FromBuildInfo, the Makefile and the self-rebuild read); main
// copies them here before anything runs.
package buildinfo

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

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

// ReleaseName is this binary's release name (docs/notes/build-once-promote.md):
// the signed manifest's version it was installed from, by its install
// record beside it, else (home's update.json, "" for none) what an updater
// from before the record installed, else Version. Version is the build
// identity, the tag this binary was built as; Version and Commit are what
// skew checks compare, ReleaseName what channels, the registry and a
// person read.
func ReleaseName(home string) string {
	exe, err := SelfExe()
	if err != nil {
		exe = ""
	}
	return update.ReleaseName(exe, home, Version, Commit)
}

// Detail is what a build's version does not say: " (release v0.27.0,
// built from g<sha>)": the release name when it is not the version (a
// final that ships an rc's bytes), and the commit when one was stamped; ""
// when there is neither. dun --version and dun-acp's versionLine end their
// first line with it, so a release says where it came from without
// changing the version itself, the first word (which DunVersion, the
// smoke and older gateways read, and release clients compare and stamp
// into update.json).
func Detail() string { return detail(ReleaseName(""), Version, Commit) }

func detail(release, version, commit string) string {
	var parts []string
	if release != "" && release != version {
		parts = append(parts, "release "+release)
	}
	if commit != "" {
		if len(commit) > 7 {
			commit = commit[:7]
		}
		parts = append(parts, "built from g"+commit)
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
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
