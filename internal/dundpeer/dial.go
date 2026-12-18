package dundpeer

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Dialling: connect (once, by the person), and the keepers that keep each
// peer linked from whichever side can dial the other.

// Code is a pairing as the dialler shows it: the code to type on the other
// dund, and that dund's name and key, to check against its `dun dund status`.
type Code struct {
	Code        string
	Name        string
	Fingerprint string
	Expires     time.Time
}

// Connect dials addr and links to it, pairing first when the two are not
// paired: onCode is then called with the code, and Connect waits until it
// is typed there or expires. addr is the other dund's web listener
// (host:port or a URL), or <hub>/<peer>: the peer called so (or with that
// fingerprint) by this dund's peer <hub>, forwarded through it.
func (m *Manager) Connect(ctx context.Context, addr string, onCode func(Code)) (Peer, error) {
	return m.ConnectPinned(ctx, addr, "", onCode)
}

// ConnectPinned is Connect, refusing any dund whose key's fingerprint is
// not fp (when set: connect --fp): the pairing code is then not the only
// check on who answered.
func (m *Manager) ConnectPinned(ctx context.Context, addr, fp string, onCode func(Code)) (Peer, error) {
	if hub, target, ok := strings.Cut(addr, "/"); ok && !strings.Contains(addr, "://") && !strings.Contains(hub, ":") {
		return m.connectVia(ctx, hub, target, fp, onCode)
	}
	c := Candidate{Kind: KindTunnel, Addr: addr, Dialable: true}
	o := dialOpts{wantFP: fp, pair: true, rec: Peer{Dial: true, Addr: addr}, onCode: onCode}
	h, err := m.dialCand(ctx, c, o)
	if errors.Is(err, errNotAccepted) { // it forgot this dund: pair again
		o.forcePair = true
		h, err = m.dialCand(ctx, c, o)
	}
	if err != nil {
		return Peer{}, err
	}
	m.mu.Lock()
	if i := m.indexLocked(keyString(h.pub)); i >= 0 && !m.peers[i].Dial {
		m.peers[i].Dial, m.peers[i].Addr = true, addr // paired from the other side: now this side dials too
		m.saveLocked()
	}
	m.mu.Unlock()
	return m.peerOf(h.pub), nil
}

func (m *Manager) peerOf(pub ed25519.PublicKey) Peer {
	p, _ := m.peerByKey(keyString(pub))
	return p
}

// HubPeer is one of a hub's peers, as it lists them to another (peer.list).
type HubPeer struct {
	Name string `json:"name"`
	Key  string `json:"key"`
}

// connectVia pairs (or links) with target through the peer hub: target is
// a name in the hub's list, or a fingerprint. The key found is pinned:
// the handshake through the hub must be with it.
func (m *Manager) connectVia(ctx context.Context, hub, target, fp string, onCode func(Code)) (Peer, error) {
	hl := m.Link(hub)
	if hl == nil || !hl.Up() {
		return Peer{}, fmt.Errorf("%s is not a linked peer here (to go through a hub, link to it first)", hub)
	}
	b, err := hl.Call(ctx, ReqPeerList, struct{}{})
	if err != nil {
		return Peer{}, fmt.Errorf("%s: %w", hub, err)
	}
	var list []HubPeer
	if err := json.Unmarshal(b, &list); err != nil {
		return Peer{}, err
	}
	var to ed25519.PublicKey
	var names []string
	for _, p := range list {
		pub := (Peer{Key: p.Key}).PubKey()
		if pub == nil {
			continue
		}
		names = append(names, p.Name)
		if p.Name == target || fpMatch(Fingerprint(pub), target) {
			to = pub
		}
	}
	if to == nil {
		return Peer{}, fmt.Errorf("%s links no peer %q (its peers: %s)", hub, target, strings.Join(names, ", "))
	}
	c := Candidate{Kind: KindHub, Via: hl.key, Dialable: true}
	o := dialOpts{want: to, wantFP: fp, pair: true, rec: Peer{Candidates: []Candidate{c}}, onCode: onCode}
	h, err := m.dialCand(ctx, c, o)
	if errors.Is(err, errNotAccepted) {
		o.forcePair = true
		h, err = m.dialCand(ctx, c, o)
	}
	if err != nil {
		return Peer{}, err
	}
	m.noteHub(h.pub, c)
	return m.peerOf(h.pub), nil
}

