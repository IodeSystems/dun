//go:build !updatetest

package relswitch

import "github.com/iodesystems/dun/release"

// source is where dun's releases come from and the key their manifest must
// be signed with: release/key.go's, compiled in. The updatetest build tag
// swaps it for a throwaway key and a local URL (source_updatetest.go), as
// cmd/dun-acp's updsrc_override.go does; no release is built with it.
func source() (keys, manifestURL string, allowHTTP bool) {
	return release.RegistryKey, release.ManifestURL, false
}
