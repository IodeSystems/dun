package harness

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/llm"
	"github.com/iodesystems/dun/internal/testwait"
)

// propsFake answers each /props candidate (keyed path?query) with a status
// and body, 404 for anything else, and counts what was asked.
type propsFake struct {
	mu    sync.Mutex
	seen  map[string]int
	reply map[string]fakeReply
	srv   *httptest.Server
	// gate, when set for a key, holds that answer until it is closed.
	gate map[string]chan struct{}
	// served is told each key once it has been answered.
	served chan string
}

type fakeReply struct {
	status int
	body   string
}

func newPropsFake(t *testing.T, reply map[string]fakeReply) *propsFake {
	t.Helper()
	f := &propsFake{seen: map[string]int{}, reply: reply, gate: map[string]chan struct{}{}, served: make(chan string, 64)}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Path
		if r.URL.RawQuery != "" {
			key += "?" + r.URL.RawQuery
		}
		f.mu.Lock()
		f.seen[key]++
		g := f.gate[key]
		rep, ok := f.reply[key]
		f.mu.Unlock()
		if g != nil {
			select {
			case <-g:
			case <-r.Context().Done():
				return
			}
		}
		if !ok {
			http.NotFound(w, r)
		} else {
			w.WriteHeader(rep.status)
			io.WriteString(w, rep.body)
		}
		f.served <- key
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *propsFake) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.seen[key]
}

func (f *propsFake) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.seen {
		n += c
	}
	return n
}

const (
	propsA = "/props?model=m"
	propsB = "/v1/props?model=m"
	propsC = "/upstream/m/props"
	propsD = "/props"
)

var htmlPage = fakeReply{200, "<!doctype html><html>corrallm</html>"}

func ok(body string) fakeReply { return fakeReply{200, body} }

// The walk's answer is the sequential walk's: agentkit's rule for the window
// (first body stating a window, template or caps, /v1/props?model= second),
// the replay's for the template (first body holding chat_template, never
// /v1/props?model=), each from its own first in order.
func TestWalkProps_DecidesAsTheSequentialWalks(t *testing.T) {
	parallel(t)
	for name, tc := range map[string]struct {
		reply      map[string]fakeReply
		read       bool
		window     int
		found      bool
		from       string
		definitive bool
	}{
		"gateway, nothing":  {map[string]fakeReply{}, false, 0, false, "", true},
		"html catch-all":    {map[string]fakeReply{propsA: htmlPage, propsB: htmlPage, propsC: htmlPage, propsD: htmlPage}, false, 0, false, "", true},
		"llama.cpp direct":  {map[string]fakeReply{propsA: ok(propsJSON("t")), propsD: ok(propsJSON("t"))}, true, 131072, true, propsA, true},
		"corrallm upstream": {map[string]fakeReply{propsA: ok(`{}`), propsC: ok(propsJSON("t"))}, true, 131072, true, propsC, true},
		// The window from /v1/props?model= (agentkit's second); the replay
		// never asks it and takes the bare /props.
		"v1 mount": {map[string]fakeReply{propsB: ok(`{"n_ctx":4096}`), propsD: ok(`{"chat_template":"x","n_ctx":8192}`)}, true, 4096, true, propsD, true},
		// A body with chat_template "" is the replay's answer, not agentkit's.
		"empty template first": {map[string]fakeReply{propsA: ok(`{"chat_template":""}`), propsC: ok(`{"chat_template":"y","n_ctx":2048}`)}, true, 2048, true, propsA, true},
		// A 500 says nothing about the route: not kept.
		"fault":          {map[string]fakeReply{propsA: {500, "boom"}}, false, 0, false, "", false},
		"fault then one": {map[string]fakeReply{propsA: {500, "boom"}, propsD: ok(propsJSON("t"))}, true, 131072, true, propsD, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPropsFake(t, tc.reply)
			r := walkProps(context.Background(), Endpoint{URL: f.srv.URL + "/v1", Model: "m", Key: "k"})
			want := ""
			if tc.from != "" {
				want = f.srv.URL + tc.from
			}
			if r.read != tc.read || r.window != tc.window || r.found != tc.found || r.from != want || r.definitive != tc.definitive {
				t.Errorf("got read=%v window=%d found=%v from=%q definitive=%v; want %v %d %v %q %v",
					r.read, r.window, r.found, r.from, r.definitive, tc.read, tc.window, tc.found, want, tc.definitive)
			}
		})
	}
}

