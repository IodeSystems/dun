package harness

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/agentkit/llm"
)

// probes.go: what Start asks the provider before the session is ready, asked
// at once and early (Carl 2026-12-11: "it takes quite a while for me" to
// start). Measured against a fake gateway that adds 50 ms a request, an
// engine was ready after 0.83 s, nearly all of it 15 requests made one after
// another: the window (agentkit's four /props candidates, then /v1/models),
// the replay decision's own three /props reads (the same URLs again), and
// the tokenizer's four probes, made on the setup path under turnMu.
//
// Now:
//   - one /props walk a process (endpointProps): the window and the replay
//     decision are both read off it, its candidates asked in parallel and
//     decided in their order, so the first in order that answers still wins;
//   - the window, the replay decision and the tokenizer's discovery start
//     together, before the servers' grace; Start waits for none of them
//     (2026-12-27): the first prompt build waits for the window and the
//     replay decision (adoptProbes, awaitProbes);
//   - the model list (the window's fallback) is asked beside /props and used
//     only when /props states no window (shaping.go askWindow);
//   - the exact count of the system prompt runs off the setup path (tools.go).
//
// Nothing is decided differently: each source keeps its order and its
// timeout. docs/notes/startup-probes.md has what is shared and why that is
// safe, and why nothing is kept on disk.

// propsCandidate is one place a /props may be: agentkit's propsCandidates, in
// its order. window: agentkit's EndpointProps asks it (all four do); template:
// the replay decision asks it (propsURLs: all but /v1/props?model=).
type propsCandidate struct {
	url      string
	template bool
}

// propsCandidates are agentkit's four, in its order, each marked with whether
// propsURLs has it.
func propsCandidates(e Endpoint) []propsCandidate {
	base := strings.TrimRight(e.URL, "/")
	root := strings.TrimSuffix(base, "/v1")
	v1 := base
	if !strings.HasSuffix(v1, "/v1") {
		v1 += "/v1"
	}
	q := url.Values{"model": []string{e.Model}}.Encode()
	return []propsCandidate{
		{root + "/props?" + q, true},
		{v1 + "/props?" + q, false},
		{root + "/upstream/" + e.Model + "/props", true},
		{root + "/props", true},
	}
}

// propsOutcome is one candidate's answer as read.
type propsOutcome struct {
	status  int
	body    []byte // up to agentkit's 8 MB
	err     error  // the request or the body's read failed
	elapsed time.Duration
}

// propsResult is what one walk decided, by each reader's own rule.
type propsResult struct {
	// The window, by agentkit's EndpointProps rule: the first candidate whose
	// body states a window, a template or caps is the read; window is its
	// n_ctx (0: that read states none). read false: no candidate did.
	read   bool
	window int
	// definitive: the answer may be kept for the process, as agentkit keeps
	// it: a read, or every candidate definitively absent (not a transport
	// fault, a 401 or a 5xx).
	definitive bool

	// The template, by propsTemplate's rule: the first of propsURLs whose
	// body is a JSON object holding chat_template, read within propsTimeout.
	tmpl, from string
	preserve   *bool
	found      bool
}

// walkProps asks every candidate at once and decides in their order: a
// candidate's answer counts only once each one before it has said no, so the
// answer is the sequential walk's. The candidates after the decision are
// cancelled. Each request has the window's bound (contextWindowTimeout), and
// a template read slower than propsTimeout counts as none, as when it was
// read alone under that bound.
func walkProps(ctx context.Context, e Endpoint) propsResult {
	cands := propsCandidates(e)
	cctx, cancel := context.WithCancel(ctx)
	defer cancel()
	outs := make([]chan propsOutcome, len(cands))
	for i, c := range cands {
		ch := make(chan propsOutcome, 1)
		outs[i] = ch
		go func() { ch <- fetchProps(cctx, e, c.url) }()
	}
	var r propsResult
	faulted := false
	for i, c := range cands {
		if r.read && r.found {
			break
		}
		if r.take(c, <-outs[i]) {
			faulted = true
		}
	}
	r.definitive = r.read || !faulted
	return r
}

