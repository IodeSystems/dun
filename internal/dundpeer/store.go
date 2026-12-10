package dundpeer

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// Peer is a paired dund as peers.json keeps it.
type Peer struct {
	// Name is what this dund calls it: the name it gave at pairing, with a
	// suffix when another peer (or this dund) held that name first
	// (basalt-2). The suffix is local: each side names its peers.
	Name string `json:"name"`
	// Claims is the name it gives itself, when that is not Name.
	Claims string    `json:"claims,omitempty"`
	Key    string    `json:"key"` // ed25519 public key, base64
	Paired time.Time `json:"paired"`
	// Dial: this side connected to it at Addr (the host:port dialled), and
	// dials it there again. Else Addr is the address it last came from.
	// Either side redials when it has a dialable candidate for the other.
	Dial     bool      `json:"dial,omitempty"`
	Addr     string    `json:"addr,omitempty"`
	LastSeen time.Time `json:"last_seen,omitzero"`
	// Candidates is how it can be reached: what it last announced, and the
	// hubs this side reached it through (kind hub).
	Candidates []Candidate `json:"candidates,omitempty"`
}

// PubKey is the peer's key, nil when peers.json holds a bad one.
func (p Peer) PubKey() ed25519.PublicKey {
	b, err := base64.StdEncoding.DecodeString(p.Key)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil
	}
	return ed25519.PublicKey(b)
}

func peersPath(dir string) string { return filepath.Join(dir, "peers.json") }

type peersFile struct {
	Peers []Peer `json:"peers"`
}

// LoadPeers reads peers.json; none when it does not exist.
func LoadPeers(dir string) ([]Peer, error) {
	b, err := os.ReadFile(peersPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f peersFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", peersPath(dir), err)
	}
	return f.Peers, nil
}

// SavePeers writes peers.json (0600, atomic), by name.
func SavePeers(dir string, ps []Peer) error {
	ps = append([]Peer(nil), ps...)
	sort.Slice(ps, func(i, j int) bool { return ps[i].Name < ps[j].Name })
	b, err := json.MarshalIndent(peersFile{Peers: ps}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomic(peersPath(dir), append(b, '\n'), 0o600)
}

// uniqueName is want, or want-2, want-3, …: the first not in taken. The
// first dund to hold a name keeps it (Carl 2026-12-09).
func uniqueName(want string, taken func(string) bool) string {
	if !taken(want) {
		return want
	}
	for i := 2; ; i++ {
		suf := "-" + strconv.Itoa(i)
		base := want
		if len(base)+len(suf) > 63 {
			base = base[:63-len(suf)]
		}
		if n := base + suf; !taken(n) {
			return n
		}
	}
}

// record adds or updates the peer with p's key; p.Name is the name it gives
// itself. An update keeps the local name; a new peer gets a free one (not
// self's, not another peer's). It returns the list and the record.
func record(ps []Peer, self string, p Peer) ([]Peer, Peer) {
	want := p.Name
	for i := range ps {
		if ps[i].Key == p.Key {
			p.Name = ps[i].Name
			if !p.Dial && ps[i].Dial { // pairing again from the other side keeps our redial
				p.Dial, p.Addr = true, ps[i].Addr
			}
			p.Candidates = mergeCandidates(ps[i].Candidates, p.Candidates)
			p.Claims = claims(p.Name, want)
			ps[i] = p
			return ps, p
		}
	}
	p.Name = uniqueName(want, func(n string) bool {
		// self: "basalt:abc" must not mean two dunds.
		if n == self {
			return true
		}
		for _, q := range ps {
			if q.Name == n {
				return true
			}
		}
		return false
	})
	p.Claims = claims(p.Name, want)
	return append(ps, p), p
}

func claims(name, claimed string) string {
	if claimed == name {
		return ""
	}
	return claimed
}

// RemovePeer takes name out of peers.json, for `dun dund unpair` with no
// dund running.
func RemovePeer(dir, name string) error {
	ps, err := LoadPeers(dir)
	if err != nil {
		return err
	}
	for i, p := range ps {
		if p.Name == name {
			return SavePeers(dir, append(ps[:i], ps[i+1:]...))
		}
	}
	return fmt.Errorf("no peer called %q", name)
}

// mergeCandidates is a with b's added.
func mergeCandidates(a, b []Candidate) []Candidate {
	out := append([]Candidate(nil), a...)
	for _, c := range b {
		found := false
		for _, d := range out {
			found = found || d == c
		}
		if !found {
			out = append(out, c)
		}
	}
	sortCandidates(out)
	return out
}
