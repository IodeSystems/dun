package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeGateway answers chat completions as a model gateway does: JSON with
// usage, or a stream whose last event has it (when asked for); "nousage"
// in the last message leaves usage out. It keeps what it was sent.
type fakeGateway struct {
	mu   sync.Mutex
	reqs []fakeReq
}

type fakeReq struct {
	Auth, Who string
	Body      map[string]any
}

func (g *fakeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	g.mu.Lock()
	g.reqs = append(g.reqs, fakeReq{Auth: r.Header.Get("Authorization"), Who: r.Header.Get("X-Ux-Sim-Who"), Body: body})
	g.mu.Unlock()
	if r.URL.Path != "/v1/chat/completions" {
		http.Error(w, "no such path "+r.URL.Path, http.StatusNotFound)
		return
	}
	msgs, _ := body["messages"].([]any)
	last := fmt.Sprint(msgs[len(msgs)-1])
	usage := map[string]any{"prompt_tokens": 1000, "completion_tokens": 50}
	if st, _ := body["stream"].(bool); st {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hel\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n")
		if so, _ := body["stream_options"].(map[string]any); so["include_usage"] == true && !strings.Contains(last, "nousage") {
			b, _ := json.Marshal(map[string]any{"choices": []any{}, "usage": usage})
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		return
	}
	out := map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "<think>hmm</think>hello"}}}}
	if !strings.Contains(last, "nousage") {
		out["usage"] = usage
	}
	_ = json.NewEncoder(w).Encode(out)
}

func relayFor(t *testing.T, cfg simRelayConfig) (*simRelay, *fakeGateway, string) {
	t.Helper()
	g := &fakeGateway{}
	up := httptest.NewServer(g)
	t.Cleanup(up.Close)
	u, _ := url.Parse(up.URL + "/v1")
	cfg.Upstream = u
	if cfg.SpendFile == "" {
		cfg.SpendFile = filepath.Join(t.TempDir(), "spend.json")
	}
	r := newSimRelay(cfg)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return r, g, srv.URL
}

