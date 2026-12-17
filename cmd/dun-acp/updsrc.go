//go:build !updatetest

package main

import "github.com/iodesystems/dun/release"

// updateSource is where releases come from and the keys their manifest must
// be signed with: dun's, compiled in (release/key.go). Every build carries
// the key (install.sh is served with it); only a release build updates.
// The updatetest build tag swaps this for a throwaway key and a local URL
// (updsrc_test_override.go); no release is built with it.
func updateSource() (keys, manifestURL string, allowHTTP bool) {
	return release.RegistryKey, release.ManifestURL, false
}

// channelSources are the other channels' manifests (docs/relay.md
// "Channels"), each read only on its channel: beta's, the newest rc signed
// as a release is (release.RCManifestURL), and unstable's, unsigned, over
// TLS to GitHub (release.UnstableManifestURL).
func channelSources() (rcURL, unstableURL string) {
	return release.RCManifestURL, release.UnstableManifestURL
}
