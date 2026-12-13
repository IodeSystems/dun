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

// betaSource is the beta channel's manifest (release.BetaManifestURL): read
// only on channel beta, unsigned, over TLS to GitHub (docs/relay.md "The
// beta channel").
func betaSource() string { return release.BetaManifestURL }
