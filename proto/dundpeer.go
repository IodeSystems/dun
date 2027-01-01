package proto

import "time"

// Peer dunds (docs/multi-host.md): `dun dund status|name|connect|pair|
// unpair|peers` and the TUI's /dund ask the running dund with DundPeer, and
// it answers with DundPeers. Not dun↔dun messaging (peer.go), which is
// between sessions of one dund.

func init() {
	command[DundPeer]("dund_peer")
	event[DundPeers]("dund_peers")
}

// DundPeer is one peer operation. Op: "peers" (the state, also status),
// "name" (Arg: the new name), "connect" (Arg: host:port, a URL, or
// <hub>/<peer> through a linked peer), "pair" (Arg: the code), "unpair"
// (Arg: a peer's name), "address" (Arg: "add <url>" or "remove <url>":
// this dund's configured addresses, announced to its peers). connect is answered twice: once
// with the code (Connect.State "waiting", or straight to the end when the
// two are paired already), and once when it ends.
type DundPeer struct {
	Op  string `json:"op"`
	Arg string `json:"arg,omitempty"`
}

// DundPeers is this dund and its peers after a DundPeer. Said is a line
// about what the op did. ConfigWatch, in status's answer only, says why
// dund reads config edits on a timer, not by a file watch ("": watched).
type DundPeers struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	Build       string `json:"build,omitempty"`
	// Candidates is how this dund can be dialled, as it announces it.
	Candidates []DundPeerCandidate `json:"candidates,omitempty"`
	// Addresses are the ones set with `dun dund address add`.
	Addresses []string          `json:"addresses,omitempty"`
	Peers     []DundPeerInfo    `json:"peers,omitempty"`
	Waiting   []DundPeerWaiting `json:"waiting,omitempty"`
	Connect   *DundPeerConnect  `json:"connect,omitempty"`
	Said      string            `json:"said,omitempty"`

	ConfigWatch string `json:"config_watch,omitempty"`
}

// DundPeerInfo is one paired dund. State: connected, "linked, needs
// upgrade", offline. Claims is the name it gives itself when this dund
// calls it another (a suffix for a name already held). Error is why the
// last redial failed. Path is the kind of candidate the link runs on, Proto
// the peer protocol version the two use, and Older the side with the older
// build ("this", "peer"; "" when the same or not known).
type DundPeerInfo struct {
	Name        string    `json:"name"`
	Claims      string    `json:"claims,omitempty"`
	Fingerprint string    `json:"fingerprint"`
	State       string    `json:"state"`
	Addr        string    `json:"addr,omitempty"`
	Dial        bool      `json:"dial,omitempty"`
	LastSeen    time.Time `json:"last_seen,omitzero"`
	Build       string    `json:"build,omitempty"`
	Error       string    `json:"error,omitempty"`
	Path        string    `json:"path,omitempty"`
	Proto       int       `json:"proto,omitempty"`
	Older       string    `json:"older,omitempty"`
	// Candidates is how it can be reached, as last known.
	Candidates []DundPeerCandidate `json:"candidates,omitempty"`
}

// DundPeerCandidate is one way to reach a dund: Kind (lan, public, overlay,
// tunnel, hub, relay), Addr, Via (a hub's or relay's fingerprint), and
// whether it can be dialled from outside.
type DundPeerCandidate struct {
	Kind     string `json:"kind"`
	Addr     string `json:"addr,omitempty"`
	Via      string `json:"via,omitempty"`
	Dialable bool   `json:"dialable"`
}

// DundPeerWaiting is a pairing that waits here for its code.
type DundPeerWaiting struct {
	Name        string    `json:"name"`
	Fingerprint string    `json:"fingerprint"`
	Addr        string    `json:"addr"`
	Expires     time.Time `json:"expires"`
}

// DundPeerConnect is a connect under way. State: waiting (Code is to be
// typed on the other dund: dun dund pair <code>), linked, failed (Error).
type DundPeerConnect struct {
	State       string    `json:"state"`
	Code        string    `json:"code,omitempty"`
	Name        string    `json:"name,omitempty"`
	Fingerprint string    `json:"fingerprint,omitempty"`
	Expires     time.Time `json:"expires,omitzero"`
	Error       string    `json:"error,omitempty"`
}