// The candidates are asked at once, not one after another: each answer is
// held until all four have been asked.
func TestWalkProps_AsksTheCandidatesAtOnce(t *testing.T) {
	parallel(t)
	f := newPropsFake(t, map[string]fakeReply{propsD: ok(propsJSON("t"))})
	all := make(chan struct{})
	for _, k := range []string{propsA, propsB, propsC, propsD} {
		f.gate[k] = all
	}
	done := make(chan propsResult, 1)
	go func() { done <- walkProps(context.Background(), Endpoint{URL: f.srv.URL, Model: "m"}) }()
	testwait.Until(t, "all four candidates asked", 0, func() bool { return f.total() == 4 })
	close(all)
	if r := testwait.Recv(t, "the walk", 0, done); r.window != 131072 || r.from != f.srv.URL+propsD {
		t.Errorf("window %d from %q", r.window, r.from)
	}
}

// A later candidate answering first does not win: the walk waits for the
// ones before it.
func TestWalkProps_FirstInOrderWins(t *testing.T) {
	parallel(t)
	f := newPropsFake(t, map[string]fakeReply{
		propsA: ok(`{"chat_template":"first","n_ctx":1000}`),
		propsD: ok(`{"chat_template":"last","n_ctx":2000}`),
	})
	holdA := make(chan struct{})
	f.gate[propsA] = holdA
	done := make(chan propsResult, 1)
	go func() { done <- walkProps(context.Background(), Endpoint{URL: f.srv.URL, Model: "m"}) }()
	for testwait.Recv(t, "the bare /props answered", 0, f.served) != propsD {
	}
	close(holdA)
	if r := testwait.Recv(t, "the walk", 0, done); r.window != 1000 || r.tmpl != "first" {
		t.Errorf("window %d template %q: a later candidate won", r.window, r.tmpl)
	}
}

// The window and the replay decision read one walk: each /props candidate is
// asked once a process, by callers at once and after, and a child on the same
// endpoint asks nothing.
func TestEndpointProps_OneWalkAProcess(t *testing.T) {
	parallel(t)
	f := newPropsFake(t, map[string]fakeReply{propsC: ok(`{"chat_template":"{{ m.reasoning_content }}","n_ctx":65536}`)})
	hold := make(chan struct{})
	f.gate[propsA] = hold
	e := Endpoint{URL: f.srv.URL + "/v1", Model: "m", Key: "k1"}
	c := llm.NewClient(e.URL, e.Key, e.Model)
	h := &Harness{cfg: Config{Endpoint: e, Client: c}}

	win := make(chan int, 1)
	tmpl := make(chan string, 1)
	go func() { n, _ := h.askWindow(context.Background(), c); win <- n }()
	go func() { t, _, _, _ := templateFor(context.Background(), e); tmpl <- t }()
	testwait.Until(t, "both callers waiting on one walk", 0, func() bool { return f.count(propsA) == 1 })
	close(hold)
	if n := testwait.Recv(t, "the window", 0, win); n != 65536 {
		t.Errorf("window %d", n)
	}
	if got := testwait.Recv(t, "the template", 0, tmpl); !templateRendersReasoning(got) {
		t.Errorf("template %q", got)
	}
	// A child's start, later: kept, nothing asked.
	if n, src := h.askWindow(context.Background(), c); n != 65536 || src != "the server's /props" {
		t.Errorf("again: %d %q", n, src)
	}
	for _, k := range []string{propsA, propsB, propsC, propsD} {
		if n := f.count(k); n > 1 {
			t.Errorf("%s asked %d times", k, n)
		}
	}
	// Another key is another endpoint's answer.
	other := e
	other.Key = "k2"
	endpointProps(context.Background(), other)
	if n := f.count(propsC); n != 2 {
		t.Errorf("another key: /upstream asked %d times in all, want 2", n)
	}
}