// take is the next candidate's answer, o, for each reader still without
// one; it reports a fault, an answer that says nothing about the route.
func (r *propsResult) take(c propsCandidate, o propsOutcome) (fault bool) {
	if !r.read {
		switch n, verdict := windowRule(o); verdict {
		case propsRead:
			r.read, r.window = true, n
		case propsFault:
			fault = true
		}
	}
	if !r.found && c.template && o.elapsed <= propsTimeout {
		if t, pr, ok := templateRule(o); ok {
			r.tmpl, r.from, r.preserve, r.found = t, c.url, pr, true
		}
	}
	return fault
}

// fetchProps reads one candidate.
func fetchProps(ctx context.Context, e Endpoint, u string) propsOutcome {
	cctx, cancel := context.WithTimeout(ctx, contextWindowTimeout)
	defer cancel()
	start := time.Now()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, u, nil)
	if err != nil {
		return propsOutcome{err: err}
	}
	if e.Key != "" {
		req.Header.Set("Authorization", "Bearer "+e.Key)
	}
	resp, err := windowHTTP.Do(req)
	if err != nil {
		return propsOutcome{err: err, elapsed: time.Since(start)}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return propsOutcome{status: resp.StatusCode, body: b, err: err, elapsed: time.Since(start)}
}

type propsVerdict int

const (
	propsAbsent propsVerdict = iota // this route definitively serves no props
	propsFault                      // says nothing about the route
	propsRead
)

// windowRule is agentkit's getProps on one answer (llm/props.go, v0.49.0):
// TestWindowRule_AgreesWithAgentkit holds the two together.
func windowRule(o propsOutcome) (int, propsVerdict) {
	if o.err != nil {
		return 0, propsFault
	}
	if o.status != http.StatusOK {
		switch o.status {
		case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
			return 0, propsAbsent
		}
		return 0, propsFault
	}
	var out struct {
		NCtx     int `json:"n_ctx"`
		Defaults struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
		ChatTemplate     string         `json:"chat_template"`
		ChatTemplateCaps map[string]any `json:"chat_template_caps"`
	}
	if json.Unmarshal(o.body, &out) != nil {
		return 0, propsAbsent
	}
	n := out.NCtx
	if n <= 0 {
		n = out.Defaults.NCtx
	}
	if n <= 0 && out.ChatTemplate == "" && len(out.ChatTemplateCaps) == 0 {
		return 0, propsAbsent
	}
	return n, propsRead
}

// templateRule is readProps on one answer: its 4 MB read, then parseProps.
func templateRule(o propsOutcome) (string, *bool, bool) {
	if o.err != nil || o.status != http.StatusOK {
		return "", nil, false
	}
	b := o.body
	if len(b) > 4<<20 {
		b = b[:4<<20]
	}
	return parseProps(b)
}

// endpointProps is walkProps once a process for e (its URL, model and key),
// with callers that arrive while it runs served by that walk. A definitive
// answer is kept, as agentkit keeps its read (dun never re-reads the model
// list that would invalidate agentkit's); a fault is not, and the next caller
// walks again.
func endpointProps(ctx context.Context, e Endpoint) propsResult {
	key := e.windowKey() + "\x00" + e.Key
	propsMu.Lock()
	if r, ok := propsKept[key]; ok {
		propsMu.Unlock()
		return r
	}
	if f, ok := propsFlights[key]; ok {
		propsMu.Unlock()
		select {
		case <-f.done:
			return f.r
		case <-ctx.Done():
			return propsResult{}
		}
	}
	f := &propsFlight{done: make(chan struct{})}
	propsFlights[key] = f
	propsMu.Unlock()
	f.r = walkProps(ctx, e)
	propsMu.Lock()
	delete(propsFlights, key)
	if f.r.definitive {
		propsKept[key] = f.r
	}
	propsMu.Unlock()
	close(f.done)
	return f.r
}

type propsFlight struct {
	done chan struct{}
	r    propsResult
}

var (
	propsMu      sync.Mutex
	propsFlights = map[string]*propsFlight{}
	propsKept    = map[string]propsResult{}
)

