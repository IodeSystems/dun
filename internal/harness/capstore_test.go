package harness

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

// capsHome points DUN_HOME at a fresh dir and, before the dir is removed,
// waits for the background stores a Client's learning started.
func capsHome(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	t.Cleanup(WaitCapsStores)
}

// glmNone is Fireworks GLM-5.3's real answer to reasoning_effort "none"
// (2026-11-07, through corrallm).
const glmNone = `{"error":{"message":"GLM-5.3 is a thinking-only model; disabling thinking (reasoning_effort='none') is not supported.","type":"invalid_request_error","code":400}}`

// What a Client learns is stored in DUN_HOME and seeded into the next Client
// for the same (endpoint, model): the refusal is paid for once.
func TestCaps_LearnStoreSeed(t *testing.T) {
	capsHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(string(b), `"none"`) {
			w.WriteHeader(400)
			io.WriteString(w, glmNone)
			return
		}
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()

	newClient := func() *llm.Client {
		c := llm.NewClient(srv.URL+"/v1", "", "glm")
		c.SetReasoningDialect(llm.DialectOpenAI)
		c.RetryBudget = time.Millisecond
		TrackCaps(c, "")
		return c
	}
	c := newClient()
	// agentkit sends the refused request once more, translated (v0.34.0:
	// on by default), so the call answers.
	if _, err := c.ChatWithOpts(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, &llm.ChatOpts{Effort: llm.EffortNone}); err != nil {
		t.Fatalf("the refusal was not resent: %v", err)
	}
	if only, ok := c.Capabilities().ThinkingOnly(); !ok || !only {
		t.Fatalf("thinking-only not learned from the real GLM body: %+v", c.Capabilities().Facts)
	}
	// Stored in the background: wait for the file.
	snap := c.Capabilities()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := LoadCaps(snap.Endpoint, snap.Model).Facts[llm.CapReasoningThinkingOnly]; ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the learned fact was not stored in DUN_HOME")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if only, ok := newClient().Capabilities().ThinkingOnly(); !ok || !only {
		t.Error("a new client was not seeded from the store")
	}
}

// effort_off is pinned as a host fact; /model shows where each fact came from.
func TestCaps_EffortOffPinned(t *testing.T) {
	capsHome(t)
	c := llm.NewClient("https://llm.example/v1", "", "glm")
	TrackCaps(c, "low")
	caps := c.Capabilities()
	if off, ok := caps.OffEffort(); !ok || off != "low" || caps.Facts[llm.CapReasoningOff].Source != llm.SourceHost {
		t.Errorf("effort_off not pinned as host: %+v", caps.Facts)
	}
	if r := CapsReport(caps); !strings.Contains(r, "reasoning.off") || !strings.Contains(r, "host") {
		t.Errorf("report: %s", r)
	}
}

// With effort_off pinned, off goes on the wire as it: a fold never sends the
// "none" a thinking-only model refuses.
func TestCaps_PinTranslatesOff(t *testing.T) {
	capsHome(t)
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent = string(b)
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	c := llm.NewClient(srv.URL+"/v1", "", "glm")
	c.SetReasoningDialect(llm.DialectOpenAI)
	TrackCaps(c, "low")
	h := &Harness{}
	if _, err := c.ChatWithOpts(context.Background(), []llm.Message{{Role: "user", Content: "fold"}}, nil, h.foldOpts()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sent, `"reasoning_effort":"low"`) {
		t.Errorf("fold sent %s, want reasoning_effort low", sent)
	}
}

// The effort_off pin is not written to the store: removing it from the config
// must remove it.
func TestCaps_HostPinNotStored(t *testing.T) {
	capsHome(t)
	c := llm.NewClient("https://llm.example/v1", "", "glm")
	TrackCaps(c, "low")
	if err := storeSnapshot(c); err != nil {
		t.Fatal(err)
	}
	snap := c.Capabilities()
	if _, ok := LoadCaps(snap.Endpoint, snap.Model).Facts[llm.CapReasoningOff]; ok {
		t.Error("the host pin was stored")
	}
	c2 := llm.NewClient("https://llm.example/v1", "", "glm")
	TrackCaps(c2, "")
	if _, ok := c2.Capabilities().OffEffort(); ok {
		t.Error("the pin outlived its config")
	}
}

// Many learn events for one record, at once: no store fails, no temp file is
// left, and the file on disk is the final record.
func TestCaps_ConcurrentLearnLastWins(t *testing.T) {
	capsHome(t)
	c := llm.NewClient("https://llm.example/v1", "", "glm")
	TrackCaps(c, "")
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			snap := c.Capabilities()
			snap.Facts[fmt.Sprintf("k%d", i)] = llm.Fact{Value: fmt.Sprint(i), Source: llm.SourceObserved, At: time.Now()}
			c.SetCapabilities(snap)
			c.OnLearn(llm.Learned{Endpoint: snap.Endpoint, Model: snap.Model, Key: "k"})
		}(i)
	}
	wg.Wait()
	WaitCapsStores()
	final := c.Capabilities()
	got := LoadCaps(final.Endpoint, final.Model)
	if !reflect.DeepEqual(factKeys(got), factKeys(final)) {
		t.Errorf("disk has %v, final record has %v", factKeys(got), factKeys(final))
	}
	ents, _ := os.ReadDir(CapsDir())
	if len(ents) != 1 {
		t.Errorf("want one record file, have %d entries", len(ents))
	}
}

