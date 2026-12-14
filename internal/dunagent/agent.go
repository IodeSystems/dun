// Package dunagent is the host side of dun's multi-host (docs/multi-host.md):
// the dun-agent binary a person runs on the machine that will serve MCP
// servers from. It pairs with the engine's dund over /peer — a host is a
// peer dund records as one (internal/dundpeer), so there is no wire
// protocol of its own here — and then keeps the link up, redialling dund
// as the dundpeer manager does.
package dunagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/iodesystems/dun/internal/dunconfig"
	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/proto"
)

// Config is a Run's setup. Dir is the agent's state dir — its identity and
// its record of the dund, made 0700 at first use. DundAddr is the engine's
// dund web listener, host:port or a URL (dun dund enable web there). Out
// takes the pairing code and the result; nil discards. The rest have
// defaults, and tests set them.
type Config struct {
	Dir      string
	Name     string // this host's name as a peer; "" keeps the saved one (the host's name, by default)
	DundAddr string
	Build    string
	Out      io.Writer
	// OnCode, when set, is called with the pairing code as it is shown — a
	// test types it on the dund from there, not inside the call.
	OnCode func(dundpeer.Code)
	// Timing overrides, as dundpeer.Config has them (tests).
	Backoff   func(int) time.Duration
	PingEvery time.Duration
	Linger    time.Duration
	PollEvery time.Duration
}

// DefaultDir is the agent's state dir under dun's home.
func DefaultDir() string { return filepath.Join(dunconfig.DunHome(), "dun-agent") }

// Run pairs with the dund at c.DundAddr and keeps the link up until ctx is
// done. Pairing shows a code: within CodeTTL the person types
// `dun dund pair <code>` on the engine host, and the dund then records
// this host as a peer — a paired host. Once paired, the link is kept: the
// manager redials dund, and a later Run over the same Dir pairs nothing
// again, it authenticates with the saved key.
func Run(ctx context.Context, c Config) error {
	if c.DundAddr == "" {
		return errors.New("dun-agent: needs the engine's dund: --dund host:port (run `dun dund enable web` there)")
	}
	if c.Dir == "" {
		c.Dir = DefaultDir()
	}
	if c.Out == nil {
		c.Out = io.Discard
	}
	if c.Name != "" {
		if err := dundpeer.WriteName(c.Dir, c.Name); err != nil {
			return err
		}
	}
	m, err := dundpeer.Open(dundpeer.Config{
		Dir: c.Dir, Build: c.Build, NoForward: true,
		Backoff: c.Backoff, PingEvery: c.PingEvery, Linger: c.Linger, PollEvery: c.PollEvery,
	})
	if err != nil {
		return err
	}
	m.Start()
	defer m.Close()
	// The pairing waits for the code to be typed on the engine host: as
	// long as CodeTTL says, then a little for the record to come back.
	pctx, cancel := context.WithTimeout(ctx, dundpeer.CodeTTL+time.Minute)
	defer cancel()
	p, err := m.Connect(pctx, c.DundAddr, func(cd dundpeer.Code) {
		fmt.Fprint(c.Out, dundpeer.FormatConnect(proto.DundPeerConnect{
			State: "waiting", Code: cd.Code, Name: cd.Name, Fingerprint: cd.Fingerprint, Expires: cd.Expires,
		}))
		fmt.Fprintln(c.Out)
		if c.OnCode != nil {
			c.OnCode(cd)
		}
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Out, "paired with dund %s (key %s): this host is recorded there as %s (key %s), link up\n",
		p.Name, dundpeer.Fingerprint(p.PubKey()), m.Name(), dundpeer.Fingerprint(m.Pub()))
	<-ctx.Done()
	return nil
}