// readsProps reports whether runner's window is read off endpointProps:
// agentkit's client, whose ContextWindow is that walk done one candidate at a
// time. Any other runner (a wrapper, a test's fake) is asked its
// ContextWindow.
func readsProps(runner any, e Endpoint) bool {
	_, ok := runner.(*llm.Client)
	return ok && e.URL != "" && e.Model != ""
}

// tokenizerProber is agentkit's tokenizer discovery (*llm.Client): it walks
// the tokenize candidates once a process and keeps what it found.
type tokenizerProber interface {
	HasTokenizer(ctx context.Context) bool
}

// startProbes starts the window ask, the replay decision and the tokenizer's
// discovery; adoptProbes takes the first two as they answer.
func (h *Harness) startProbes(ctx context.Context) *startupProbes {
	p := &startupProbes{win: make(chan windowAnswer, 1), rep: make(chan replayChoice, 1), done: make(chan struct{})}
	runner, e := h.cfg.Client, h.cfg.Endpoint
	// Spans, not phases: the start does not wait for them (adoptProbes).
	winSpan := h.cfg.StartClock.Span("model's context window")
	repSpan := h.cfg.StartClock.Span("reasoning replay")
	go func() {
		n, src := h.askWindow(ctx, runner)
		winSpan()
		p.win <- windowAnswer{n, src}
	}()
	go func() {
		c := resolveReplay(ctx, e, runner)
		repSpan()
		p.rep <- c
	}()
	// The exact count of the system prompt (measureSystem) waits on this
	// rather than walking the candidates a second time.
	if t, ok := runner.(tokenizerProber); ok {
		done := make(chan struct{})
		h.tokenizerProbed = done
		go func() {
			defer close(done)
			// measureSystem's bound, and like it detached from the start's
			// ctx: agentkit keeps only a definitive answer, so a cut probe
			// costs a second walk, not the tokenizer.
			cctx, cancel := context.WithTimeout(context.Background(), measureSystemTimeout)
			defer cancel()
			t.HasTokenizer(cctx)
		}()
	}
	return p
}

type windowAnswer struct {
	n   int
	src string
}

// startupProbes are the answers in flight.
type startupProbes struct {
	win chan windowAnswer
	rep chan replayChoice
	// done is closed once adoptProbes has adopted both.
	done chan struct{}
}

// adoptProbes takes the window and the replay decision as they answer,
// off Start's path: the window is in force (and /context says it) from
// then on, the replay decision is on the Shaper (under foldMu, as a build
// and a fold read it), and the engine is told (Config.OnWindow). It writes
// no file. A window that lands after Close has begun is not adopted or
// logged, and the engine is told only while Close has not begun. Close does
// not wait for the asks: a cancelled /props walk would fix a wrong replay
// decision for the process (resolveReplay keeps its first).
func (h *Harness) adoptProbes(p *startupProbes) {
	w := <-p.win
	if h.isClosing() {
		<-p.rep
		close(p.done)
		return
	}
	h.window.Store(int64(h.adoptWindow(w.n, w.src)))
	if h.windowTokens() == 0 {
		h.windowRunner = h.cfg.Client
	}
	rep := <-p.rep
	h.foldMu.Lock()
	h.shaper.Policy.ReplayReasoning = rep.mode
	h.foldMu.Unlock()
	close(p.done)
	if h.windowTokens() > 0 && h.cfg.OnWindow != nil && !h.isClosing() {
		h.cfg.OnWindow()
	}
}

// isClosing reports whether Close has begun.
func (h *Harness) isClosing() bool {
	select {
	case <-h.closing():
		return true
	default:
		return false
	}
}

// awaitProbes waits for adoptProbes, or for ctx; it reports whether the
// answers are in. A reader of what adoptProbes writes outside foldMu (the
// window's source and runner) calls it first.
func (h *Harness) awaitProbes(ctx context.Context) bool {
	if h.probes == nil {
		return true
	}
	select {
	case <-h.probes.done:
		return true
	case <-ctx.Done():
		return false
	}
}

// probesIn reports whether adoptProbes is done, without waiting.
func (h *Harness) probesIn() bool {
	if h.probes == nil {
		return true
	}
	select {
	case <-h.probes.done:
		return true
	default:
		return false
	}
}
