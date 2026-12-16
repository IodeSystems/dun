package datapolicy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/dunconfig"
)

// fakeCorrallm is corrallm as dun sees it: its /v1/models (owned_by
// corrallm, a per-model zdr when withZDR), and its chat, which records
// each body's provider field and refuses a ZDR request for "remote-x"
// with corrallm's 403 zdr_unavailable.
type fakeCorrallm struct {
	*httptest.Server
	mu        sync.Mutex
	providers []map[string]any
}

func newFakeCorrallm(t *testing.T, withZDR bool) *fakeCorrallm {
	f := &fakeCorrallm{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			zdr := func(b bool) string {
				if !withZDR {
					return ""
				}
				return fmt.Sprintf(`,"zdr":%v`, b)
			}
			fmt.Fprintf(w, `{"object":"list","data":[{"id":"local-q","object":"model","owned_by":"corrallm"%s},{"id":"remote-x","object":"model","owned_by":"corrallm","remote":true%s}]}`, zdr(true), zdr(false))
		case "/v1/chat/completions":
			b, _ := io.ReadAll(r.Body)
			var body struct {
				Model    string         `json:"model"`
				Provider map[string]any `json:"provider"`
			}
			_ = json.Unmarshal(b, &body)
			f.mu.Lock()
			f.providers = append(f.providers, body.Provider)
			f.mu.Unlock()
			if body.Provider["zdr"] == true && body.Model == "remote-x" {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error":{"message":"model \"remote-x\" cannot serve a zero-data-retention request","type":"zdr_unavailable","code":"zdr_unavailable"}}`)
				return
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	t.Cleanup(func() { dunconfig.ForgetFacts(f.URL) })
	dunconfig.ForgetFacts(f.URL)
	return f
}

func (f *fakeCorrallm) sent() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.providers...)
}

func chat(c *llm.Client) error {
	_, err := c.Chat(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil)
	return err
}

// A request under zero retention to corrallm (known by its model list)
// carries provider.zdr and data_collection deny; the person's confirmed
// pick (off) carries neither.
func TestGatewayRequestCarriesField(t *testing.T) {
	gw := newFakeCorrallm(t, false)
	p := dunconfig.ProviderConfig{Name: "corrallm", URL: gw.URL}
	if !Gateway(p) || !Honours(p, llm.DataPolicyZDR) || Why(p) != GatewayNote {
		t.Fatalf("corrallm not known as a gateway: %v %q", Gateway(p), Why(p))
	}
	c := llm.NewClient(gw.URL, "", "local-q")
	Client(c, p, llm.DataPolicyZDR)
	if c.Gateway != llm.GatewayCorrallm || c.AccountZDR {
		t.Fatalf("gateway %q, account %v: a gateway is named, not vouched for", c.Gateway, c.AccountZDR)
	}
	if err := chat(c); err != nil {
		t.Fatalf("zdr: %v", err)
	}
	off := llm.NewClient(gw.URL, "", "local-q")
	Client(off, p, llm.DataPolicyUnset)
	if err := chat(off); err != nil {
		t.Fatalf("off: %v", err)
	}
	got := gw.sent()
	if len(got) != 2 {
		t.Fatalf("%d requests", len(got))
	}
	if got[0]["zdr"] != true || got[0]["data_collection"] != "deny" {
		t.Errorf("under zdr: provider %v", got[0])
	}
	if got[1] != nil {
		t.Errorf("confirmed off: provider %v", got[1])
	}
}

// A provider named a gateway (provider-fields) gets the field without being corrallm, and
// no training asks data_collection deny alone.
func TestNamedGatewayGetsField(t *testing.T) {
	var mu sync.Mutex
	var provs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Provider map[string]any `json:"provider"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		provs = append(provs, body.Provider)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	withGateways(t, map[string]bool{srv.URL: false})
	p := dunconfig.ProviderConfig{Name: "gw", URL: srv.URL, Gateway: dunconfig.GatewayProviderFields}
	for _, pol := range []llm.DataPolicy{llm.DataPolicyZDR, llm.DataPolicyNoTrain} {
		c := llm.NewClient(srv.URL, "", "m")
		Client(c, p, pol)
		if err := chat(c); err != nil {
			t.Fatalf("%s: %v", pol, err)
		}
	}
	plain := llm.NewClient(srv.URL, "", "m")
	Client(plain, dunconfig.ProviderConfig{Name: "plain", URL: srv.URL}, llm.DataPolicyZDR)
	if err := chat(plain); err != nil {
		t.Fatalf("plain local: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(provs) != 3 || provs[0]["zdr"] != true || provs[0]["data_collection"] != "deny" {
		t.Fatalf("zdr: %v", provs)
	}
	if _, has := provs[1]["zdr"]; has || provs[1]["data_collection"] != "deny" {
		t.Errorf("no_train: %v", provs[1])
	}
	if provs[2] != nil {
		t.Errorf("a plain local server got the field: %v", provs[2])
	}
}

// corrallm's 403 zdr_unavailable is a data policy refusal
// (*llm.DataPolicyError, Reason zdr_unavailable), worded "no ZDR route
// for <model>"; the same reason in a stream's error event too.
func TestGatewayRefusalIsNoZDRRoute(t *testing.T) {
	gw := newFakeCorrallm(t, false)
	p := dunconfig.ProviderConfig{Name: "corrallm", URL: gw.URL}
	c := llm.NewClient(gw.URL, "", "remote-x")
	Client(c, p, llm.DataPolicyZDR)
	err := chat(c)
	var dp *llm.DataPolicyError
	if err == nil || !IsRefusal(err) || !errors.As(err, &dp) || dp.Reason != llm.ReasonZDRUnavailable {
		t.Fatalf("not read as a refusal: %v", err)
	}
	e := &Error{Policy: llm.DataPolicyZDR, Model: "remote-x", Err: err}
	if e.Error() != "no ZDR route for remote-x" {
		t.Errorf("%q", e.Error())
	}
	if IsRefusal(errors.New("llm: status 403: key refused")) {
		t.Error("an ordinary 403 read as a refusal")
	}

	stream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"error\":{\"message\":\"no member can serve a zero-data-retention request\",\"code\":\"zdr_unavailable\"}}\n\n")
	}))
	defer stream.Close()
	sc := llm.NewClient(stream.URL, "", "remote-x")
	Client(sc, dunconfig.ProviderConfig{Name: "gw", URL: stream.URL, Gateway: dunconfig.GatewayCorrallm}, llm.DataPolicyZDR)
	ch, err := sc.ChatStream(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, nil)
	var serr error
	if err == nil {
		for chunk := range ch {
			if e := chunk.Err(); e != nil {
				serr = e
			}
		}
	} else {
		serr = err
	}
	if !IsRefusal(serr) || !errors.As(serr, &dp) || dp.Reason != llm.ReasonZDRUnavailable {
		t.Fatalf("a stream's zdr_unavailable not read as a refusal: %v", serr)
	}
}

