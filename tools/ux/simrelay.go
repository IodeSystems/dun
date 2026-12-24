package main

// The sim's way to a real model (bin/ux-desk sim): the container stays
// --network none. Inside, `ux forward` listens on 127.0.0.1:<port> and
// forwards each connection to a unix socket mounted from the host; on the
// host, this relay serves that socket and forwards each request to the
// model gateway (UX_MODEL_URL):
//
//	ux sim relay -listen unix:DIR/model.sock -upstream URL -model M -spend F [-log F]
//
//   - The key is the host's (the env var -key-env names, UX_MODEL_KEY):
//     the container is given none, its Authorization is dropped, and the
//     relay sets the key's. It is never logged or written.
//   - One model: a request naming another model (a side call's "fast"
//     model, a listed paid one) is sent as -model instead, and counted
//     (-allow lets others through).
//   - Spend: each response's usage (OpenAI's prompt/completion tokens, or
//     Anthropic's input/output; streamed ones are read as they pass, and a
//     streamed request is asked for its usage) is added up per caller (the
//     X-Ux-Sim-Who header: owner, judge; none is the agent under test) in
//     the -spend file, rewritten after each request. With no usage the
//     tokens are estimated (bytes / 4) and the call marked estimated.
//   - The cap: past -max-cents (at -price-in/-price-out cents a million
//     tokens) or -max-tokens, the agent's and the owner's requests are
//     answered 402 with "ux sim: this run's spend cap was hit"; the
//     judge's still pass, so the run is reported. The spend file says it
//     was hit, when, and why.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type simRelayConfig struct {
	Upstream  *url.URL
	Model     string
	Allow     map[string]bool
	Key       string
	MaxCents  float64
	MaxTokens int
	PriceIn   float64 // cents per million input tokens
	PriceOut  float64 // cents per million output tokens
	SpendFile string
	Log       io.Writer
}

type simWho struct {
	Calls     int     `json:"calls"`
	In        int     `json:"in"`
	Out       int     `json:"out"`
	Estimated int     `json:"estimated_calls"`
	Cents     float64 `json:"cents"`
	Refused   int     `json:"refused"`
	Failed    int     `json:"failed"`
}

type simSpend struct {
	Model     string             `json:"model"`
	MaxCents  float64            `json:"max_cents"`
	MaxTokens int                `json:"max_tokens"`
	PriceIn   float64            `json:"cents_per_mtok_in"`
	PriceOut  float64            `json:"cents_per_mtok_out"`
	By        map[string]*simWho `json:"by"`
	Total     simWho             `json:"total"`
	Rewritten int                `json:"model_rewritten"`
	Hit       bool               `json:"cap_hit"`
	HitAt     string             `json:"cap_hit_at,omitempty"`
	HitWhy    string             `json:"cap_hit_why,omitempty"`
}

type simRelay struct {
	cfg    simRelayConfig
	client *http.Client
	mu     sync.Mutex
	spend  simSpend
}

func newSimRelay(cfg simRelayConfig) *simRelay {
	if cfg.Log == nil {
		cfg.Log = io.Discard
	}
	return &simRelay{cfg: cfg, client: &http.Client{}, spend: simSpend{
		Model: cfg.Model, MaxCents: cfg.MaxCents, MaxTokens: cfg.MaxTokens,
		PriceIn: cfg.PriceIn, PriceOut: cfg.PriceOut, By: map[string]*simWho{},
	}}
}

// Spend is a copy of the run's spend so far.
func (s *simRelay) Spend() simSpend {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.spend
	c.By = map[string]*simWho{}
	for k, v := range s.spend.By {
		w := *v
		c.By[k] = &w
	}
	return c
}

func (s *simRelay) who(r *http.Request) string {
	switch w := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Ux-Sim-Who"))); w {
	case "owner", "judge", "preflight":
		return w
	}
	return "agent"
}

func (s *simRelay) entry(who string) *simWho {
	w := s.spend.By[who]
	if w == nil {
		w = &simWho{}
		s.spend.By[who] = w
	}
	return w
}

const simCapMessage = "ux sim: this run's spend cap was hit"

