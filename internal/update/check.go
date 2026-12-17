package update

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Checker is the gateway's look at the newest release (docs/relay.md
// "Updating": what the desk is told): the signed manifest, fetched and
// verified as an update verifies it, kept, and fetched again only when it
// is due: every Every after a check that worked, and after one that failed
// at Backoff, doubled each time up to Every. It installs nothing and
// records nothing but its own memory, so the update timer's replay state
// (StateFile) is only read: a manifest older than one the timer saw is
// refused here too.
//
// A check whose manifest does not verify (a bad signature, another
// product's, a replay) forgets the manifest it had: no answer rather than a
// wrong one. One the network did not answer keeps it, with the error.
//
// With BetaURL set it is the beta channel's look instead (beta.go): the
// unsigned beta manifest at BetaURL, checked as ParseBeta checks it, and
// refused when older than a beta the update timer saw (beta_version);
// ManifestURL and Keys are not used.
type Checker struct {
	ManifestURL string
	Keys        []PublicKey
	BetaURL     string
	Home        string // StateFile's folder: next keys endorsed, the newest manifest seen
	Fetch       *Fetcher
	Every       time.Duration // DefaultCheckEvery when 0
	Backoff     time.Duration // DefaultCheckBackoff when 0
	Now         func() time.Time

	mu       sync.Mutex
	m        *Manifest
	checked  time.Time // the last check, whatever came of it
	ok       time.Time // the last check that verified
	err      error
	fails    int
	next     time.Time
	inflight chan struct{}
}

// The cadence: a release reaches the update timer within its hour; the desk
// is told within a few hours, and a gateway nobody looks at fetches nothing.
const (
	DefaultCheckEvery   = 6 * time.Hour
	DefaultCheckBackoff = 15 * time.Minute
	// MinForced is the least time between two checks asked for by hand.
	MinForced = time.Minute
)

// Checked is what the last check came to.
type Checked struct {
	Manifest *Manifest // nil: none verified (yet), or the last one failed to verify
	At       time.Time // the last check
	OK       time.Time // the last one that verified
	Next     time.Time // when the next is due
	Err      error
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Checker) every() time.Duration {
	if c.Every > 0 {
		return c.Every
	}
	return DefaultCheckEvery
}

func (c *Checker) backoff() time.Duration {
	if c.Backoff > 0 {
		return c.Backoff
	}
	return DefaultCheckBackoff
}

// Last is what the last check came to, fetching nothing.
func (c *Checker) Last() Checked {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Checked{Manifest: c.m, At: c.checked, OK: c.ok, Next: c.next, Err: c.err}
}

// Due reports whether a check is due now.
func (c *Checker) Due() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inflight == nil && !c.now().Before(c.next)
}

// Get checks when a check is due and returns what the last one came to.
// One check runs at a time; a second caller waits for it.
func (c *Checker) Get(ctx context.Context) Checked {
	return c.run(ctx, false)
}

// Kick starts a check in the background when one is due, and returns at
// once (the desk's poll is never held up by the network).
func (c *Checker) Kick() {
	if c.Due() {
		go c.run(context.Background(), false)
	}
}

// Force checks now, unless the last check was less than MinForced ago.
func (c *Checker) Force(ctx context.Context) Checked {
	return c.run(ctx, true)
}

func (c *Checker) run(ctx context.Context, force bool) Checked {
	c.mu.Lock()
	for c.inflight != nil {
		ch := c.inflight
		c.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return c.Last()
		}
		c.mu.Lock()
		force = false // the check just made is the one asked for
	}
	now := c.now()
	due := !now.Before(c.next) || (force && now.Sub(c.checked) >= MinForced)
	if !due {
		c.mu.Unlock()
		return c.Last()
	}
	ch := make(chan struct{})
	c.inflight = ch
	c.mu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	m, err := c.fetch(cctx)
	cancel()

	c.mu.Lock()
	c.checked = c.now()
	c.err = err
	switch {
	case err == nil:
		c.m, c.ok, c.fails = m, c.checked, 0
		c.next = c.checked.Add(c.every())
	default:
		if IsVerify(err) || err == ErrNoKey {
			c.m = nil // no answer rather than a wrong one
		}
		c.fails++
		wait := c.backoff() << min(c.fails-1, 16)
		if wait > c.every() || wait <= 0 {
			wait = c.every()
		}
		c.next = c.checked.Add(wait)
	}
	c.inflight = nil
	close(ch)
	c.mu.Unlock()
	return c.Last()
}

// fetch is Latest, and the replay refusal against what the update timer
// has seen (StateFile), which it does not record.
func (c *Checker) fetch(ctx context.Context) (*Manifest, error) {
	f := c.Fetch
	if f == nil {
		f = &Fetcher{}
	}
	if c.BetaURL != "" {
		return c.fetchBeta(ctx, f)
	}
	if len(c.Keys) == 0 || c.ManifestURL == "" {
		return nil, ErrNoKey
	}
	m, err := Latest(ctx, f, c.ManifestURL, c.Keys, c.Home)
	if err != nil {
		return nil, err
	}
	st := loadState(StateFile(c.Home))
	mv, _ := ParseVersion(m.Version)
	if prev, err := ParseVersion(st.Version); err == nil && mv.Compare(prev) < 0 {
		return nil, &VerifyError{fmt.Sprintf("the manifest is %s, older than %s seen before (a replay?)", m.Version, st.Version)}
	}
	return m, nil
}

// fetchBeta is the beta manifest, checked (ParseBeta), and refused when
// older than the beta the update timer saw; it records nothing.
func (c *Checker) fetchBeta(ctx context.Context, f *Fetcher) (*Manifest, error) {
	body, err := f.Small(ctx, c.BetaURL, MaxManifest)
	if err != nil {
		return nil, err
	}
	m, err := ParseBeta(body, c.BetaURL)
	if err != nil {
		return nil, err
	}
	st := loadState(StateFile(c.Home))
	mv, _ := ParseVersion(m.Version)
	if prev, err := ParseVersion(st.BetaVersion); err == nil && mv.Compare(prev) < 0 {
		return nil, &VerifyError{fmt.Sprintf("the beta manifest is %s, older than %s seen before", m.Version, st.BetaVersion)}
	}
	return m, nil
}

// Compare says where current stands against latest: "current", "available"
// (latest is newer), "newer" (current is ahead: a development or test
// build), or "unknown" when either is not a release version.
func Compare(current, latest string) string {
	cv, err := ParseVersion(current)
	if err != nil {
		return "unknown"
	}
	lv, err := ParseVersion(latest)
	if err != nil {
		return "unknown"
	}
	switch c := lv.Compare(cv); {
	case c > 0:
		return "available"
	case c < 0:
		return "newer"
	}
	return "current"
}