// noteHub keeps hub c as a way to reach the peer pub.
func (m *Manager) noteHub(pub ed25519.PublicKey, c Candidate) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := m.indexLocked(keyString(pub)); i >= 0 {
		cs := mergeCandidates(m.peers[i].Candidates, []Candidate{c})
		if !sameCandidates(cs, m.peers[i].Candidates) {
			m.peers[i].Candidates = cs
			m.saveLocked()
		}
	}
}

// dialCand dials one candidate and runs the handshake. o.want is the key
// the other side must have (nil: whoever it is, when pairing); the rest is
// for connect (dialOpts). o.addr and o.kind are c's.
func (m *Manager) dialCand(ctx context.Context, c Candidate, o dialOpts) (*hsOut, error) {
	tr := m.transports[c.Kind]
	if tr == nil {
		return nil, fmt.Errorf("no transport for %s candidates", c.Kind)
	}
	dctx, cancel := context.WithTimeout(ctx, hsWait)
	conn, err := tr.Dial(dctx, c, o.want)
	cancel()
	if err != nil {
		return nil, err
	}
	if !m.track(conn) {
		conn.Close()
		return nil, errors.New("dund is stopping")
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	addr := c.Addr
	if c.Kind == KindHub {
		addr = "via " + m.nameOf(c.Via)
	}
	o.addr, o.kind = addr, c.Kind
	h, err := m.dialHS(conn, o)
	m.untrack(conn)
	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err != nil {
		var re *RemoteError
		if !errors.As(err, &re) {
			hsFail(conn, err)
		}
		conn.Close()
		return nil, err
	}
	if !m.linkUp(h) {
		conn.Close()
		return nil, errors.New("unpaired while connecting")
	}
	if c.Kind == KindHub {
		m.noteHub(h.pub, c)
	}
	return h, nil
}

func (m *Manager) nameOf(key string) string {
	if p, ok := m.peerByKey(key); ok {
		return p.Name
	}
	return key
}

// dialCands is every candidate to dial the peer by, best first: what it
// announced that is dialable, the address connect dialled, the hubs it was
// reached through, and every other linked peer that forwards (a hub it
// may be reachable through). A linked peer that forwards at the address
// the peer's claim binds as its relay (docs/multi-host.md "Relay": the relay candidate
// is {kind: relay, addr, via}) is presented as a relay, not a hub: the
// wire is the same, the kind and its rank are not.
func (m *Manager) dialCands(p Peer) []Candidate {
	var out []Candidate
	seen := map[Candidate]bool{}
	relayAddr, claimed := p.RelayAddress()
	relayVia := ""
	if claimed {
		m.mu.Lock()
		for k, l := range m.links {
			if k == p.Key || !l.Up() || !l.Serves(ReqFwdOpen) {
				continue
			}
			for _, rp := range m.peers {
				if rp.Key == k && rp.Addr == relayAddr {
					relayVia = k
					break
				}
			}
			if relayVia != "" {
				break
			}
		}
		m.mu.Unlock()
	}
	add := func(c Candidate) {
		if relayVia != "" && c.Kind == KindHub && c.Via == relayVia {
			c = Candidate{Kind: KindRelay, Addr: relayAddr, Via: relayVia, Dialable: true}
		}
		if c.Dialable && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	for _, c := range p.Candidates {
		add(c)
	}
	if p.Dial && p.Addr != "" {
		add(Candidate{Kind: KindTunnel, Addr: p.Addr, Dialable: true})
	}
	m.mu.Lock()
	for k, l := range m.links {
		if k != p.Key && l.Up() && l.Serves(ReqFwdOpen) {
			if k == relayVia {
				add(Candidate{Kind: KindRelay, Addr: relayAddr, Via: k, Dialable: true})
			} else {
				add(Candidate{Kind: KindHub, Via: k, Dialable: true})
			}
		}
	}
	m.mu.Unlock()
	sortCandidates(out)
	return out
}

// dialAny dials cands in parallel, happy-eyeballs style: best first, the
// next after a stagger or as soon as one fails. The first to authenticate
// carries the link; the rest are called off.
func (m *Manager) dialAny(ctx context.Context, want ed25519.PublicKey, cands []Candidate) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		c   Candidate
		err error
	}
	res := make(chan result, len(cands))
	started, running := 0, 0
	start := func() {
		c := cands[started]
		started++
		running++
		go func() {
			_, err := m.dialCand(ctx, c, dialOpts{want: want})
			res <- result{c, err}
		}()
	}
	start()
	t := time.NewTimer(m.stagger)
	defer t.Stop()
	var errs []string
	for running > 0 {
		select {
		case r := <-res:
			running--
			if r.err == nil {
				return nil
			}
			errs = append(errs, r.c.String()+": "+r.err.Error())
			if started < len(cands) {
				start()
				t.Reset(m.stagger)
			}
		case <-t.C:
			if started < len(cands) {
				start()
				t.Reset(m.stagger)
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.New(strings.Join(errs, "; "))
}

// keepLocked starts the peer's keeper: it dials the peer whenever this
// side has a candidate for it that is better than the link's path (any,
// when there is none), and waits for a wake (a path dropped, candidates
// changed, the network changed) otherwise. With no link it backs off, 1 s
// doubling to a minute. It stops when the peer is unpaired or dund stops.
func (m *Manager) keepLocked(key string) {
	if m.keepers[key] != nil || m.closed {
		return
	}
	wake := make(chan struct{}, 1)
	m.keepers[key] = wake
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer func() {
			m.mu.Lock()
			delete(m.keepers, key)
			m.mu.Unlock()
		}()
		wait := func(d time.Duration) bool {
			var tc <-chan time.Time
			if d > 0 {
				t := time.NewTimer(d)
				defer t.Stop()
				tc = t.C
			}
			select {
			case <-wake:
			case <-tc:
			case <-m.ctx.Done():
				return false
			}
			return true
		}
		for n := 0; ; {
			m.mu.Lock()
			i := m.indexLocked(key)
			var p Peer
			if i >= 0 {
				p = m.peers[i]
			}
			l := m.links[key]
			m.mu.Unlock()
			if i < 0 || m.ctx.Err() != nil {
				return
			}
			rank := Rank("") + 1
			if l != nil {
				if k := l.PathKind(); k != "" {
					rank = Rank(k)
				}
			}
			var cands []Candidate
			for _, c := range m.dialCands(p) {
				if Rank(c.Kind) < rank {
					cands = append(cands, c)
				}
			}
			if len(cands) == 0 {
				if !wait(0) {
					return
				}
				continue
			}
			err := m.dialAny(m.ctx, p.PubKey(), cands)
			linked := m.linkUp2(key)
			if err != nil && !linked {
				m.mu.Lock()
				if m.indexLocked(key) >= 0 {
					m.lastErr[key] = err.Error()
				}
				m.mu.Unlock()
				if !wait(m.backoff(n)) {
					return
				}
				n++
				continue
			}
			n = 0
			if linked && !wait(0) { // a better path did not answer: try again on the next change
				return
			}
		}
	}()
}

// linkUp2: the peer key has a live path now.
func (m *Manager) linkUp2(key string) bool {
	m.mu.Lock()
	l := m.links[key]
	m.mu.Unlock()
	return l != nil && l.Up()
}

// wake has the peer's keeper look again.
func (m *Manager) wake(key string) {
	m.mu.Lock()
	ch := m.keepers[key]
	m.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) wakeAll() {
	m.mu.Lock()
	var chs []chan struct{}
	for _, ch := range m.keepers {
		chs = append(chs, ch)
	}
	m.mu.Unlock()
	for _, ch := range chs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