func (s *simRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	who := s.who(r)
	t0 := time.Now()
	s.mu.Lock()
	hit := s.spend.Hit
	if hit && who != "judge" && who != "preflight" {
		s.entry(who).Refused++
		s.spend.Total.Refused++
		why := s.spend.HitWhy
		s.mu.Unlock()
		s.save()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusPaymentRequired)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"message": simCapMessage + " (" + why + "); nothing more is sent to the model", "type": "ux_sim_cap", "code": "ux_sim_cap"}})
		s.logf(who, "", "", 402, 0, 0, false, t0)
		return
	}
	s.mu.Unlock()

	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		http.Error(w, "ux sim relay: "+err.Error(), http.StatusBadRequest)
		return
	}
	body, asked, rewrote := s.rewrite(body)
	if rewrote {
		s.mu.Lock()
		s.spend.Rewritten++
		s.mu.Unlock()
	}
	target := *s.cfg.Upstream
	target.Path = r.URL.Path
	target.RawPath = ""
	target.RawQuery = r.URL.RawQuery
	up, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, "ux sim relay: "+err.Error(), http.StatusBadGateway)
		return
	}
	for k, vs := range r.Header {
		switch http.CanonicalHeaderKey(k) {
		case "Authorization", "Cookie", "X-Ux-Sim-Who", "Host", "Content-Length", "Accept-Encoding", "Connection":
			continue
		}
		for _, v := range vs {
			up.Header.Add(k, v)
		}
	}
	if s.cfg.Key != "" {
		up.Header.Set("Authorization", "Bearer "+s.cfg.Key)
	}
	resp, err := s.client.Do(up)
	if err != nil {
		s.mu.Lock()
		s.entry(who).Failed++
		s.spend.Total.Failed++
		s.mu.Unlock()
		s.save()
		http.Error(w, "ux sim relay: the model gateway: "+err.Error(), http.StatusBadGateway)
		s.logf(who, asked, "", 502, 0, 0, false, t0)
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		if http.CanonicalHeaderKey(k) == "Content-Length" {
			continue
		}
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	fl, _ := w.(http.Flusher)
	meter := &usageMeter{}
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			meter.feed(line)
			if _, werr := w.Write(line); werr != nil {
				break
			}
			if fl != nil && (bytes.Equal(bytes.TrimSpace(line), nil) || bytes.HasPrefix(line, []byte("data:"))) {
				fl.Flush()
			}
		}
		if err != nil {
			break
		}
	}
	in, out, ok := meter.result()
	if !ok {
		in, out = len(body)/4, meter.bytes/4
	}
	if resp.StatusCode >= 400 {
		in, out, ok = 0, 0, true // refused upstream: no tokens spent
	}
	if r.Method != http.MethodPost {
		// A listing (GET /v1/models) or a probe: no model call, no tokens.
		s.logf(who, asked, "", resp.StatusCode, 0, 0, false, t0)
		return
	}
	s.add(who, in, out, !ok, resp.StatusCode >= 400)
	s.logf(who, asked, s.cfg.Model, resp.StatusCode, in, out, !ok, t0)
}

// rewrite sends a request for another model as the run's model, and asks a
// streamed one for its usage. It returns the body, the model asked for, and
// whether the model was changed.
func (s *simRelay) rewrite(body []byte) ([]byte, string, bool) {
	var m map[string]any
	if len(body) == 0 || json.Unmarshal(body, &m) != nil {
		return body, "", false
	}
	asked, _ := m["model"].(string)
	changed, rewrote := false, false
	if _, has := m["model"]; has && s.cfg.Model != "" && asked != s.cfg.Model && !s.cfg.Allow[asked] {
		m["model"] = s.cfg.Model
		changed, rewrote = true, true
	}
	if st, _ := m["stream"].(bool); st {
		if _, has := m["stream_options"]; !has {
			m["stream_options"] = map[string]any{"include_usage": true}
			changed = true
		}
	}
	if !changed {
		return body, asked, false
	}
	b, err := json.Marshal(m)
	if err != nil {
		return body, asked, false
	}
	return b, asked, rewrote
}

func (s *simRelay) add(who string, in, out int, estimated, failed bool) {
	s.mu.Lock()
	e := s.entry(who)
	cents := float64(in)*s.cfg.PriceIn/1e6 + float64(out)*s.cfg.PriceOut/1e6
	for _, x := range []*simWho{e, &s.spend.Total} {
		x.Calls++
		x.In += in
		x.Out += out
		x.Cents += cents
		if estimated {
			x.Estimated++
		}
		if failed {
			x.Failed++
		}
	}
	if !s.spend.Hit {
		t := s.spend.Total
		switch {
		case s.cfg.MaxCents > 0 && t.Cents >= s.cfg.MaxCents:
			s.spend.Hit, s.spend.HitWhy = true, fmt.Sprintf("%.1f cents of %.1f", t.Cents, s.cfg.MaxCents)
		case s.cfg.MaxTokens > 0 && t.In+t.Out >= s.cfg.MaxTokens:
			s.spend.Hit, s.spend.HitWhy = true, fmt.Sprintf("%d tokens of %d", t.In+t.Out, s.cfg.MaxTokens)
		}
		if s.spend.Hit {
			s.spend.HitAt = time.Now().UTC().Format(time.RFC3339)
		}
	}
	s.mu.Unlock()
	s.save()
}

func (s *simRelay) save() {
	if s.cfg.SpendFile == "" {
		return
	}
	sp := s.Spend()
	b, _ := json.MarshalIndent(sp, "", "  ")
	tmp := s.cfg.SpendFile + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o644) == nil {
		_ = os.Rename(tmp, s.cfg.SpendFile)
	}
}

func (s *simRelay) logf(who, asked, sent string, status, in, out int, est bool, t0 time.Time) {
	b, _ := json.Marshal(map[string]any{"t": t0.UTC().Format(time.RFC3339Nano), "who": who, "asked": asked, "sent": sent,
		"status": status, "in": in, "out": out, "estimated": est, "ms": time.Since(t0).Milliseconds()})
	s.mu.Lock()
	fmt.Fprintf(s.cfg.Log, "%s\n", b)
	s.mu.Unlock()
}

