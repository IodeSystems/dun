package dunconfig

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// A ZDR gateway (docs/dun-acp.md "The data policy"): an OpenAI-compatible
// endpoint that reads OpenRouter's request field `provider: {"zdr": true,
// "data_collection": "deny"}` and enforces it, serving only models that
// retain nothing and refusing the rest with 403 zdr_unavailable before any
// upstream call. corrallm is one, known by its /v1/models: every entry is
// owned_by "corrallm". Its entries may carry `zdr` (true or false: whether
// that model, or lane, may serve a ZDR request); an older corrallm sends
// none, and nothing is marked. Any gateway may be named by hand
// (ProviderConfig.Gateway).

// The gateways a provider may be named (ProviderConfig.Gateway), as
// agentkit's coming llm.GatewayCorrallm and llm.GatewayProviderFields.
const (
	GatewayCorrallm       = "corrallm"
	GatewayProviderFields = "provider-fields"
)

// ParseGateway reads a gateway as typed: corrallm, provider-fields, or
// "" (none, off, false) none named.
func ParseGateway(s string) (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(s)); v {
	case "", "none", "off", "false":
		return "", nil
	case GatewayCorrallm, GatewayProviderFields:
		return v, nil
	}
	return "", fmt.Errorf("gateway %q: want %s, %s or none", s, GatewayCorrallm, GatewayProviderFields)
}

// corrallmOwner is corrallm's owned_by on every /v1/models entry.
const corrallmOwner = "corrallm"

// ModelFacts is what a /models answer said beyond its ids.
type ModelFacts struct {
	// Gateway: the endpoint is corrallm.
	Gateway bool
	// NoZDR is the models a gateway's list says cannot serve a ZDR
	// request (`"zdr": false`); nil when it says nothing.
	NoZDR map[string]bool
	// Blessed is the models a sharing owner's list says its person blessed
	// (`"dun_blessed": true`, hostshare): they run without ZDR there, and
	// here without the confirmation, marked "no ZDR · blessed".
	Blessed map[string]bool
	// Shared: the list is a sharing owner's, with its answer per model
	// (`dun_zdr`): NoZDR is read from it as from a gateway's.
	Shared bool
	// Unanswered: no list came (GatewayAt's ask failed), so Gateway false
	// says only "not known"; kept unansweredTTL.
	Unanswered bool
}

type factsEntry struct {
	f  ModelFacts
	at time.Time
}

var (
	factsMu sync.Mutex
	facts   = map[string]factsEntry{}
)

// factsTTL is how long a list's facts are kept before GatewayAt asks again;
// unansweredTTL how long a failed ask is (a gateway that was down is asked
// again soon, not taken for a plain server for minutes).
const (
	factsTTL      = 5 * time.Minute
	unansweredTTL = 15 * time.Second
)

// factsProbeTimeout bounds GatewayAt's own ask: a gateway on the person's
// machines answers at once.
var factsProbeTimeout = 3 * time.Second

func factsKey(base string) string { return strings.TrimRight(strings.TrimSpace(base), "/") }

func recordFacts(base string, f ModelFacts) {
	factsMu.Lock()
	facts[factsKey(base)] = factsEntry{f: f, at: time.Now()}
	factsMu.Unlock()
}

// FactsAt is what the last model list from base said, if one is kept.
func FactsAt(base string) (ModelFacts, bool) {
	factsMu.Lock()
	defer factsMu.Unlock()
	e, ok := facts[factsKey(base)]
	ttl := factsTTL
	if e.f.Unanswered {
		ttl = unansweredTTL
	}
	if !ok || time.Since(e.at) > ttl {
		return ModelFacts{}, false
	}
	return e.f, true
}

// GatewayAt says base is corrallm: from the last model list (kept five
// minutes), else asked now (GET /v1/models with key). An endpoint that
// does not answer is not one for now; that is kept briefly (Unanswered).
func GatewayAt(base, key string) bool {
	if strings.TrimSpace(base) == "" {
		return false
	}
	if f, ok := FactsAt(base); ok {
		return f.Gateway
	}
	return askGateway(base, key)
}

// GatewayAnswered is GatewayAt that takes no failed ask for an answer: a
// request about to go to base asks again (it is up, or the request fails
// too), so a corrallm that was down is never sent a request without the
// fields as a plain server's.
func GatewayAnswered(base, key string) bool {
	if strings.TrimSpace(base) == "" {
		return false
	}
	if f, ok := FactsAt(base); ok && !f.Unanswered {
		return f.Gateway
	}
	return askGateway(base, key)
}

func askGateway(base, key string) bool {
	ids, _ := AskModels(&http.Client{Timeout: factsProbeTimeout}, base, key)
	if len(ids) == 0 {
		recordFacts(base, ModelFacts{Unanswered: true})
		return false
	}
	f, _ := FactsAt(base)
	return f.Gateway
}

// NoZDRModels is the models the last list from base marked as unable to
// serve a ZDR request, sorted as listed; nil when it marked none.
func NoZDRModels(base string, ids []string) []string {
	f, ok := FactsAt(base)
	if !ok || len(f.NoZDR) == 0 {
		return nil
	}
	var out []string
	for _, id := range ids {
		if f.NoZDR[id] {
			out = append(out, id)
		}
	}
	return out
}

// BlessedModels is the models the last list from base said were blessed
// on a sharing owner (dun_blessed), sorted as listed; nil when none.
func BlessedModels(base string, ids []string) []string {
	f, ok := FactsAt(base)
	if !ok || len(f.Blessed) == 0 {
		return nil
	}
	var out []string
	for _, id := range ids {
		if f.Blessed[id] {
			out = append(out, id)
		}
	}
	return out
}

// RecordFacts keeps f as what base's list said (a test's, or a list read
// by other means).
func RecordFacts(base string, f ModelFacts) { recordFacts(base, f) }

// ForgetFacts drops what was kept about base (a test's fresh start).
func ForgetFacts(base string) {
	factsMu.Lock()
	delete(facts, factsKey(base))
	factsMu.Unlock()
}
