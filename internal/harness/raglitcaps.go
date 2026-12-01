package harness

import (
	"sync"
)

// Raglit's read selector has no token inside a list that means "the default
// set" (own indexes plus the config's shared namespaces): "all" expands
// only as the WHOLE selector (nsReadSelector, raglit namespace.go), so a
// list of its own drops the shared namespaces. Dun works around it by
// reading raglit's config and adding each shared namespace back one at a
// time as "ns:*" (attachSelector).
//
// A raglit that supports the default-set token inside a list says so in its
// --help, and dun sends the token in place of "<own>:*" — it expands to
// own plus shared, so the per-namespace additions are no longer needed.
// The marker and the token are raglit's contract: they are pinned here
// against the raglit release that ships them (the pinned raglit, v0.10.0,
// has neither, so the gate reads false and the behavior is unchanged).

// raglitDefaultSetMarker is in the --help of a raglit whose read selector
// accepts the default-set token inside a list. A substring, as daemonMarker
// is: the help line names it, and a longer line still carries it. It is
// probed once per binary (cashed in raglitProbes) and read the same way
// IndexProtocol reads its protocol marker.
const raglitDefaultSetMarker = "--index default-set"

// raglitDefaultSetToken is what a raglit that carries raglitDefaultSetMarker
// resolves to the default read set (own indexes plus the config's shared
// namespaces) where "<own>:*" would.
const raglitDefaultSetToken = "default-set"

// raglitCaps is what a raglit binary's read selector takes.
type raglitCaps struct {
	DefaultSet bool // the default-set token is usable inside a list
}

// raglitProbes caches raglitCaps by the binary's path, size and mtime: a
// rebuilt binary is asked again, an unchanged one is not — the IndexProtocol
// cache (indexProbes), for the raglit CLI.
var raglitProbes sync.Map // key → raglitCaps
