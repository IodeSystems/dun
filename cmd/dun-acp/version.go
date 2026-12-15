package main

import (
	"github.com/iodesystems/dun/internal/buildinfo"
	"github.com/iodesystems/dun/internal/update"
)

// version and channel are stamped by make dist (-X main.version=vX.Y.Z
// -X main.channel=release), as dun's are; make dun-acp stamps only the
// version (git describe), so a local build says "development build".
var (
	version = "dev"
	channel = ""
	commit  = ""
)

func init() {
	buildinfo.Version, buildinfo.Channel, buildinfo.Commit = version, channel, commit
}

// released: this binary is a signed release's build. A release build is
// stamped by make dist, built with -tags release (the desk and the key in
// it), and carries a release version; anything else is a development build,
// which never updates itself and says so in the desk.
func released() bool {
	if !buildinfo.IsRelease() {
		return false
	}
	_, err := update.ParseVersion(version)
	return err == nil
}

// beta: this binary is a beta's build (ci.yml's, of a main that passed CI;
// unsigned): it updates itself as a release does, from the beta channel by
// default (docs/relay.md "The beta channel").
func beta() bool {
	return buildinfo.IsBeta() && update.IsBeta(version)
}

// updatable: this binary updates itself (a release's build or a beta's).
func updatable() bool { return released() || beta() }

// versionLine is what dun-acp version prints, and the log's first line.
func versionLine() string {
	if released() {
		return "dun-acp " + version + buildinfo.Detail()
	}
	if beta() {
		return "dun-acp " + version + " (beta: built by CI from main, unsigned)"
	}
	return "dun-acp " + version + " (development build)"
}
