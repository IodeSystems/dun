package hostshare

// An offer on a host in a system is the system's change (docs/dun-acp.md
// "Sharing between hosts"; docs/relay.md "Every change is approved"): the
// desk asks this host to draft it (Draft: the terms checked here, the
// subject and value the change carries), the person approves it with a
// passkey or the authenticator at any host, the log is gossiped, and this
// host takes its offers from the folded log (SyncSystem). A withdrawal is
// a removal in the log: it wins over a concurrent offer of the same thing
// and needs no majority. offers.json is not read while the host is in a
// system; a host in none (an old single-host setup) keeps it, and its
// Put and Withdraw.

import (
	"errors"
	"sort"
)

// ErrInSystem refuses a local offer or withdrawal on a host in a system.
var ErrInSystem = errors.New("this host is in a system: an offer (or its withdrawal) is a change to the system, approved with a passkey or the authenticator (the desk's Share…)")

// InSystem reports whether this host's offers are the system log's.
func (h *Host) InSystem() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inSys
}

// Draft checks an offer as this host would make it and stamps its time,
// for the system's change: subject o.Subject(owner), value o.Value().
// Nothing changes here until the change is approved and folded.
func (h *Host) Draft(o Offer) (Offer, string, error) {
	o, err := h.prepare(o)
	if err != nil {
		return Offer{}, "", err
	}
	return o, o.Subject(h.peers.Name()), nil
}

// SyncSystem takes the offers again from the system's folded log (or,
// in no system, from offers.json): a withdrawn offer's calls and MCP
// sessions under way end, and a narrowed one's for the hosts no longer
// named. Without Config.System it does nothing.
func (h *Host) SyncSystem() error {
	if h.system == nil {
		return nil
	}
	logOffers, in, err := h.system()
	if err != nil {
		if in { // a log that does not read: the offers stay, and none is made locally
			h.mu.Lock()
			h.inSys = true
			h.mu.Unlock()
		}
		return err
	}
	h.mu.Lock()
	unchanged := h.synced && !in && !h.inSys
	h.mu.Unlock()
	if unchanged {
		return nil // still in no system: offers.json is what Put and Withdraw keep
	}
	self := h.peers.Name()
	var next []Offer
	if in {
		for _, o := range FromLog(logOffers)[self] {
			o.Approval = ApprovalSystem
			next = append(next, o)
		}
		sort.Slice(next, func(i, j int) bool {
			if next[i].Kind != next[j].Kind {
				return next[i].Kind < next[j].Kind
			}
			return next[i].Name < next[j].Name
		})
	} else if next, err = h.store.load(); err != nil {
		return err
	}
	h.mu.Lock()
	prev := h.offers
	h.offers, h.inSys, h.synced = next, in, true
	h.mu.Unlock()
	for _, p := range prev {
		var cur *Offer
		for i := range next {
			if next[i].Kind == p.Kind && next[i].Name == p.Name {
				cur = &next[i]
			}
		}
		if cur == nil {
			h.endCalls(p.Subject(self), func(string) bool { return true })
		} else {
			o := *cur
			h.endCalls(p.Subject(self), func(caller string) bool { return !o.allows(caller) })
		}
	}
	return nil
}
