package datapolicy

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"reflect"
	"unsafe"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// The ZDR fields on a gateway's requests (docs/dun-acp.md "The data
// policy (as built)"). agentkit v0.51 writes OpenRouter's `provider:
// {"zdr": true, "data_collection": "deny"}` only for OpenRouter; a gateway
// that reads the same fields and enforces them (corrallm) would get
// requests that do not ask, and may serve a cloud model that keeps data.
// Until agentkit's option lands (v0.52: Client.Gateway =
// llm.GatewayCorrallm or llm.GatewayProviderFields, the fields merged into
// the body and the request not refused), dun puts the fields on itself,
// here and only here: setGateway is the one seam, and maps 1:1 to
// `c.Gateway = llm.Gateway(GatewayOf(p))` then (store:false on the openai
// dialect is agentkit's already, under any policy with AccountZDR).
//
// It wraps the client's HTTP transport. agentkit keeps its *http.Client
// unexported, so withField reaches it by reflection; a later agentkit
// without that field makes withField report false, and Client then does
// not vouch for the gateway, so agentkit refuses before sending (fail
// closed, and TestGatewayRequestCarriesField says so).

// setGateway makes every request c sends to provider p, while c asks for
// a policy and p is a gateway (gatewayLive), carry the fields: zdr and
// data_collection deny under ZDR, data_collection deny under no training.
// Both are read on each request: a client whose policy is off (the
// person's confirmed "Use it without ZDR") sends nothing extra, and a
// gateway known only after c was built (a corrallm that was down) gets
// them. It reports whether the fields could be put on c.
func setGateway(c *llm.Client, p dunconfig.ProviderConfig) bool {
	if p.Kind == dunconfig.ProviderPeer {
		return false // its owner's /p-zdr/ route asks; not a gateway here
	}
	hc := clientHTTP(c)
	if hc == nil {
		log.Printf("dun: cannot put the ZDR field on this agentkit's client; a ZDR gateway is not vouched for")
		return false
	}
	if _, ok := hc.Transport.(*fieldTransport); ok {
		return true
	}
	base := hc.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	hc.Transport = &fieldTransport{base: base, c: c, p: p}
	return true
}

// clientHTTP is c's own *http.Client (agentkit's unexported field http),
// nil when this agentkit has none.
func clientHTTP(c *llm.Client) *http.Client {
	if c == nil {
		return nil
	}
	f := reflect.ValueOf(c).Elem().FieldByName("http")
	if !f.IsValid() || f.Type() != reflect.TypeOf((*http.Client)(nil)) {
		return nil
	}
	hc := *(**http.Client)(unsafe.Pointer(f.UnsafeAddr()))
	return hc
}

// fieldTransport is setGateway's wrapper.
type fieldTransport struct {
	base http.RoundTripper
	c    *llm.Client
	p    dunconfig.ProviderConfig
}

func (t *fieldTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	policy := t.c.DataPolicy
	if req.Method != http.MethodPost || req.Body == nil || policy == llm.DataPolicyUnset || !gatewayLive(t.p) {
		return t.base.RoundTrip(req)
	}
	body, err := io.ReadAll(req.Body)
	req.Body.Close()
	if err != nil {
		return nil, err
	}
	if nb, ok := AddField(body, policy); ok {
		body = nb
	}
	r := req.Clone(req.Context())
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
	return t.base.RoundTrip(r)
}

// AddField puts the field for policy on body, a JSON object: `provider`'s
// data_collection "deny", and zdr true under ZDR, merged into what
// `provider` already holds (tightening only). A body that is not a JSON
// object, or a policy of off, is left as it is (false).
func AddField(body []byte, policy llm.DataPolicy) ([]byte, bool) {
	if policy == llm.DataPolicyUnset {
		return body, false
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(body, &top) != nil || top == nil {
		return body, false
	}
	prov := map[string]any{}
	if raw, ok := top["provider"]; ok {
		_ = json.Unmarshal(raw, &prov)
		if prov == nil {
			prov = map[string]any{}
		}
	}
	prov["data_collection"] = "deny"
	if policy == llm.DataPolicyZDR {
		prov["zdr"] = true
	}
	pb, err := json.Marshal(prov)
	if err != nil {
		return body, false
	}
	top["provider"] = pb
	nb, err := json.Marshal(top)
	if err != nil {
		return body, false
	}
	return nb, true
}