func post(t *testing.T, base, who, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer from-the-container")
	if who != "" {
		req.Header.Set("X-Ux-Sim-Who", who)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestSimRelay_KeyModelAndUsage(t *testing.T) {
	r, g, base := relayFor(t, simRelayConfig{Model: "the-model", Allow: map[string]bool{"judge-model": true}, Key: "sk-host", PriceIn: 300, PriceOut: 1500})
	code, out := post(t, base, "", `{"model":"paid-model","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(out, "hello") {
		t.Fatalf("%d %s", code, out)
	}
	code, out = post(t, base, "owner", `{"model":"the-model","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(out, `"lo"`) || !strings.Contains(out, "[DONE]") {
		t.Fatalf("stream: %d %s", code, out)
	}
	post(t, base, "judge", `{"model":"judge-model","messages":[{"role":"user","content":"hi"}]}`)
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, q := range g.reqs {
		if q.Auth != "Bearer sk-host" || q.Who != "" {
			t.Errorf("request %d: the gateway got Authorization %q, X-Ux-Sim-Who %q", i, q.Auth, q.Who)
		}
	}
	if g.reqs[0].Body["model"] != "the-model" || g.reqs[2].Body["model"] != "judge-model" {
		t.Errorf("models sent: %v, %v", g.reqs[0].Body["model"], g.reqs[2].Body["model"])
	}
	if so, _ := g.reqs[1].Body["stream_options"].(map[string]any); so["include_usage"] != true {
		t.Errorf("a stream is asked for its usage: %v", g.reqs[1].Body)
	}
	sp := r.Spend()
	if sp.Rewritten != 1 || sp.By["agent"].In != 1000 || sp.By["owner"].Out != 50 || sp.By["judge"].Calls != 1 || sp.Total.Calls != 3 {
		t.Errorf("spend: %+v agent %+v owner %+v", sp, sp.By["agent"], sp.By["owner"])
	}
	if want := 3 * (1000*300 + 50*1500) / 1e6; sp.Total.Cents < want-1e-9 || sp.Total.Cents > want+1e-9 {
		t.Errorf("cents %v, want %v", sp.Total.Cents, want)
	}
	if sp.Total.Estimated != 0 || sp.Hit {
		t.Errorf("%+v", sp)
	}
}

func TestSimRelay_EstimatesWithoutUsage(t *testing.T) {
	r, _, base := relayFor(t, simRelayConfig{Model: "m"})
	body := `{"model":"m","messages":[{"role":"user","content":"nousage ` + strings.Repeat("x", 400) + `"}]}`
	post(t, base, "", body)
	sp := r.Spend()
	if a := sp.By["agent"]; a.Estimated != 1 || a.In != len(body)/4 || a.Out == 0 {
		t.Errorf("estimated: %+v", a)
	}
}

func TestSimRelay_Cap(t *testing.T) {
	spend := filepath.Join(t.TempDir(), "spend.json")
	r, g, base := relayFor(t, simRelayConfig{Model: "m", MaxTokens: 1500, SpendFile: spend})
	msg := `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	if code, _ := post(t, base, "", msg); code != 200 {
		t.Fatal(code)
	}
	if r.Spend().Hit {
		t.Fatal("hit after 1050 tokens of 1500")
	}
	post(t, base, "owner", msg) // 2100: over
	if !r.Spend().Hit {
		t.Fatal("not hit at 2100 tokens of 1500")
	}
	for _, who := range []string{"", "owner"} {
		code, out := post(t, base, who, msg)
		if code != http.StatusPaymentRequired || !strings.Contains(out, simCapMessage) {
			t.Errorf("%q past the cap: %d %s", who, code, out)
		}
	}
	if code, _ := post(t, base, "judge", msg); code != 200 {
		t.Errorf("the judge past the cap: %d", code)
	}
	g.mu.Lock()
	n := len(g.reqs)
	g.mu.Unlock()
	if n != 3 {
		t.Errorf("the gateway got %d requests, want 3 (the refused ones never reach it)", n)
	}
	b, err := os.ReadFile(spend)
	if err != nil {
		t.Fatal(err)
	}
	var sp simSpend
	_ = json.Unmarshal(b, &sp)
	if !sp.Hit || sp.HitAt == "" || !strings.Contains(sp.HitWhy, "of 1500") || sp.By["agent"].Refused != 1 || sp.By["owner"].Refused != 1 {
		t.Errorf("the spend file: %s", b)
	}
}

func TestSimRelay_CentsCap(t *testing.T) {
	r, _, base := relayFor(t, simRelayConfig{Model: "m", MaxCents: 0.5, PriceIn: 300, PriceOut: 1500})
	post(t, base, "", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`) // 0.375¢
	if r.Spend().Hit {
		t.Fatal("hit at 0.375¢ of 0.5")
	}
	post(t, base, "", `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	if sp := r.Spend(); !sp.Hit || !strings.Contains(sp.HitWhy, "cents") {
		t.Errorf("%+v", sp)
	}
}

// The owner's and the judge's client reaches the gateway through the
// relay's unix socket, as a run does.
func TestSimLLM_ThroughTheSocket(t *testing.T) {
	g := &fakeGateway{}
	up := httptest.NewServer(g)
	defer up.Close()
	u, _ := url.Parse(up.URL)
	r := newSimRelay(simRelayConfig{Upstream: u, Model: "m"})
	dir, err := os.MkdirTemp("", "simrelay") // a socket's path is short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "model.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: r}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()
	c, err := newSimLLM("unix:"+sock, "/v1")
	if err != nil {
		t.Fatal(err)
	}
	ans, err := c.Chat("judge", "m", "system", "user")
	if err != nil || ans != "hello" {
		t.Fatalf("%q %v", ans, err)
	}
	if r.Spend().By["judge"].Calls != 1 {
		t.Errorf("%+v", r.Spend().By)
	}
}

func TestUsageOf(t *testing.T) {
	for js, want := range map[string][2]int{
		`{"usage":{"prompt_tokens":7,"completion_tokens":3}}`:             {7, 3},
		`{"usage":{"input_tokens":9,"output_tokens":4}}`:                  {9, 4},
		`{"type":"message_start","message":{"usage":{"input_tokens":5}}}`: {5, 0},
	} {
		var v map[string]any
		_ = json.Unmarshal([]byte(js), &v)
		in, out, ok := usageOf(v)
		if !ok || in != want[0] || out != want[1] {
			t.Errorf("%s: %d %d %v", js, in, out, ok)
		}
	}
	m := &usageMeter{}
	for _, l := range []string{"event: message_start\n", `data: {"type":"message_start","message":{"usage":{"input_tokens":12,"output_tokens":1}}}` + "\n", "\n", `data: {"type":"message_delta","usage":{"output_tokens":30}}` + "\n"} {
		m.feed([]byte(l))
	}
	if in, out, ok := m.result(); !ok || in != 12 || out != 30 {
		t.Errorf("anthropic's stream: %d %d %v", in, out, ok)
	}
}
