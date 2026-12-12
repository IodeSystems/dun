package relay

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
)

// The gate seam, compile-time: the relay hands this policy to the hub's
// handshake (TestRelayPhase1 drives the real type through the relay).
var _ dundpeer.Gate = (*policy)(nil)

// policy is the relay's state and its two seams: the invite gate at the
// handshake, and the bandwidth and quota counts on the stream frames.
// Everything is in memory (docs/relay.md, Shape) and nothing names an
// inside-tunnel address beyond the remote address the gate is handed.
type policy struct {
	mu    sync.Mutex
	now   func() time.Time
	kbps  int
	daily int64

	invites map[string]bool

	// hs counts admitted handshakes per remote address inside the window,
	// and hsKey the same per key: the design's bucket is per address and
	// per key (docs/relay.md, Limits).
	hs    map[string][]time.Time
	hsKey map[string][]time.Time
	// rate counts bytes per stream direction inside a second.
	rate map[string][]rateSample
	// day is the per-key byte total for the current UTC day.
	day  string
	totl map[string]int64

	streams map[string]time.Time // stream -> last frame, for the gauge

	linksAdmit, linksRefuse                                atomic.Int64
	rateLimited                                            [3]atomic.Int64 // handshake, bandwidth, quota
	bytesOut, bytesIn                                      atomic.Int64
}

const streamTTL = time.Minute

func (p *policy) t() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *policy) Invite(key string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.invites[key] = true
	return nil
}

func (p *policy) Revoke(key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.invites, key)
}

func (p *policy) invited(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.invites[key]
}

// Admit is the Gate seam: the invite gate first (before any framing), then
// the handshake rate buckets — per remote address and per key, as the
// design's one bucket is. Both refusals count; the key never enters a
// metric label or a refusal message (docs/relay.md, Invite gate).
func (p *policy) Admit(addr string, key ed25519.PublicKey) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	p.mu.Lock()
	ks := keyString(key)
	if !p.invites[ks] {
		p.mu.Unlock()
		p.linksRefuse.Add(1)
		return errors.New("relay: the key is not invited")
	}
	now := p.t()
	trim := func(times []time.Time) []time.Time {
		for len(times) > 0 && now.Sub(times[0]) > HSWindow {
			times = times[1:]
		}
		return times
	}
	hs := trim(append(p.hs[host], now))
	khs := trim(append(p.hsKey[ks], now))
	if len(hs) >= HSCap || len(khs) >= HSCap {
		p.hs[host] = hs
		p.hsKey[ks] = khs
		p.mu.Unlock()
		p.linksRefuse.Add(1)
		p.rateLimited[0].Add(1)
		return fmt.Errorf("relay: too many handshakes from %s", host)
	}
	p.hs[host] = hs
	p.hsKey[ks] = khs
	p.linksAdmit.Add(1)
	p.mu.Unlock()
	return nil
}

// Bytes is the StreamBytes seam: the per-day quota and the per-stream rate
// cap. Exceeding either closes that stream — counted under its kind, never
// under the link (docs/relay.md, Limits).
func (p *policy) Bytes(from, to string, out bool, s uint64, n int) bool {
	p.mu.Lock()
	if out {
		p.bytesOut.Add(int64(n))
	} else {
		p.bytesIn.Add(int64(n))
	}

	key := from
	if !out {
		key = to
	}
	day := p.t().UTC().Format("2006-01-02")
	if p.day != day {
		p.day, p.totl = day, map[string]int64{}
	}
	if p.totl[key]+int64(n) > p.daily {
		p.mu.Unlock()
		p.rateLimited[2].Add(1)
		return false
	}
	p.totl[key] += int64(n)

	sk := fmt.Sprintf("%s>%s#%d", from, to, s)
	samples := append(p.rate[sk], rateSample{p.t(), int64(n)})
	keep := samples[:0]
	cutoff := p.t().Add(-time.Second)
	total := int64(0)
	for _, sm := range samples {
		if sm.at.After(cutoff) {
			keep = append(keep, sm)
			total += sm.n
		}
	}
	if total > int64(p.kbps)*1024 {
		p.rate[sk] = keep
		p.mu.Unlock()
		p.rateLimited[1].Add(1)
		return false
	}
	p.rate[sk] = keep
	p.streams[sk] = p.t()
	p.mu.Unlock()
	return true
}

func (p *policy) streamsOpen() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	cutoff := p.t().Add(-streamTTL)
	n := 0
	for _, at := range p.streams {
		if at.After(cutoff) {
			n++
		}
	}
	return int64(n)
}

type rateSample struct {
	at time.Time
	n  int64
}

func keyString(pub ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(pub)
}

func decodeKey(k string) ([]byte, error) {
	if i := strings.IndexByte(k, '='); i >= 0 && !strings.HasSuffix(k, "=") {
		return nil, fmt.Errorf("bad base64")
	}
	return base64.StdEncoding.DecodeString(k)
}