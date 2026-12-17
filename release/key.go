package release

import _ "embed"

// RegistryKey is the release key (minisign.pub) in every build: the
// registry (internal/registry, docs/registry.md) is signed with it, and a
// dev build reads the registry too. A public key and a config address are
// not a download location; the tool files a registry entry names are
// downloaded by release builds only, as deps.json's are. A source build
// also verifies the release manifest with it, on an explicit /upgrade
// --channel=release only (ManifestURL).
//
//go:embed minisign.pub
var RegistryKey string

// RegistryURL is the registry's index; its signature is beside it,
// RegistryURL + ".minisig".
const RegistryURL = "https://dun.iodesystems.com/registry/v1/index.json"

// ManifestURL is where the newest release's manifest is; its signature is
// beside it, ManifestURL + ".minisig". A release build checks it daily. It
// is in every build (Carl 2026-11-10, reversing item 47's "source builds
// have no download paths", docs/decisions.md), but a source build reads it
// only on an explicit /upgrade --channel=release; it never updates from
// releases otherwise.
const ManifestURL = "https://github.com/IodeSystems/dun/releases/latest/download/dun-manifest.json"

// The other two channels (docs/relay.md "Channels", internal/update/
// channels.go). A client reads one only when it follows that channel;
// releases/latest never names a prerelease, so a release client never
// meets either.
//
// RCManifestURL is the beta channel's: the newest release candidate, or the
// newest final when it is newer than every rc, signed as a release is
// (its signature beside it, RCManifestURL + ".minisig"). sign-release.sh
// puts the signed manifest on the rolling prerelease tagged beta-channel
// when it publishes such a release; the archives stay in the release's own
// folder.
const RCManifestURL = "https://github.com/IodeSystems/dun/releases/download/beta-channel/dun-manifest.json"

// UnstableManifestURL is the unstable channel's: ci.yml publishes every dev
// that passes CI to the rolling prerelease tagged unstable, UNSIGNED, with
// this manifest beside its archives.
const UnstableManifestURL = "https://github.com/IodeSystems/dun/releases/download/unstable/dun-unstable-manifest.json"
