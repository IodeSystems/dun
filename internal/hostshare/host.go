package hostshare

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
)

// Upstream is a provider as its owner reaches it: its base URL (/v1
// included, as dun's config holds it) and its key.
type Upstream struct {
	URL string
	Key string
}

// MCPDef is an MCP server's definition on its owner, in mcp.json's names
// (internal/mcpserver.Spec, the gateway's ServerEntry): one of command,
// url or image. Env entries are "KEY=value", a value "$NAME" read from
// dund's environment.
type MCPDef struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     []string          `json:"env,omitempty"`
	URL     string            `json:"url,omitempty"`
	Bearer  string            `json:"bearer,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Image   string            `json:"image,omitempty"`
}

// Config is a Host's setup.
type Config struct {
	Peers *dundpeer.Manager
	// Dir is dund's state dir: offers.json, share-usage.json and the
	// listener's share.json live in it.
	Dir string
	// Provider is this host's provider by name (dun's config.json); MCP
	// its MCP server by id (the gateway's mcp.json, then dun's).
	Provider func(name string) (Upstream, bool)
	MCP      func(id string) (MCPDef, bool)
	// UseProvider puts host's provider name in this host's dun config as
	// a provider of kind peer ("<host>:<name>"), or takes it out; Used is
	// those in it now. Nil: providers are not used from here.
	UseProvider func(host, name string, on bool) error
	Used        func() []string
	// Podman runs an image server (default "podman"; never docker).
	Podman string
	Now    func() time.Time
	Client *http.Client
	Logf   func(string, ...any)
}

// Host is one dund's sharing: the owner's side and the user's.
type Host struct {
	peers    *dundpeer.Manager
	dir      string
	provider func(string) (Upstream, bool)
	mcp      func(string) (MCPDef, bool)
	use      func(string, string, bool) error
	used     func() []string
	podman   string
	now      func() time.Time
	client   *http.Client
	logf     func(string, ...any)

	store offerStore
	meter *meter

	mu     sync.Mutex
	offers []Offer
	live   map[string]map[*liveCall]bool // by subject: calls under way here, as owner
	stdio  *stdioHub
	lat    map[string]latency // by peer name
	ln     net.Listener
	srv    *http.Server
	token  string
	closed bool
}

type liveCall struct {
	caller string
	cancel context.CancelFunc
}

type latency struct {
	ms  float64
	at  time.Time
	err string
}

// New opens the offers and the meter, and takes share.list and share.http
// on c.Peers. Call it before c.Peers.Start, so the first hello says them.
func New(c Config) (*Host, error) {
	if c.Peers == nil || c.Dir == "" {
		return nil, errors.New("hostshare: Peers and Dir are needed")
	}
	h := &Host{peers: c.Peers, dir: c.Dir, provider: c.Provider, mcp: c.MCP, use: c.UseProvider, used: c.Used,
		podman: c.Podman, now: c.Now, client: c.Client, logf: c.Logf,
		store: offerStore{path: filepath.Join(c.Dir, "offers.json")},
		meter: openMeter(filepath.Join(c.Dir, "share-usage.json")),
		live:  map[string]map[*liveCall]bool{}, lat: map[string]latency{}}
	if h.provider == nil {
		h.provider = func(string) (Upstream, bool) { return Upstream{}, false }
	}
	if h.mcp == nil {
		h.mcp = func(string) (MCPDef, bool) { return MCPDef{}, false }
	}
	if h.podman == "" {
		h.podman = "podman"
	}
	if h.now == nil {
		h.now = time.Now
	}
	if h.client == nil {
		h.client = &http.Client{} // no timeout: a streamed answer runs as long as it runs
	}
	if h.logf == nil {
		h.logf = log.Printf
	}
	h.stdio = newStdioHub(h)
	os_, err := h.store.load()
	if err != nil {
		return nil, err
	}
	h.offers = os_
	c.Peers.Handle(ReqList, h.listHandler)
	c.Peers.HandleStream(StreamHTTP, h.httpHandler)
	return h, nil
}

// Close stops the listener and every call and MCP session under way here.
func (h *Host) Close() {
	h.mu.Lock()
	h.closed = true
	srv := h.srv
	var calls []*liveCall
	for _, m := range h.live {
		for c := range m {
			calls = append(calls, c)
		}
	}
	h.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
	for _, c := range calls {
		c.cancel()
	}
	h.stdio.closeAll()
}

// Offers is what this host offers.
func (h *Host) Offers() []Offer {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]Offer(nil), h.offers...)
}

func (h *Host) offer(kind, name string) (Offer, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, o := range h.offers {
		if o.Kind == kind && o.Name == name {
			return o, true
		}
	}
	return Offer{}, false
}

// maxSubject is acpsys's longest subject.
const maxSubject = 64

// Put makes (or replaces) an offer. It is recorded here and takes effect
// at once (ApprovalLocal); see ApprovalLocal for the approval to come. A
// host no longer named loses it at once: its calls under way are ended.
func (h *Host) Put(o Offer) (Offer, error) {
	if err := o.check(); err != nil {
		return Offer{}, err
	}
	self := h.peers.Name()
	if n := len(o.Subject(self)); n > maxSubject {
		return Offer{}, fmt.Errorf("%s: a subject of %d characters; the system's log takes %d (a shorter name)", o.Subject(self), n, maxSubject)
	}
	switch o.Kind {
	case KindProvider:
		if _, ok := h.provider(o.Name); !ok {
			return Offer{}, fmt.Errorf("no provider %q in this host's dun config", o.Name)
		}
	case KindMCP:
		if _, ok := h.mcp(o.Name); !ok {
			return Offer{}, fmt.Errorf("no MCP server %q defined on this host", o.Name)
		}
	}
	o.At = h.now().UTC()
	o.Approval = ApprovalLocal
	h.mu.Lock()
	next := make([]Offer, 0, len(h.offers)+1)
	for _, x := range h.offers {
		if x.Kind != o.Kind || x.Name != o.Name {
			next = append(next, x)
		}
	}
	next = append(next, o)
	if err := h.store.save(next); err != nil {
		h.mu.Unlock()
		return Offer{}, err
	}
	h.offers = next
	h.mu.Unlock()
	h.endCalls(o.Subject(self), func(caller string) bool { return !o.allows(caller) })
	return o, nil
}

// Withdraw takes an offer back; every call and MCP session on it ends.
func (h *Host) Withdraw(kind, name string) error {
	h.mu.Lock()
	var next []Offer
	found := false
	for _, x := range h.offers {
		if x.Kind == kind && x.Name == name {
			found = true
			continue
		}
		next = append(next, x)
	}
	if !found {
		h.mu.Unlock()
		return fmt.Errorf("this host does not offer %s %s", kind, name)
	}
	if err := h.store.save(next); err != nil {
		h.mu.Unlock()
		return err
	}
	h.offers = next
	h.mu.Unlock()
	h.endCalls(Offer{Kind: kind, Name: name}.Subject(h.peers.Name()), func(string) bool { return true })
	return nil
}

// endCalls cancels subject's calls under way from the callers drop
// says, and their MCP sessions.
func (h *Host) endCalls(subject string, drop func(caller string) bool) {
	h.mu.Lock()
	var cs []*liveCall
	for c := range h.live[subject] {
		if drop(c.caller) {
			cs = append(cs, c)
		}
	}
	h.mu.Unlock()
	for _, c := range cs {
		c.cancel()
	}
	h.stdio.closeWhere(subject, drop)
}

// track counts a call under way, for endCalls; the func takes it off.
func (h *Host) track(subject, caller string, cancel context.CancelFunc) (func(), bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, false
	}
	c := &liveCall{caller: caller, cancel: cancel}
	if h.live[subject] == nil {
		h.live[subject] = map[*liveCall]bool{}
	}
	h.live[subject][c] = true
	return func() {
		h.mu.Lock()
		delete(h.live[subject], c)
		h.mu.Unlock()
	}, true
}