func factKeys(c llm.Capabilities) []string {
	var ks []string
	for k := range c.Facts {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// maxRefusal is OpenAI's shape for an effort value the model does not take.
const maxRefusal = `{"error":{"message":"Invalid value: 'max'. Supported values are: 'low', 'medium', and 'high'.","type":"invalid_request_error","param":"reasoning_effort","code":"unsupported_value"}}`

// A refusal through a gateway is stored in the record of the route that
// served it (agentkit v0.43.0: X-Corrallm-Served), not in the endpoint's ""
// record, and the next Client is seeded with that route's record.
func TestCaps_ProviderRecordStoredAndSeeded(t *testing.T) {
	capsHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set(llm.HeaderServed, "glm-fw")
		if strings.Contains(string(b), `"reasoning_effort":"max"`) {
			w.WriteHeader(400)
			io.WriteString(w, maxRefusal)
			return
		}
		io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	newClient := func() *llm.Client {
		c := llm.NewClient(srv.URL+"/v1", "", "glm")
		c.SetReasoningDialect(llm.DialectOpenAI)
		c.RetryBudget = time.Millisecond
		TrackCaps(c, "low")
		return c
	}
	c := newClient()
	if _, err := c.ChatWithOpts(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, nil, &llm.ChatOpts{Effort: llm.EffortMax}); err != nil {
		t.Fatal(err)
	}
	WaitCapsStores()
	snap := c.Capabilities()
	recs := LoadProviderCapsIn(CapsDir(), snap.Endpoint, snap.Model)
	if len(recs) != 2 || recs[0].Provider != "" || recs[1].Provider != "glm-fw" {
		t.Fatalf("stored records %+v, want \"\" and glm-fw", recs)
	}
	if r, _ := recs[1].RefusedEfforts(); !slices.Contains(r, "max") {
		t.Errorf("glm-fw refused = %v, want max", r)
	}
	if r, _ := recs[0].RefusedEfforts(); slices.Contains(r, "max") {
		t.Errorf("the route's refusal was stored as the endpoint's: %+v", recs[0].Facts)
	}
	if _, ok := recs[0].Facts[llm.CapReasoningOff]; ok {
		t.Error("the host pin was stored")
	}

	c2 := newClient()
	var got []string
	for _, r := range c2.ProviderCapabilities() {
		got = append(got, r.Provider)
	}
	if !slices.Equal(got, []string{"", "glm-fw"}) {
		t.Fatalf("seeded records %v, want \"\" and glm-fw", got)
	}
	if r, _ := c2.Capabilities().RefusedEfforts(); !slices.Contains(r, "max") {
		t.Errorf("the merged view lost the route's refusal: %v", r)
	}
	if off, ok := c2.Capabilities().OffEffort(); !ok || off != "low" {
		t.Errorf("effort_off pin lost: %q %v", off, ok)
	}
}

// A file written before agentkit v0.43.0 (endpoint+model, no providers) loads
// as the "" record; storing keeps it there and adds the routes beside it.
func TestCaps_LegacyFileIsTheEndpointRecord(t *testing.T) {
	capsHome(t)
	c := llm.NewClient("https://llm.example/v1", "", "glm")
	snap := c.Capabilities()
	legacy := fmt.Sprintf(`{"Endpoint":%q,"Model":%q,"Facts":{%q:{"Value":"true","Source":"refused"}}}`,
		snap.Endpoint, snap.Model, llm.CapReasoningThinkingOnly)
	if err := os.MkdirAll(CapsDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(capsFile(snap.Endpoint, snap.Model), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	TrackCaps(c, "")
	recs := c.ProviderCapabilities()
	if len(recs) != 1 || recs[0].Provider != "" || recs[0].Facts[llm.CapReasoningThinkingOnly].Value != "true" {
		t.Fatalf("seeded %+v, want the legacy facts as the \"\" record", recs)
	}
	if err := StoreCapsIn(CapsDir(), llm.Capabilities{Endpoint: snap.Endpoint, Model: snap.Model, Provider: "a/b",
		Facts: map[string]llm.Fact{llm.CapReasoningEffortsRefused: {Value: "max", Source: llm.SourceRefused}}}); err != nil {
		t.Fatal(err)
	}
	if got := LoadCaps(snap.Endpoint, snap.Model); got.Facts[llm.CapReasoningThinkingOnly].Value != "true" {
		t.Errorf("storing a route's record lost the endpoint's: %+v", got.Facts)
	}
	if recs := LoadProviderCapsIn(CapsDir(), snap.Endpoint, snap.Model); len(recs) != 2 || recs[1].Provider != "a/b" {
		t.Errorf("records %+v, want \"\" and a/b", recs)
	}
}