// A fault is not kept: the next ask walks again, as agentkit's read does.
func TestEndpointProps_FaultIsNotKept(t *testing.T) {
	parallel(t)
	f := newPropsFake(t, map[string]fakeReply{propsA: {503, "warming"}})
	e := Endpoint{URL: f.srv.URL, Model: "m"}
	if r := endpointProps(context.Background(), e); r.read || r.definitive {
		t.Fatalf("a 503 read as an answer: %+v", r)
	}
	f.mu.Lock()
	f.reply[propsA] = ok(propsJSON("t"))
	f.mu.Unlock()
	if r := endpointProps(context.Background(), e); r.window != 131072 {
		t.Errorf("after the fault: window %d", r.window)
	}
	if n := f.count(propsA); n != 2 {
		t.Errorf("/props?model= asked %d times, want 2", n)
	}
}

// windowRule is agentkit's EndpointProps rule, kept beside it: the same
// answers at the four candidates give the same window from both.
func TestWindowRule_AgreesWithAgentkit(t *testing.T) {
	parallel(t)
	for name, reply := range map[string]map[string]fakeReply{
		"none":           {},
		"html":           {propsA: htmlPage, propsD: htmlPage},
		"n_ctx":          {propsA: ok(`{"n_ctx":4096}`)},
		"defaults":       {propsB: ok(`{"default_generation_settings":{"n_ctx":8192}}`)},
		"template only":  {propsC: ok(`{"chat_template":"x"}`)},
		"caps only":      {propsA: ok(`{}`), propsD: ok(`{"chat_template_caps":{"supports_preserve_reasoning":true}}`)},
		"empty then one": {propsA: ok(`{"chat_template":""}`), propsC: ok(`{"n_ctx":2048}`)},
		"405 then one":   {propsA: {405, ""}, propsB: {501, ""}, propsD: ok(`{"n_ctx":512}`)},
		"401":            {propsA: {401, "no"}},
		"fault then one": {propsA: {500, "x"}, propsC: ok(`{"n_ctx":777}`)},
		"bad json":       {propsA: ok(`{"n_ctx":"big"}`), propsD: ok(`{"n_ctx":64}`)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPropsFake(t, reply)
			e := Endpoint{URL: f.srv.URL + "/v1", Model: "m", Key: "k"}
			// Both probes get a fresh bounded context, not one shared
			// context: a shared deadline would be spent by the first
			// probe and starve the second. The bound is the same per
			// candidate. walkProps asks all four candidates at once,
			// each under contextWindowTimeout, so a fresh context of
			// that duration bounds the whole parallel walk.
			// EndpointProps asks the candidates one at a time and
			// adds no bound of its own except a 15m first-byte
			// watchdog, so a 10s total would starve later candidates
			// after earlier ones consumed it. Give it a fresh
			// context of one contextWindowTimeout per candidate and
			// set its per-request first-byte and stall bounds to
			// contextWindowTimeout, so each candidate gets the same
			// allowance as dun's per-request bound. Neither probe
			// retries, and the comparison below stays strict.
			dunCtx, dunCancel := context.WithTimeout(context.Background(), contextWindowTimeout) // testlint:timer the product bound both probes are compared under
			r := walkProps(dunCtx, e)
			dunCancel()
			ak := llm.NewClient(e.URL, e.Key, e.Model)
			ak.FirstByteTimeout = contextWindowTimeout
			ak.StallTimeout = contextWindowTimeout
			akCtx, akCancel := context.WithTimeout(context.Background(), 4*contextWindowTimeout) // testlint:timer the product bound both probes are compared under
			p, okAK := ak.EndpointProps(akCtx)
			akCancel()
			if r.read != okAK || r.window != p.ContextWindow {
				t.Errorf("dun: read=%v window=%d; agentkit: ok=%v window=%d", r.read, r.window, okAK, p.ContextWindow)
			}
		})
	}
}

// A template read slower than propsTimeout is none, as when it was read
// alone under that bound; the window, under its own longer bound, keeps it,
// and the template comes from the next candidate.
func TestTake_SlowTemplateIsNone(t *testing.T) {
	parallel(t)
	var r propsResult
	slow := propsOutcome{status: 200, body: []byte(`{"chat_template":"slow","n_ctx":100}`), elapsed: propsTimeout + time.Millisecond}
	r.take(propsCandidate{"a", true}, slow)
	r.take(propsCandidate{"d", true}, propsOutcome{status: 200, body: []byte(`{"chat_template":"quick"}`)})
	if !r.read || r.window != 100 || r.tmpl != "quick" || r.from != "d" {
		t.Errorf("%+v", r)
	}
}
