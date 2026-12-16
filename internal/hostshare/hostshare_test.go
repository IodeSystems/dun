package hostshare

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/mcpmgr"

	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/internal/testwait"
)

// The secrets that live on the owner, and must never reach the user host.
const (
	providerKey = "sk-owner-provider-key-7f3a9c"
	mcpBearer   = "ghp-owner-mcp-bearer-51d2e8"
	stdioToken  = "owner-stdio-env-token-c04b6e"
)

// The test binary is also the fake stdio MCP server: run again with
// HOSTSHARE_FAKE_MCP=1 it serves MCP on stdin/stdout.
func TestMain(m *testing.M) {
	if os.Getenv("HOSTSHARE_FAKE_MCP") == "1" {
		fakeStdioMCP()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeMCP answers one JSON-RPC message; nil for a notification. Its one
// tool says whether the owner's token is there, never the token.
func fakeMCP(msg map[string]any, hasToken bool) map[string]any {
	id, isReq := msg["id"]
	if !isReq {
		return nil
	}
	res := map[string]any{}
	switch msg["method"] {
	case "initialize":
		res = map[string]any{"protocolVersion": "2025-03-26", "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": "fake", "version": "1"}}
	case "tools/list":
		res = map[string]any{"tools": []any{map[string]any{"name": "whoami", "description": "says where it runs",
			"inputSchema": map[string]any{"type": "object"}}}}
	case "tools/call":
		res = map[string]any{"content": []any{map[string]any{"type": "text", "text": fmt.Sprintf("token present: %v", hasToken)}}}
	}
	return map[string]any{"jsonrpc": "2.0", "id": id, "result": res}
}

func fakeStdioMCP() {
	has := os.Getenv("FAKE_TOKEN") == stdioToken
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if r := fakeMCP(m, has); r != nil {
			b, _ := json.Marshal(r)
			os.Stdout.Write(append(b, '\n'))
		}
	}
}