// A gateway's per-model zdr false marks that model; a list without the
// field marks none.
func TestNoZDRModels(t *testing.T) {
	for _, withZDR := range []bool{true, false} {
		gw := newFakeCorrallm(t, withZDR)
		ids, why := dunconfig.ListModels(gw.URL, "")
		if len(ids) != 2 {
			t.Fatalf("list: %v %s", ids, why)
		}
		got := dunconfig.NoZDRModels(gw.URL, ids)
		if withZDR && (len(got) != 1 || got[0] != "remote-x") {
			t.Errorf("with zdr: %v", got)
		}
		if !withZDR && got != nil {
			t.Errorf("without zdr: %v", got)
		}
	}
}

func TestAddField(t *testing.T) {
	b, ok := AddField([]byte(`{"model":"m","provider":{"order":["a"],"zdr":false}}`), llm.DataPolicyZDR)
	var v struct {
		Model    string         `json:"model"`
		Provider map[string]any `json:"provider"`
	}
	if !ok || json.Unmarshal(b, &v) != nil || v.Model != "m" || v.Provider["zdr"] != true ||
		v.Provider["data_collection"] != "deny" || v.Provider["order"] == nil {
		t.Errorf("%s", b)
	}
	if _, ok := AddField([]byte(`[1]`), llm.DataPolicyZDR); ok {
		t.Error("a body that is no object was changed")
	}
	if _, ok := AddField([]byte(`{}`), llm.DataPolicyUnset); ok {
		t.Error("off added the field")
	}
}

// A corrallm on loopback that did not answer when its client was built
// is named a provider-fields gateway, so once it is up its requests carry
// the fields; one that answers by the build is asked again and known.
func TestGatewayKnownAfterBuildGetsField(t *testing.T) {
	gw := newFakeCorrallm(t, false)
	old, oldA := gatewayAt, gatewayAnswered
	t.Cleanup(func() { gatewayAt, gatewayAnswered = old, oldA })
	down := func(base, _ string) bool {
		dunconfig.RecordFacts(base, dunconfig.ModelFacts{Unanswered: true})
		return false
	}
	gatewayAt, gatewayAnswered = down, down // down at the build
	p := dunconfig.ProviderConfig{Name: "corrallm", URL: gw.URL}
	c := llm.NewClient(gw.URL, "", "local-q")
	Client(c, p, llm.DataPolicyZDR)
	if c.Gateway != llm.GatewayProviderFields {
		t.Fatalf("gateway %q", c.Gateway)
	}
	if err := chat(c); err != nil {
		t.Fatal(err)
	}
	if got := gw.sent(); len(got) != 1 || got[0]["zdr"] != true {
		t.Errorf("sent %v", got)
	}

	gatewayAnswered = dunconfig.GatewayAnswered // up: the failed ask is not the answer
	again := llm.NewClient(gw.URL, "", "local-q")
	Client(again, p, llm.DataPolicyZDR)
	if again.Gateway != llm.GatewayCorrallm {
		t.Errorf("gateway %q once up", again.Gateway)
	}
}
