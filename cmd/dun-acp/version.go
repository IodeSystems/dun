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

// channelName is the name this binary's default channel is chosen by
// (update.ChannelName, docs/notes/build-once-promote.md): its install
// record's release, else what home's update.json says an older updater
// installed, else version. Read per call: an update renames the build in
// place.
func channelName(home string) string {
	exe, _ := buildinfo.SelfExe()
	return update.ChannelName(exe, home, version, commit)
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

// unstable: this binary is an unstable build (ci.yml's, of a dev that
// passed CI; unsigned): it updates itself as a release does, from the
// unstable channel by default (docs/relay.md "Channels").
func unstable() bool {
	return buildinfo.IsUnstable() && update.IsUnstable(version)
}

// updatable: this binary updates itself (a release's build, an rc's
// included, or an unstable one).
func updatable() bool { return released() || unstable() }

// versionLine is what dun-acp version prints, and the log's first line.
func versionLine() string {
	if released() {
		return "dun-acp " + version + buildinfo.Detail()
	}
	if unstable() {
		return "dun-acp " + version + " (unstable: built by CI from dev, unsigned)"
	}
	return "dun-acp " + version + " (development build)"
}