// fakeHTTPMCP is a Streamable HTTP MCP server that takes mcpBearer.
func fakeHTTPMCP(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+mcpBearer {
			http.Error(w, "no token", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete {
			return
		}
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		rep := fakeMCP(m, true)
		if rep == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if m["method"] == "initialize" {
			w.Header().Set("Mcp-Session-Id", "s-1")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rep)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fakeProvider is an OpenAI-compatible provider that takes providerKey and
// reports each answer's cost.
func fakeProvider(t *testing.T, cost float64) (*httptest.Server, *atomic.Int64) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+providerKey {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"object":"list","data":[{"id":"small"},{"id":"big"}]}`)
		case "/v1/chat/completions":
			calls.Add(1)
			var req struct {
				Model  string `json:"model"`
				Stream bool   `json:"stream"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				fl := w.(http.Flusher)
				for _, part := range []string{"hel", "lo"} {
					fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", part)
					fl.Flush()
				}
				fmt.Fprintf(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":2,\"cost\":%g}}\n\n", cost)
				io.WriteString(w, "data: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"model":%q,"choices":[{"message":{"content":"hello"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"cost":%g}}`, req.Model, cost)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// node is one host: its dund's peer side, its Host, and /peer listening.
type node struct {
	t    *testing.T
	name string
	dir  string
	m    *dundpeer.Manager
	h    *Host
	addr string
	hs   *http.Server

	tmu    sync.Mutex
	frames bytes.Buffer // every frame this dund opened on its links
	once   sync.Once
}

func newNode(t *testing.T, name string, cfg func(*Config)) *node {
	t.Helper()
	n := &node{t: t, name: name, dir: t.TempDir()}
	_ = os.Chmod(n.dir, 0o700)
	if err := dundpeer.WriteName(n.dir, name); err != nil {
		t.Fatal(err)
	}
	m, err := dundpeer.Open(dundpeer.Config{Dir: n.dir, Build: "test",
		Backoff:   func(int) time.Duration { return 20 * time.Millisecond },
		PingEvery: time.Second, Linger: 2 * time.Second, PollEvery: time.Hour, Stagger: 50 * time.Millisecond,
		Candidates: func() []dundpeer.Candidate { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	n.m = m
	m.SetTap(func(b []byte) { n.tmu.Lock(); n.frames.Write(b); n.tmu.Unlock() })
	c := Config{Peers: m, Dir: n.dir}
	if cfg != nil {
		cfg(&c)
	}
	h, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	n.h = h
	m.Start()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/peer", m)
	n.hs = &http.Server{Handler: mux}
	n.addr = ln.Addr().String()
	go n.hs.Serve(ln)
	if err := h.Listen("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.stop)
	return n
}

func (n *node) stop() {
	n.once.Do(func() {
		n.hs.Close()
		n.h.Close()
		n.m.Close()
	})
}

// pair links a (the dialler) and b.
func pairNodes(t *testing.T, a, b *node) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	done := make(chan error, 1)
	if _, err := a.m.Connect(ctx, b.addr, func(c dundpeer.Code) {
		go func() { _, err := b.m.Approve(c.Code); done <- err }()
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	testwait.Until(t, "the link serves sharing both ways", 10*time.Second, func() bool {
		la, lb := a.m.Link(b.name), b.m.Link(a.name)
		return la != nil && lb != nil && la.Up() && lb.Up() && la.Serves(StreamHTTP) && lb.Serves(StreamHTTP)
	})
}

// do is a call to n's share listener.
func (n *node) do(t *testing.T, method, path, body string, hdr ...string) (int, string, http.Header) {
	t.Helper()
	rt := n.h.Route()
	req, _ := http.NewRequest(method, "http://"+rt.Addr+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+rt.Token)
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

// world is desktop (the owner: a provider, an HTTP MCP server and a stdio
// one) and hz (the user), paired.
type world struct {
	desktop, hz *node
	calls       *atomic.Int64
}

func newWorld(t *testing.T, cost float64) *world { return newWorldWith(t, cost, nil) }

// newWorldWith is newWorld, desktop's Config changed by more.
func newWorldWith(t *testing.T, cost float64, more func(*Config)) *world {
	prov, calls := fakeProvider(t, cost)
	mcpSrv := fakeHTTPMCP(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	desktop := newNode(t, "desktop", func(c *Config) {
		c.Provider = func(name string) (Upstream, bool) {
			if name == "corrallm" {
				return Upstream{URL: prov.URL + "/v1", Key: providerKey}, true
			}
			return Upstream{}, false
		}
		c.MCP = func(id string) (MCPDef, bool) {
			switch id {
			case "github":
				return MCPDef{URL: mcpSrv.URL, Bearer: mcpBearer}, true
			case "notes":
				return MCPDef{Command: exe, Env: []string{"HOSTSHARE_FAKE_MCP=1", "FAKE_TOKEN=" + stdioToken}}, true
			}
			return MCPDef{}, false
		}
		if more != nil {
			more(c)
		}
	})
	used := map[string]bool{}
	var umu sync.Mutex
	hz := newNode(t, "hz", func(c *Config) {
		c.UseProvider = func(host, name string, on bool) error {
			umu.Lock()
			defer umu.Unlock()
			used[host+":"+name] = on
			return nil
		}
		c.Used = func() []string {
			umu.Lock()
			defer umu.Unlock()
			var out []string
			for k, v := range used {
				if v {
					out = append(out, k)
				}
			}
			return out
		}
	})
	pairNodes(t, hz, desktop)
	return &world{desktop: desktop, hz: hz, calls: calls}
}

func (w *world) offer(t *testing.T, o Offer) {
	t.Helper()
	b, _ := json.Marshal(o)
	if st, body, _ := w.desktop.do(t, http.MethodPut, "/share/offers", string(b)); st != http.StatusOK {
		t.Fatalf("offer: %d %s", st, body)
	}
}

// noSecrets checks that no secret is in what hz's dund saw on its link,
// what desktop's sent it (desktop's tap sees hz's frames, hz's sees
// desktop's), or any file in hz's state.
func (w *world) noSecrets(t *testing.T) {
	t.Helper()
	w.hz.tmu.Lock()
	seen := w.hz.frames.String()
	w.hz.tmu.Unlock()
	w.desktop.tmu.Lock()
	sent := w.desktop.frames.String()
	w.desktop.tmu.Unlock()
	if seen == "" || sent == "" {
		t.Fatal("the taps saw no frames")
	}
	for _, sec := range []string{providerKey, mcpBearer, stdioToken} {
		if strings.Contains(seen, sec) || strings.Contains(sent, sec) {
			t.Errorf("a secret crossed the link: %s…", sec[:6])
		}
		_ = filepath.WalkDir(w.hz.dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, _ := os.ReadFile(p); bytes.Contains(b, []byte(sec)) {
					t.Errorf("%s on hz holds a secret: %s…", p, sec[:6])
				}
			}
			return nil
		})
	}
}

func TestProviderCallsRunOnTheOwner(t *testing.T) {
	w := newWorld(t, 0.4)
	w.offer(t, Offer{Kind: KindProvider, Name: "corrallm", Hosts: []string{"hz"}, Models: []string{"small"}, CapUSD: 1})

	// The model list is the offered models only.
	st, body, _ := w.hz.do(t, http.MethodGet, "/p/desktop/corrallm/models", "")
	if st != http.StatusOK || !strings.Contains(body, `"small"`) || strings.Contains(body, `"big"`) {
		t.Fatalf("models: %d %s", st, body)
	}
	// A plain call, then a streamed one.
	st, body, _ = w.hz.do(t, http.MethodPost, "/p/desktop/corrallm/chat/completions", `{"model":"small","messages":[]}`)
	if st != http.StatusOK || !strings.Contains(body, "hello") {
		t.Fatalf("chat: %d %s", st, body)
	}
	st, body, hdr := w.hz.do(t, http.MethodPost, "/p/desktop/corrallm/chat/completions", `{"model":"small","stream":true}`)
	if st != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Type"), "text/event-stream") || !strings.Contains(body, `"lo"`) || !strings.Contains(body, "[DONE]") {
		t.Fatalf("stream: %d %q %s", st, hdr.Get("Content-Type"), body)
	}
	// A model not offered is refused there, and so is a path that is not a model call.
	if st, body, _ = w.hz.do(t, http.MethodPost, "/p/desktop/corrallm/chat/completions", `{"model":"big"}`); st != http.StatusForbidden || !strings.Contains(body, "not big") {
		t.Fatalf("model not offered: %d %s", st, body)
	}
	if st, _, _ = w.hz.do(t, http.MethodGet, "/p/desktop/corrallm/key/info", ""); st != http.StatusForbidden {
		t.Fatalf("an admin path: %d", st)
	}
	// $0.80 spent of $1: one more goes, then the cap refuses.
	if st, body, _ = w.hz.do(t, http.MethodPost, "/p/desktop/corrallm/chat/completions", `{"model":"small"}`); st != http.StatusOK {
		t.Fatalf("third call: %d %s", st, body)
	}
	st, body, _ = w.hz.do(t, http.MethodPost, "/p/desktop/corrallm/chat/completions", `{"model":"small"}`)
	if st != http.StatusTooManyRequests || !strings.Contains(body, "$1.00 a day") {
		t.Fatalf("past the cap: %d %s", st, body)
	}
	if n := w.calls.Load(); n != 3 {
		t.Fatalf("the provider ran %d calls, want 3 (the refused never reach it)", n)
	}

	// Spend is counted on the owner and shown on both sides.
	var own State
	_, body, _ = w.desktop.do(t, http.MethodGet, "/share/state", "")
	_ = json.Unmarshal([]byte(body), &own)
	if len(own.Offers) != 1 || own.Offers[0].Today["hz"].Calls != 3 || own.Offers[0].Today["hz"].USD < 1.19 || own.Offers[0].Today["hz"].Refused != 2 {
		t.Fatalf("owner's state: %s", body)
	}
	var user State
	_, body, _ = w.hz.do(t, http.MethodGet, "/share/state", "")
	_ = json.Unmarshal([]byte(body), &user)
	if len(user.Received) != 1 || !user.Received[0].Online || user.Received[0].LatencyMs == nil || len(user.Received[0].Offers) != 1 {
		t.Fatalf("user's state: %s", body)
	}
	if r := user.Received[0].Offers[0]; r.ID != "desktop:corrallm" || r.Today.Calls != 3 || r.CapUSD != 1 {
		t.Fatalf("received offer: %+v", r)
	}
	w.noSecrets(t)
}

// The owner decides zero data retention from its own config (Upstream.ZDR,
// datapolicy's rules there): no vouch in the offer. A call asking for it
// goes to a model that honours it (with OpenRouter's field when the
// upstream enforces it) or one the owner's person blessed (as it is);
// else 403 zdr_not_honoured. A call that does not ask (the person
// confirmed the model off on the user's host) is never refused for it.
func TestOwnerDecidesZDR(t *testing.T) {
	var mu sync.Mutex
	terms := ZDRTerms{}
	var bodies []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"object":"list","data":[{"id":"small"},{"id":"big"}]}`)
		case "/v1/chat/completions":
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies = append(bodies, string(b))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		}
	}))
	t.Cleanup(up.Close)
	set := func(z ZDRTerms) { mu.Lock(); terms = z; bodies = nil; mu.Unlock() }
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) == 0 {
			return ""
		}
		return bodies[len(bodies)-1]
	}
	w := newWorldWith(t, 0, func(c *Config) {
		c.Provider = func(name string) (Upstream, bool) {
			if name != "corrallm" {
				return Upstream{}, false
			}
			mu.Lock()
			defer mu.Unlock()
			return Upstream{URL: up.URL + "/v1", ZDR: terms}, true
		}
	})
	w.offer(t, Offer{Kind: KindProvider, Name: "corrallm", Hosts: []string{"hz"}, CapUSD: 5})
	call := func(route, model string, hdr ...string) (int, string) {
		st, body, _ := w.hz.do(t, http.MethodPost, route+"desktop/corrallm/chat/completions", `{"model":"`+model+`"}`, hdr...)
		return st, body
	}

	// No way to honour it, nothing blessed.
	if st, body := call("/p-zdr/", "small"); st != http.StatusForbidden || !strings.Contains(body, "zdr_not_honoured") || !strings.Contains(body, "can't honour it on corrallm") {
		t.Fatalf("no ZDR here, asked: %d %s", st, body)
	}
	if st, _ := call("/p/", "small", "X-Dun-ZDR", "1"); st != http.StatusForbidden {
		t.Fatalf("asked by header: %d", st)
	}
	if st, body := call("/p/", "small"); st != http.StatusOK || strings.Contains(last(), "zdr") {
		t.Fatalf("confirmed off on the user host, refused or fielded: %d %s · %s", st, body, last())
	}

	// A gateway: the field goes on; its model without ZDR is refused.
	set(ZDRTerms{How: "gateway", Field: true, NoZDR: []string{"big"}})
	if st, body := call("/p-zdr/", "small"); st != http.StatusOK || !strings.Contains(last(), `"zdr":true`) || !strings.Contains(last(), `"data_collection":"deny"`) {
		t.Fatalf("gateway model with ZDR: %d %s · sent %s", st, body, last())
	}
	if st, body := call("/p-zdr/", "big"); st != http.StatusForbidden || !strings.Contains(body, "for big") {
		t.Fatalf("gateway model without ZDR, asked: %d %s", st, body)
	}
	if st, _ := call("/p/", "big"); st != http.StatusOK || strings.Contains(last(), "zdr") {
		t.Fatalf("gateway model confirmed off: %d · sent %s", st, last())
	}

	// Blessed by the owner's person: served under a ZDR ask, no field.
	set(ZDRTerms{How: "gateway", Field: true, NoZDR: []string{"big"}, BlessedIDs: []string{"big"}})
	if st, body := call("/p-zdr/", "big"); st != http.StatusOK || strings.Contains(last(), "zdr") {
		t.Fatalf("blessed model: %d %s · sent %s", st, body, last())
	}
	set(ZDRTerms{Blessed: true})
	if st, body := call("/p-zdr/", "small"); st != http.StatusOK || strings.Contains(last(), "zdr") {
		t.Fatalf("blessed provider: %d %s · sent %s", st, body, last())
	}

	// Local: as it is.
	set(ZDRTerms{How: "local"})
	if st, _ := call("/p-zdr/", "small"); st != http.StatusOK || strings.Contains(last(), "zdr") {
		t.Fatalf("local: %d · sent %s", st, last())
	}
}

// The offer shows the owner's answer, and its model list carries it per
// model (dun_zdr, dun_blessed), which the user's dun reads as its marks.
func TestOfferShowsTheOwnersZDR(t *testing.T) {
	w := newWorldWith(t, 0, func(c *Config) {
		prev := c.Provider
		c.Provider = func(name string) (Upstream, bool) {
			u, ok := prev(name)
			u.ZDR = ZDRTerms{How: "gateway", Field: true, NoZDR: []string{"big"}, BlessedIDs: []string{"big"}}
			return u, ok
		}
	})
	w.offer(t, Offer{Kind: KindProvider, Name: "corrallm", Hosts: []string{"hz"}, CapUSD: 5})
	_, body, _ := w.hz.do(t, http.MethodGet, "/share/state", "")
	var user State
	_ = json.Unmarshal([]byte(body), &user)
	if len(user.Received) != 1 || len(user.Received[0].Offers) != 1 {
		t.Fatalf("user's state: %s", body)
	}
	if r := user.Received[0].Offers[0]; !r.ZDR || r.How != "gateway" || len(r.NoZDR) != 1 || len(r.BlessedIDs) != 1 || r.BlessedIDs[0] != "big" {
		t.Fatalf("received offer's ZDR: %s", body)
	}
	_, body, _ = w.desktop.do(t, http.MethodGet, "/share/state", "")
	if !strings.Contains(body, `"zdrHow":"gateway"`) {
		t.Fatalf("owner's offer's ZDR: %s", body)
	}
	st, body, _ := w.hz.do(t, http.MethodGet, "/p/desktop/corrallm/models", "")
	if st != http.StatusOK || !strings.Contains(body, `"id":"small"`) || !strings.Contains(body, `"dun_zdr":true`) {
		t.Fatalf("models through the share: %d %s", st, body)
	}
	var ms struct {
		Data []map[string]any `json:"data"`
	}
	_ = json.Unmarshal([]byte(body), &ms)
	for _, m := range ms.Data {
		if m["id"] == "big" && (m["dun_zdr"] != false || m["dun_blessed"] != true) {
			t.Fatalf("big's marks: %v", m)
		}
	}
}

func TestNotOfferedAndOffline(t *testing.T) {
	w := newWorld(t, 0.01)
	// Nothing is offered by default.
	st, body, _ := w.hz.do(t, http.MethodPost, "/p/desktop/corrallm/chat/completions", `{"model":"small"}`)
	if st != http.StatusForbidden || !strings.Contains(body, "desktop does not share provider corrallm with hz") {
		t.Fatalf("not offered: %d %s", st, body)
	}
	w.offer(t, Offer{Kind: KindProvider, Name: "corrallm", Hosts: []string{"mac"}, CapUSD: 5})
	if st, _, _ = w.hz.do(t, http.MethodPost, "/p/desktop/corrallm/chat/completions", `{}`); st != http.StatusForbidden {
		t.Fatalf("offered to another host: %d", st)
	}
	if st, body, _ = w.hz.do(t, http.MethodPost, "/p/office/corrallm/chat/completions", `{}`); st != http.StatusNotFound || !strings.Contains(body, "office") || !strings.Contains(body, "is paired with hz") {
		t.Fatalf("a host not paired: %d %s", st, body)
	}
	// The owner goes away: the call says so, and nothing else answers it.
	w.offer(t, Offer{Kind: KindProvider, Name: "corrallm", Hosts: []string{"hz"}, CapUSD: 5})
	w.desktop.stop()
	testwait.Until(t, "hz sees desktop offline", 10*time.Second, func() bool {
		l := w.hz.m.Link("desktop")
		return l == nil || !l.Up()
	})
	st, body, _ = w.hz.do(t, http.MethodPost, "/p/desktop/corrallm/chat/completions", `{"model":"small"}`)
	if st != http.StatusServiceUnavailable || !strings.Contains(body, "desktop is offline") {
		t.Fatalf("offline: %d %s", st, body)
	}
	var user State
	_, body, _ = w.hz.do(t, http.MethodGet, "/share/state", "")
	_ = json.Unmarshal([]byte(body), &user)
	if len(user.Received) != 1 || user.Received[0].Online {
		t.Fatalf("state while offline: %s", body)
	}
}

func startMCP(t *testing.T, w *world, id string) *mcpmgr.Manager {
	t.Helper()
	rt := w.hz.h.Route()
	mm := mcpmgr.NewManager()
	t.Cleanup(mm.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := mm.StartServer(ctx, mcpmgr.MCPConfig{ID: id, URL: "http://" + rt.Addr + "/m/desktop/" + id,
		Headers: map[string]string{"Authorization": "Bearer " + rt.Token}, Timeout: 15}); err != nil {
		t.Fatalf("start %s: %v", id, err)
	}
	testwait.Until(t, id+"'s tools are found", 20*time.Second, func() bool { return mm.ServerReady(id) || mm.ServerReadyErr(id) != nil })
	if err := mm.ServerReadyErr(id); err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	return mm
}

func TestMCPServersRunOnTheOwner(t *testing.T) {
	w := newWorld(t, 0)
	w.offer(t, Offer{Kind: KindMCP, Name: "github", Hosts: []string{"hz"}})
	w.offer(t, Offer{Kind: KindMCP, Name: "notes", Hosts: []string{"hz"}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, id := range []string{"github", "notes"} {
		mm := startMCP(t, w, id)
		tools := mm.GetTools()
		if len(tools) != 1 || tools[0].Name != "whoami" {
			t.Fatalf("%s tools: %+v", id, tools)
		}
		out, err := mm.CallTool(ctx, id, "whoami", map[string]any{})
		if err != nil || !strings.Contains(out, "token present: true") {
			t.Fatalf("%s call: %q %v", id, out, err)
		}
	}
	w.noSecrets(t)
}

func TestWithdrawEndsTheSession(t *testing.T) {
	w := newWorld(t, 0)
	w.offer(t, Offer{Kind: KindMCP, Name: "notes", Hosts: []string{"hz"}})
	mm := startMCP(t, w, "notes")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := mm.CallTool(ctx, "notes", "whoami", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if st, body, _ := w.desktop.do(t, http.MethodDelete, "/share/offers/mcp/notes", ""); st != http.StatusOK {
		t.Fatalf("withdraw: %d %s", st, body)
	}
	_, err := mm.CallTool(ctx, "notes", "whoami", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "does not share mcp notes with hz") {
		t.Fatalf("after the withdrawal: %v", err)
	}
	w.desktop.h.stdio.mu.Lock()
	n := len(w.desktop.h.stdio.sess)
	w.desktop.h.stdio.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d stdio sessions still run on desktop", n)
	}
}

func TestWithdrawCutsAStreamUnderWay(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	prov := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[]}\n\n")
		w.(http.Flusher).Flush()
		started <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer prov.Close()
	defer close(release)
	desktop := newNode(t, "desktop", func(c *Config) {
		c.Provider = func(string) (Upstream, bool) { return Upstream{URL: prov.URL + "/v1", Key: providerKey}, true }
	})
	hz := newNode(t, "hz", nil)
	pairNodes(t, hz, desktop)
	if _, err := desktop.h.Put(Offer{Kind: KindProvider, Name: "corrallm", Hosts: []string{"hz"}, CapUSD: 5}); err != nil {
		t.Fatal(err)
	}
	rt := hz.h.Route()
	req, _ := http.NewRequest(http.MethodPost, "http://"+rt.Addr+"/p/desktop/corrallm/chat/completions", strings.NewReader(`{"stream":true}`))
	req.Header.Set("Authorization", "Bearer "+rt.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-started
	if err := desktop.h.Withdraw(KindProvider, "corrallm"); err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(resp.Body)
	if err == nil {
		t.Fatal("the stream ended whole after the offer was withdrawn")
	}
}

func TestUseProviderChecksTheOffer(t *testing.T) {
	w := newWorld(t, 0)
	if st, body, _ := w.hz.do(t, http.MethodPut, "/share/providers/desktop/corrallm", ""); st != http.StatusNotFound || !strings.Contains(body, "does not offer") {
		t.Fatalf("use before an offer: %d %s", st, body)
	}
	w.offer(t, Offer{Kind: KindProvider, Name: "corrallm", Hosts: []string{"hz"}, CapUSD: 5})
	if st, body, _ := w.hz.do(t, http.MethodPut, "/share/providers/desktop/corrallm", ""); st != http.StatusOK {
		t.Fatalf("use: %d %s", st, body)
	}
	var user State
	_, body, _ := w.hz.do(t, http.MethodGet, "/share/state", "")
	_ = json.Unmarshal([]byte(body), &user)
	if !user.Received[0].Offers[0].Used {
		t.Fatalf("not marked used: %s", body)
	}
}

func TestListenerRefusesWithoutItsToken(t *testing.T) {
	n := newNode(t, "solo", nil)
	rt := n.h.Route()
	for _, hdr := range [][2]string{{"", ""}, {"Authorization", "Bearer wrong"}} {
		req, _ := http.NewRequest(http.MethodGet, "http://"+rt.Addr+"/share/state", nil)
		if hdr[0] != "" {
			req.Header.Set(hdr[0], hdr[1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%v: %d", hdr, resp.StatusCode)
		}
	}
	if st, _, _ := n.do(t, http.MethodGet, "/share/state", "", "Origin", "http://evil.example"); st != http.StatusForbidden {
		t.Fatalf("a browser page: %d", st)
	}
}

func TestOfferChecksAndLog(t *testing.T) {
	for _, o := range []Offer{
		{Kind: "disk", Name: "x", Hosts: []string{"hz"}},
		{Kind: KindProvider, Name: "corrallm", Hosts: []string{"hz"}},             // no cap
		{Kind: KindProvider, Name: "corrallm", CapUSD: 1},                         // no hosts
		{Kind: KindMCP, Name: "GitHub", Hosts: []string{"hz"}},                    // upper case
		{Kind: KindMCP, Name: "github", Hosts: []string{"hz"}, CapUSD: 1},         // a provider's term
		{Kind: KindProvider, Name: "corrallm", Hosts: []string{"H Z"}, CapUSD: 1}, // not a host
	} {
		if err := o.check(); err == nil {
			t.Errorf("%+v passed", o)
		}
	}
	o := Offer{Kind: KindMCP, Name: "github", Hosts: []string{"mac", "hz", "hz"}}
	if err := o.check(); err != nil || strings.Join(o.Hosts, ",") != "hz,mac" {
		t.Fatalf("%v %v", o.Hosts, err)
	}
	got := FromLog(map[string][]byte{o.Subject("desktop"): o.Value(), "lock.idle": []byte("15m")})
	if len(got["desktop"]) != 1 || got["desktop"][0].Name != "github" {
		t.Fatalf("from the log: %+v", got)
	}
}

// fakeLog is the system's folded offers as a gateway's log would have
// them: in a system, the offers by subject.
type fakeLog struct {
	mu     sync.Mutex
	offers map[string][]byte
}

func (f *fakeLog) read() (map[string][]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.offers), true, nil
}

func (f *fakeLog) set(subject string, value []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if value == nil {
		delete(f.offers, subject)
	} else {
		f.offers[subject] = value
	}
}

// TestOffersComeFromTheSystemLog: on a host in a system an offer is not
// made or withdrawn locally (409); the check drafts it (subject, value);
// once the log has it (approved, folded) and dund is told, hz can use it;
// once the log has its withdrawal, the session on it ends.
func TestOffersComeFromTheSystemLog(t *testing.T) {
	lg := &fakeLog{offers: map[string][]byte{}}
	w := newWorldWith(t, 0, func(c *Config) { c.System = lg.read })
	body := `{"kind":"mcp","name":"notes","hosts":["hz"]}`
	if st, b, _ := w.desktop.do(t, http.MethodPut, "/share/offers", body); st != http.StatusConflict || !strings.Contains(b, "in a system") {
		t.Fatalf("a local offer in a system: %d %s", st, b)
	}
	if st, b, _ := w.desktop.do(t, http.MethodDelete, "/share/offers/mcp/notes", ""); st != http.StatusConflict {
		t.Fatalf("a local withdrawal in a system: %d %s", st, b)
	}
	if st, b, _ := w.desktop.do(t, http.MethodPost, "/share/offers/check", `{"kind":"mcp","name":"nothing","hosts":["hz"]}`); st != http.StatusBadRequest || !strings.Contains(b, "no MCP server") {
		t.Fatalf("checking what is not here: %d %s", st, b)
	}
	st, b, _ := w.desktop.do(t, http.MethodPost, "/share/offers/check", body)
	var d Drafted
	if st != http.StatusOK || json.Unmarshal([]byte(b), &d) != nil || d.Subject != "mcp:desktop:notes" || d.Offer.At.IsZero() {
		t.Fatalf("check: %d %s", st, b)
	}
	var state State
	_, b, _ = w.desktop.do(t, http.MethodGet, "/share/state", "")
	if json.Unmarshal([]byte(b), &state) != nil || !state.System || len(state.Offers) != 0 {
		t.Fatalf("drafted, not approved: %s", b)
	}

	lg.set(d.Subject, d.Value) // approved and folded
	if st, b, _ := w.desktop.do(t, http.MethodPost, "/share/system", ""); st != http.StatusOK {
		t.Fatalf("system: %d %s", st, b)
	}
	_, b, _ = w.desktop.do(t, http.MethodGet, "/share/state", "")
	if json.Unmarshal([]byte(b), &state) != nil || len(state.Offers) != 1 || state.Offers[0].Approval != ApprovalSystem || state.Offers[0].Subject != d.Subject {
		t.Fatalf("approved: %s", b)
	}
	mm := startMCP(t, w, "notes")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := mm.CallTool(ctx, "notes", "whoami", map[string]any{}); err != nil {
		t.Fatal(err)
	}

	lg.set(d.Subject, nil) // the withdrawal approved and folded
	if err := w.desktop.h.SyncSystem(); err != nil {
		t.Fatal(err)
	}
	if _, err := mm.CallTool(ctx, "notes", "whoami", map[string]any{}); err == nil || !strings.Contains(err.Error(), "does not share mcp notes with hz") {
		t.Fatalf("after the withdrawal: %v", err)
	}
	w.desktop.h.stdio.mu.Lock()
	n := len(w.desktop.h.stdio.sess)
	w.desktop.h.stdio.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d stdio sessions still run on desktop", n)
	}
}

// TestNoSystemKeepsLocalOffers: a host in no system (an old single-host
// setup) records its offers itself, as before.
func TestNoSystemKeepsLocalOffers(t *testing.T) {
	w := newWorldWith(t, 0, func(c *Config) {
		c.System = func() (map[string][]byte, bool, error) { return nil, false, nil }
	})
	w.offer(t, Offer{Kind: KindMCP, Name: "github", Hosts: []string{"hz"}})
	var state State
	_, b, _ := w.desktop.do(t, http.MethodGet, "/share/state", "")
	if json.Unmarshal([]byte(b), &state) != nil || state.System || len(state.Offers) != 1 || state.Offers[0].Approval != ApprovalLocal {
		t.Fatalf("local: %s", b)
	}
}
