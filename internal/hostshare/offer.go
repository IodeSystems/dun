// Package hostshare is a host sharing its providers and MCP servers with
// the other hosts of a system, and using theirs (docs/multi-host.md
// "Sharing providers and MCP servers"; aw4 i_1m9ym2mga4x82d004myfyd).
//
// One rule for both: the thing runs on the host that has it (its key, its
// token, its network) and other hosts call it there, over the paired dund
// peer link. Nothing secret is copied. The owner offers it by name to
// named hosts; each call is checked against the offer where it runs: who
// calls, which models, the caller's daily cap, the session's ZDR policy.
//
// On each dund a Host is both sides: it answers its peers' calls on what
// it offers (owner.go), and it serves the processes on its own host a
// loopback listener (user.go) that carries their calls to the owner: an
// OpenAI-compatible provider at /p/<host>/<name>, an MCP server (Streamable
// HTTP) at /m/<host>/<id>, and a control API for the gateway at /share/.
package hostshare

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/fsutil"
)

// The kinds of thing offered.
const (
	KindProvider = "provider" // an OpenAI-compatible provider in the owner's dun config
	KindMCP      = "mcp"      // an MCP server in the owner's gateway or dun config
)

// How an offer was approved. On a host in a system an offer is a change
// to the system (acpsys.OpOffer, subject Subject, value Value), approved
// with a passkey or the authenticator like any, and the owner takes it
// from the folded log (FromLog; system.go): ApprovalSystem. A host in no
// system (an old single-host setup) records its offers itself
// (offers.json) and they take effect at once: ApprovalLocal.
const (
	ApprovalLocal  = "local"
	ApprovalSystem = "system"
)

// Offer is one thing this host shares: which hosts may call it and on
// what terms.
type Offer struct {
	Kind string `json:"kind"`
	// Name is the provider's name in the owner's dun config, or the MCP
	// server's id in its gateway's (or dun's) config.
	Name string `json:"name"`
	// Hosts are the hosts it is offered to, by this host's names for its
	// peers. None is offered to nobody.
	Hosts []string `json:"hosts"`
	// Models (provider) are the model ids a call may name; none is every
	// model the provider lists.
	Models []string `json:"models,omitempty"`
	// CapUSD (provider) is each host's spend a day, in USD, as the
	// provider reports it; a call past it is refused. Required: a provider
	// is never offered without a cap.
	CapUSD float64 `json:"capUSD,omitempty"`
	// ZDR (provider): this host vouches the provider keeps no data. A call
	// whose session asks for zero data retention is refused without it.
	ZDR bool `json:"zdr,omitempty"`
	// At is when it was made (drafted, for the system's); Approval how
	// (ApprovalLocal or ApprovalSystem).
	At       time.Time `json:"at"`
	Approval string    `json:"approval,omitempty"`
}

var (
	offerNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,40}$`)
	hostNameRE  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
)

// check validates o in place (hosts and models sorted, deduplicated).
func (o *Offer) check() error {
	switch o.Kind {
	case KindProvider, KindMCP:
	default:
		return fmt.Errorf("kind %q: provider or mcp", o.Kind)
	}
	if !offerNameRE.MatchString(o.Name) {
		return fmt.Errorf("name %q: lower-case letters, digits, '.', '_' and '-', up to 41 (it names the offer in the system's log)", o.Name)
	}
	if len(o.Hosts) == 0 {
		return errors.New("hosts: name the hosts it is offered to")
	}
	for _, h := range o.Hosts {
		if !hostNameRE.MatchString(h) {
			return fmt.Errorf("host %q is not a host name", h)
		}
	}
	o.Hosts = sortedSet(o.Hosts)
	o.Models = sortedSet(o.Models)
	if o.Kind == KindProvider {
		if o.CapUSD <= 0 {
			return errors.New("capUSD: a daily cap per host, in USD, above 0")
		}
	} else {
		if len(o.Models) > 0 || o.CapUSD != 0 || o.ZDR {
			return errors.New("models, capUSD and zdr are a provider's terms, not an MCP server's")
		}
	}
	return nil
}

func sortedSet(in []string) []string {
	var out []string
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// allows reports whether host may call it.
func (o Offer) allows(host string) bool { return slices.Contains(o.Hosts, host) }

// allowsModel reports whether a call may name model.
func (o Offer) allowsModel(model string) bool {
	return len(o.Models) == 0 || slices.Contains(o.Models, model)
}

// Subject is the offer's subject in the system's log: kind, owner and
// name ("provider:desktop:corrallm", "mcp:desktop:github"), so two hosts'
// offers of one name never meet.
func (o Offer) Subject(owner string) string { return o.Kind + ":" + owner + ":" + o.Name }

// Value is the offer's terms as an acpsys.Change's Value.
func (o Offer) Value() []byte {
	b, _ := json.Marshal(o)
	return b
}

// FromLog reads a folded log's Offers (subject → value) back as each
// owner's offers. A subject that is not an offer's is skipped.
func FromLog(offers map[string][]byte) map[string][]Offer {
	out := map[string][]Offer{}
	for subj, v := range offers {
		kind, rest, ok := strings.Cut(subj, ":")
		owner, name, ok2 := strings.Cut(rest, ":")
		if !ok || !ok2 {
			continue
		}
		var o Offer
		if json.Unmarshal(v, &o) != nil || o.Kind != kind || o.Name != name || o.check() != nil {
			continue
		}
		out[owner] = append(out[owner], o)
	}
	return out
}

// offerStore is offers.json in dund's state dir.
type offerStore struct{ path string }

type offerFile struct {
	Offers []Offer `json:"offers"`
}

func (st offerStore) load() ([]Offer, error) {
	b, err := os.ReadFile(st.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f offerFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", st.path, err)
	}
	return f.Offers, nil
}

func (st offerStore) save(os_ []Offer) error {
	sort.Slice(os_, func(i, j int) bool {
		if os_[i].Kind != os_[j].Kind {
			return os_[i].Kind < os_[j].Kind
		}
		return os_[i].Name < os_[j].Name
	})
	b, err := json.MarshalIndent(offerFile{Offers: os_}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomic(st.path, append(b, '\n'), 0o600)
}
