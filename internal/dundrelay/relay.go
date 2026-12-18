// Package dundrelay is the dund relay (docs/multi-host.md "Relay"): a dund-like process
// that admits invited dunds by their keys, links to each with dundpeer's
// handshake and sealing, and forwards only already-sealed streams with the
// hub's fwd.* framing. It holds no sessions and no peers: its state is the
// invite list and the per-key limit counters, in memory. The policy is
// dundpeer's Gate and StreamBytes seams; the caps and the framing are the
// hub's own.
package dundrelay

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
)

// Default phase-1 limits (docs/multi-host.md "Relay", Limits). Both are Config knobs.
const (
	DefaultStreamKbps = 8192 // kilobytes a second, per stream
	DefaultDailyBytes = 1 << 30
)

// HSWindow and HSCap size the handshake bucket as the hub's pairing rate
// limit is sized (dundpeer: pendingPerHost under pairWindow).
const (
	HSWindow = 5 * time.Minute
	HSCap    = 4
)

// Config sets a Relay up. Dir is its state dir (peers.json lives there).
// Addr is its listener's address; Invites seeds the invite list, which the
// operator otherwise grows out of band. StreamKbps and DailyBytes are the
// bandwidth limits; zero takes the defaults. Sweep is how often current
// links are re-checked against the invite list.
type Config struct {
	Dir        string
	Addr       string
	Invites    []string
	StreamKbps int
	DailyBytes int64
	Sweep      time.Duration
	Now        func() time.Time
}

// Relay is a running phase-1 relay.
type Relay struct {
	m      *dundpeer.Manager
	p      *policy
	addr   string
	srv    *http.Server
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New opens the relay: the dundpeer manager with the policy wired at the
// handshake and stream seams, the listener on Addr, and the sweep.
func New(c Config) (*Relay, error) {
	if c.StreamKbps == 0 {
		c.StreamKbps = DefaultStreamKbps
	}
	if c.DailyBytes == 0 {
		c.DailyBytes = DefaultDailyBytes
	}
	if c.Sweep == 0 {
		c.Sweep = 30 * time.Second
	}
	p := &policy{now: c.Now, kbps: c.StreamKbps, daily: c.DailyBytes,
		invites: map[string]bool{}, hs: map[string][]time.Time{},
		hsKey: map[string][]time.Time{},
		rate:  map[string][]rateSample{}, streams: map[string]time.Time{}}
	for _, k := range c.Invites {
		p.Invite(k)
	}
	m, err := dundpeer.Open(dundpeer.Config{
		Dir:         c.Dir,
		Gate:        p,
		StreamBytes: func(from, to string, out bool, s uint64, n int) bool { return p.Bytes(from, to, out, s, n) },
	})
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", c.Addr)
	if err != nil {
		return nil, err
	}
	r := &Relay{m: m, p: p, addr: ln.Addr().String()}
	mux := http.NewServeMux()
	mux.Handle("/peer", http.HandlerFunc(m.ServeHTTP))
	mux.Handle("/metrics", http.HandlerFunc(r.metricsHandler))
	r.srv = &http.Server{Handler: mux}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		_ = r.srv.Serve(ln)
	}()
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		t := time.NewTicker(c.Sweep)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				r.sweepOnce()
			}
		}
	}()
	return r, nil
}

// Invite adds a host key to the allowlist (docs/multi-host.md "Relay", Invite gate):
// out of band, and a secret — never logged, never in a metric label.
func (r *Relay) Invite(key string) error {
	if !keyOK(key) {
		return errors.New("relay: an invite is one ed25519 key, base64")
	}
	return r.p.Invite(key)
}

// Revoke drops a key: its next link is refused at the handshake, and the
// sweep closes what is up now.
func (r *Relay) Revoke(key string) { r.p.Revoke(key) }

// M is the relay's manager: pairing, links, the keepers' peers.
func (r *Relay) M() *dundpeer.Manager { return r.m }

// Self is the relay's own key — the Via of a relay candidate.
func (r *Relay) Self() ed25519.PublicKey { return r.m.Pub() }

// Addr is the relay's listener address.
func (r *Relay) Addr() string { return r.addr }

// Counters reads the metrics (docs/multi-host.md "Relay", Metrics).
func (r *Relay) Counters() Counters {
	return Counters{
		LinksAdmit:    r.p.linksAdmit.Load(),
		LinksRefuse:   r.p.linksRefuse.Load(),
		RateHandshake: r.p.rateLimited[0].Load(),
		RateBandwidth: r.p.rateLimited[1].Load(),
		RateQuota:     r.p.rateLimited[2].Load(),
		BytesOut:      r.p.bytesOut.Load(),
		BytesIn:       r.p.bytesIn.Load(),
		Streams:       r.p.streamsOpen(),
	}
}

// Counters are the relay's metrics, as they are served on /metrics.
type Counters struct {
	LinksAdmit, LinksRefuse                 int64
	RateHandshake, RateBandwidth, RateQuota int64
	BytesOut, BytesIn                       int64
	Streams                                 int64
}

// sweepOnce closes every up link whose key is no longer invited: removal
// is revocation, and a closed link's keeper is refused at the next
// handshake.
func (r *Relay) sweepOnce() {
	for _, k := range r.m.LinkedKeys() {
		if !r.p.invited(k) {
			r.m.CloseLink(k)
		}
	}
}

func (r *Relay) metricsHandler(w http.ResponseWriter, _ *http.Request) {
	c := r.Counters()
	fmt.Fprintf(w, "# HELP dund_relay_links Links admitted or refused by the invite gate.\n"+
		"# TYPE dund_relay_links counter\n"+
		"dund_relay_links{result=\"admit\"} %d\n"+
		"dund_relay_links{result=\"refuse\"} %d\n"+
		"# HELP dund_relay_streams Forwarded streams open now.\n"+
		"# TYPE dund_relay_streams gauge\n"+
		"dund_relay_streams %d\n"+
		"# HELP dund_relay_bytes_total Bytes forwarded, by direction (opener-to-far, far-to-opener).\n"+
		"# TYPE dund_relay_bytes_total counter\n"+
		"dund_relay_bytes_total{direction=\"out\"} %d\n"+
		"dund_relay_bytes_total{direction=\"in\"} %d\n"+
		"# HELP dund_relay_rate_limited_total Handshakes, streams and keys turned away by the limits.\n"+
		"# TYPE dund_relay_rate_limited_total counter\n"+
		"dund_relay_rate_limited_total{kind=\"handshake\"} %d\n"+
		"dund_relay_rate_limited_total{kind=\"bandwidth\"} %d\n"+
		"dund_relay_rate_limited_total{kind=\"quota\"} %d\n",
		c.LinksAdmit, c.LinksRefuse, c.Streams, c.BytesOut, c.BytesIn,
		c.RateHandshake, c.RateBandwidth, c.RateQuota)
}

// Close stops the relay.
func (r *Relay) Close() error {
	r.cancel()
	err := r.srv.Close()
	r.m.Close()
	r.wg.Wait()
	return err
}

var keyRE = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)

func keyOK(k string) bool {
	b, err := decodeKey(k)
	return err == nil && len(b) == ed25519.PublicKeySize && keyRE.MatchString(k)
}