// usageMeter reads a response as it passes, line by line: a JSON body
// (kept to 16 MB) or server-sent events, each data line's usage.
type usageMeter struct {
	bytes   int
	whole   bytes.Buffer
	sse     bool
	in, out int
	found   bool
}

func (m *usageMeter) feed(line []byte) {
	m.bytes += len(line)
	t := bytes.TrimSpace(line)
	if d, ok := bytes.CutPrefix(t, []byte("data:")); ok {
		m.sse = true
		m.take(bytes.TrimSpace(d))
		return
	}
	if !m.sse && m.whole.Len() < 16<<20 {
		m.whole.Write(line)
	}
}

func (m *usageMeter) take(js []byte) {
	var v map[string]any
	if json.Unmarshal(js, &v) != nil {
		return
	}
	if in, out, ok := usageOf(v); ok {
		m.found = true
		m.in = max(m.in, in)
		m.out = max(m.out, out)
	}
}

func (m *usageMeter) result() (int, int, bool) {
	if !m.sse {
		m.take(m.whole.Bytes())
	}
	return m.in, m.out, m.found
}

// usageOf is a response's (or an event's) usage: OpenAI's
// prompt_tokens/completion_tokens, or Anthropic's input_tokens/
// output_tokens, at the top or in "message" (Anthropic's message_start).
func usageOf(v map[string]any) (int, int, bool) {
	for _, u := range []any{v["usage"], func() any {
		if msg, ok := v["message"].(map[string]any); ok {
			return msg["usage"]
		}
		return nil
	}()} {
		um, ok := u.(map[string]any)
		if !ok {
			continue
		}
		num := func(k string) (int, bool) {
			f, ok := um[k].(float64)
			return int(f), ok
		}
		in, a := num("prompt_tokens")
		out, b := num("completion_tokens")
		if a || b {
			return in, out, true
		}
		in, a = num("input_tokens")
		out, b = num("output_tokens")
		if a || b {
			return in, out, true
		}
	}
	return 0, 0, false
}

func envFloat(name string, def float64) float64 {
	if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(name)), 64); err == nil {
		return v
	}
	return def
}

// Caps and prices by default: a run is $1 at most, at $3 and $15 a
// million tokens in and out.
const (
	simDefaultMaxCents = 100
	simDefaultPriceIn  = 300
	simDefaultPriceOut = 1500
)

func runSimRelay(args []string) error {
	fs := flag.NewFlagSet("relay", flag.ExitOnError)
	listen := fs.String("listen", "", "unix:PATH (the socket mounted into the container) or tcp:HOST:PORT")
	upstream := fs.String("upstream", "", "the model gateway's URL (its path is the container's)")
	model := fs.String("model", "", "the run's model: a request for any other is sent as this one")
	allow := fs.String("allow", "", "other models let through, comma separated")
	keyEnv := fs.String("key-env", "UX_MODEL_KEY", "the env var holding the gateway's key (never printed)")
	spend := fs.String("spend", "", "the spend file, rewritten after each request")
	logFile := fs.String("log", "", "one JSON line a request")
	maxCents := fs.Float64("max-cents", envFloat("UX_SIM_MAX_CENTS", simDefaultMaxCents), "the cap in cents (0: none)")
	maxTokens := fs.Int("max-tokens", envInt("UX_SIM_MAX_TOKENS", 0), "the cap in tokens, in and out (0: none)")
	priceIn := fs.Float64("price-in", envFloat("UX_SIM_CENTS_PER_MTOK_IN", simDefaultPriceIn), "cents a million input tokens")
	priceOut := fs.Float64("price-out", envFloat("UX_SIM_CENTS_PER_MTOK_OUT", simDefaultPriceOut), "cents a million output tokens")
	_ = fs.Parse(args)
	u, err := url.Parse(*upstream)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("-upstream %q: an http(s) URL", *upstream)
	}
	if *model == "" {
		return errors.New("-model is required")
	}
	cfg := simRelayConfig{Upstream: u, Model: *model, Allow: map[string]bool{}, Key: os.Getenv(*keyEnv),
		MaxCents: *maxCents, MaxTokens: *maxTokens, PriceIn: *priceIn, PriceOut: *priceOut, SpendFile: *spend}
	for _, a := range strings.Split(*allow, ",") {
		if a = strings.TrimSpace(a); a != "" {
			cfg.Allow[a] = true
		}
	}
	if *logFile != "" {
		f, err := os.OpenFile(*logFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		cfg.Log = f
	}
	n, a, err := endpoint(*listen)
	if err != nil {
		return err
	}
	if n == "unix" {
		_ = os.Remove(a)
	}
	l, err := net.Listen(n, a)
	if err != nil {
		return err
	}
	if n == "unix" {
		// The container's user is another uid (a rootless daemon maps them).
		if err := os.Chmod(a, 0o777); err != nil {
			return err
		}
	}
	r := newSimRelay(cfg)
	r.save()
	return http.Serve(l, r)
}
