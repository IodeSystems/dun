package hostshare

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/dundpeer"
	"github.com/iodesystems/dun/internal/fsutil"
	"github.com/iodesystems/dun/internal/shareroute"
)

// The user's side: the loopback listener the processes on this host call
// what other hosts share through, and the control API the gateway's
// /shares reads and writes.
//
//	/p/<host>/<name>/…       host's provider name (OpenAI-compatible; the
//	                         base URL a provider of kind peer resolves to)
//	/p-zdr/<host>/<name>/…   the same, the calls asking for zero data
//	                         retention (as does a header X-Dun-ZDR: 1)
//	/m/<host>/<id>           host's MCP server id (Streamable HTTP)
//	/share/…                 the control API (docs/dun-acp.md "Sharing
//	                         between hosts")
//
// Every route takes Authorization: Bearer <share.json's token>; a request
// with an Origin (a page in a browser) is refused.

// Listen starts the listener on addr ("" is the address share.json
// remembers, so a provider URL an engine holds stays good across a dund
// restart, else a free loopback port) and writes share.json.
func (h *Host) Listen(addr string) error {
	path := filepath.Join(h.dir, "share.json") // shareroute.Path of dund's home
	prev, _ := shareroute.LoadPath(path)
	tok := prev.Token
	if tok == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return err
		}
		tok = base64.RawURLEncoding.EncodeToString(b)
	}
	var ln net.Listener
	var err error
	if addr == "" && prev.Addr != "" {
		ln, err = net.Listen("tcp", prev.Addr)
	}
	if ln == nil {
		if addr == "" {
			addr = "127.0.0.1:0"
		}
		if ln, err = net.Listen("tcp", addr); err != nil {
			return err
		}
	}
	f := shareroute.File{Addr: ln.Addr().String(), Token: tok}
	b, _ := json.MarshalIndent(f, "", "  ")
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		ln.Close()
		return err
	}
	if err := fsutil.WriteAtomic(path, append(b, '\n'), 0o600); err != nil {
		ln.Close()
		return err
	}
	srv := &http.Server{Handler: h.Handler(), ReadHeaderTimeout: 10 * time.Second}
	h.mu.Lock()
	h.ln, h.srv, h.token = ln, srv, tok
	h.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	return nil
}

// Route is the listener's address and token, once Listen ran.
func (h *Host) Route() shareroute.File {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ln == nil {
		return shareroute.File{}
	}
	return shareroute.File{Addr: h.ln.Addr().String(), Token: h.token}
}

// Handler is the listener's.
func (h *Host) Handler() http.Handler { return http.HandlerFunc(h.serve) }

func (h *Host) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "not for a browser page", http.StatusForbidden)
		return
	}
	h.mu.Lock()
	tok := h.token
	h.mu.Unlock()
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || tok == "" || subtle.ConstantTimeCompare([]byte(got), []byte(tok)) != 1 {
		http.Error(w, "this host's share token is needed (share.json)", http.StatusUnauthorized)
		return
	}
	p := r.URL.EscapedPath()
	seg := strings.Split(strings.TrimPrefix(p, "/"), "/")
	unesc := func(s string) string { v, _ := url.PathUnescape(s); return v }
	switch {
	case (seg[0] == "p" || seg[0] == "p-zdr") && len(seg) >= 3:
		rest := "/" + strings.Join(seg[3:], "/")
		if len(seg) == 3 {
			rest = ""
		}
		zdr := seg[0] == "p-zdr" || r.Header.Get("X-Dun-ZDR") == "1"
		h.proxy(w, r, callHead{Kind: KindProvider, Name: unesc(seg[2]), Path: unesc(rest), ZDR: zdr}, unesc(seg[1]))
	case seg[0] == "m" && len(seg) == 3:
		h.proxy(w, r, callHead{Kind: KindMCP, Name: unesc(seg[2])}, unesc(seg[1]))
	case seg[0] == "share":
		h.serveControl(w, r, seg[1:])
	default:
		http.NotFound(w, r)
	}
}

var (
	errNotPaired = errors.New("not paired")
	errOffline   = errors.New("offline")
)

// linkTo is the link to the peer called host.
func (h *Host) linkTo(host string) (*dundpeer.Link, error) {
	found := false
	for _, p := range h.peers.Peers() {
		if p.Name == host {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("%w: no host %q is paired with %s", errNotPaired, host, h.peers.Name())
	}
	l := h.peers.Link(host)
	if l == nil || !l.Up() {
		return nil, fmt.Errorf("%w: %s is offline", errOffline, host)
	}
	return l, nil
}

// fail answers a call that never reached the owner, OpenAI-shaped.
func fail(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"message": msg, "type": code, "code": status}})
}

// proxy carries one HTTP exchange to host. When the owner cannot be
// reached the call fails, saying so: nothing falls back to another
// provider or server.
func (h *Host) proxy(w http.ResponseWriter, r *http.Request, hd callHead, host string) {
	l, err := h.linkTo(host)
	switch {
	case errors.Is(err, errNotPaired):
		fail(w, http.StatusNotFound, "not_paired", strings.TrimPrefix(err.Error(), "not paired: "))
		return
	case err != nil:
		fail(w, http.StatusServiceUnavailable, "host_offline", host+" is offline")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequest+1))
	if err != nil {
		fail(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if len(body) > maxRequest {
		fail(w, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("a request over %d bytes", maxRequest))
		return
	}
	hd.Method, hd.Query, hd.Header = r.Method, r.URL.RawQuery, pick(r.Header.Get, reqHeaders)
	ctx := r.Context()
	s, err := l.OpenStream(ctx, StreamHTTP, hd)
	if err != nil {
		h.failCall(w, host, err)
		return
	}
	done := false
	defer func() {
		if !done {
			s.Close(errors.New("the caller hung up")) // the owner stops too
		}
	}()
	_ = sendBody(s, bytes.NewReader(body)) // refused early: the answer is queued all the same
	m, err := s.Read()
	if err != nil {
		h.failCall(w, host, err)
		return
	}
	var rh respHead
	if len(m) == 0 || m[0] != tagHead || json.Unmarshal(m[1:], &rh) != nil || rh.Status < 100 {
		fail(w, http.StatusBadGateway, "bad_answer", host+" answered out of turn")
		return
	}
	for k, v := range rh.Header {
		w.Header().Set(k, v)
	}
	w.WriteHeader(rh.Status)
	fl, _ := w.(http.Flusher)
	for {
		m, err := s.Read()
		if errors.Is(err, io.EOF) {
			done = true
			return
		}
		if err != nil {
			panic(http.ErrAbortHandler) // mid-answer: the client sees it cut, not whole
		}
		if len(m) > 0 && m[0] == tagBody {
			if _, err := w.Write(m[1:]); err != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		}
	}
}

// failCall answers a call whose stream failed before the owner answered.
func (h *Host) failCall(w http.ResponseWriter, host string, err error) {
	switch {
	case errors.Is(err, dundpeer.ErrLinkClosed), strings.Contains(err.Error(), "path"):
		fail(w, http.StatusServiceUnavailable, "host_offline", host+" is offline")
	case strings.Contains(err.Error(), "stopped sharing"):
		fail(w, http.StatusForbidden, "not_shared", err.Error())
	case errors.Is(err, dundpeer.ErrNotServed):
		fail(w, http.StatusBadGateway, "not_served", host+"'s dun does not share providers or MCP servers (an older build): upgrade it")
	default:
		fail(w, http.StatusBadGateway, "share_failed", host+": "+err.Error())
	}
}

// ── the control API ────────────────────────────────────────────────

// MadeOffer is an offer this host makes, with each host's use today.
type MadeOffer struct {
	Offer
	// ZDR and ZDRTerms: the owner's answer on zero data retention for it
	// (a provider), as share.list says it to its users.
	ZDR bool `json:"zdr,omitempty"`
	ZDRTerms
	Subject string         `json:"subject"`
	Today   map[string]Use `json:"today"`
}

// ReceivedOffer is an offer another host makes this one.
type ReceivedOffer struct {
	listed
	// ID is how this host names it: "<host>:<name>", a provider's name in
	// dun's config, an MCP server's id in the gateway's scopes.
	ID string `json:"id"`
	// Used (provider): it is in this host's dun config.
	Used bool `json:"used,omitempty"`
}

// Received is one peer and what it offers this host.
type Received struct {
	Host   string `json:"host"`
	Online bool   `json:"online"`
	// Path is the link's path kind (lan, public, overlay, tunnel, hub,
	// relay) while online.
	Path string `json:"path,omitempty"`
	// LatencyMs is a ping's round trip on the link, while online.
	LatencyMs *float64        `json:"latencyMs,omitempty"`
	Error     string          `json:"error,omitempty"`
	Offers    []ReceivedOffer `json:"offers"`
}

// State is GET /share/state.
type State struct {
	Host string `json:"host"`
	// System: this host is in a system, so an offer is the system's
	// change (POST /share/offers/check, then the desk's approval); false,
	// it is recorded here (PUT /share/offers).
	System   bool        `json:"system"`
	Offers   []MadeOffer `json:"offers"`
	Received []Received  `json:"received"`
}

// latencyTTL is how long a ping's time is reused.
const latencyTTL = 5 * time.Second

func (h *Host) latencyTo(ctx context.Context, l *dundpeer.Link, name string) (float64, error) {
	h.mu.Lock()
	c, ok := h.lat[name]
	h.mu.Unlock()
	if ok && time.Since(c.at) < latencyTTL {
		if c.err != "" {
			return 0, errors.New(c.err)
		}
		return c.ms, nil
	}
	start := time.Now()
	_, err := l.Call(ctx, dundpeer.ReqPing, struct{}{})
	c = latency{ms: float64(time.Since(start).Microseconds()) / 1000, at: time.Now()}
	if err != nil {
		c.err = err.Error()
	}
	h.mu.Lock()
	h.lat[name] = c
	h.mu.Unlock()
	return c.ms, err
}

// received asks one peer what it offers this host.
func (h *Host) received(ctx context.Context, p dundpeer.Status, used map[string]bool) Received {
	out := Received{Host: p.Name, Offers: []ReceivedOffer{}}
	l := h.peers.Link(p.Name)
	if l == nil || !l.Up() {
		return out
	}
	out.Online, out.Path = true, l.PathKind()
	if ms, err := h.latencyTo(ctx, l, p.Name); err == nil {
		out.LatencyMs = &ms
	}
	if !l.Serves(ReqList) {
		out.Error = p.Name + "'s dun does not share (an older build)"
		return out
	}
	raw, err := l.Call(ctx, ReqList, struct{}{})
	if err != nil {
		out.Error = err.Error()
		return out
	}
	var ls []listed
	if err := json.Unmarshal(raw, &ls); err != nil {
		out.Error = err.Error()
		return out
	}
	for _, x := range ls {
		id := p.Name + ":" + x.Name
		out.Offers = append(out.Offers, ReceivedOffer{listed: x, ID: id, Used: x.Kind == KindProvider && used[id]})
	}
	return out
}

// State is what this host offers and is offered, now.
func (h *Host) State(ctx context.Context) State {
	if err := h.SyncSystem(); err != nil {
		h.logf("dund: sharing: the system's log: %v", err)
	}
	self := h.peers.Name()
	day := dayOf(h.now())
	st := State{Host: self, System: h.InSystem(), Offers: []MadeOffer{}, Received: []Received{}}
	for _, o := range h.Offers() {
		subj := o.Subject(self)
		z := h.zdrTerms(o)
		st.Offers = append(st.Offers, MadeOffer{Offer: o, ZDR: z.How != "", ZDRTerms: z, Subject: subj, Today: h.meter.bySubject(day, subj)})
	}
	used := map[string]bool{}
	if h.used != nil {
		for _, n := range h.used() {
			used[n] = true
		}
	}
	peers := h.peers.Peers()
	rs := make([]Received, len(peers))
	var wg sync.WaitGroup
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for i, p := range peers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rs[i] = h.received(cctx, p, used)
		}()
	}
	wg.Wait()
	sort.Slice(rs, func(i, j int) bool { return rs[i].Host < rs[j].Host })
	st.Received = rs
	return st
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Drafted is POST /share/offers/check: the offer as this host would make
// it, and the system change's subject and value (bytes: base64 in JSON,
// as the desk's /_sys/draft body takes them).
type Drafted struct {
	Subject string `json:"subject"`
	Value   []byte `json:"value"`
	Offer   Offer  `json:"offer"`
}

// serveControl is /share/…: see docs/dun-acp.md "Sharing between hosts".
func (h *Host) serveControl(w http.ResponseWriter, r *http.Request, seg []string) {
	what := ""
	if len(seg) > 0 {
		what = seg[0]
	}
	switch {
	case what == "state" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, h.State(r.Context()))
	case what == "offers" && len(seg) == 1 && r.Method == http.MethodPut:
		var o Offer
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&o); err != nil {
			http.Error(w, "the body is an offer: "+err.Error(), http.StatusBadRequest)
			return
		}
		o, err := h.Put(o)
		if errors.Is(err, ErrInSystem) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, MadeOffer{Offer: o, Subject: o.Subject(h.peers.Name()), Today: map[string]Use{}})
	case what == "offers" && len(seg) == 2 && seg[1] == "check" && r.Method == http.MethodPost:
		var o Offer
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&o); err != nil {
			http.Error(w, "the body is an offer: "+err.Error(), http.StatusBadRequest)
			return
		}
		o, subj, err := h.Draft(o)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, Drafted{Subject: subj, Value: o.Value(), Offer: o})
	case what == "system" && len(seg) == 1 && r.Method == http.MethodPost:
		if err := h.SyncSystem(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"system": h.InSystem(), "offers": len(h.Offers())})
	case what == "offers" && len(seg) == 3 && r.Method == http.MethodDelete:
		if err := h.Withdraw(seg[1], seg[2]); errors.Is(err, ErrInSystem) {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"withdrawn": true})
	case what == "providers" && len(seg) == 3 && (r.Method == http.MethodPut || r.Method == http.MethodDelete):
		h.serveUseProvider(w, r, seg[1], seg[2])
	default:
		http.NotFound(w, r)
	}
}

// serveUseProvider is PUT (use) or DELETE (stop using)
// /share/providers/<host>/<name>: dun's config gains or loses the
// provider "<host>:<name>" of kind peer. Using one checks that host
// offers it to this host now.
func (h *Host) serveUseProvider(w http.ResponseWriter, r *http.Request, host, name string) {
	if h.use == nil {
		http.Error(w, "providers are not used from this dund", http.StatusNotImplemented)
		return
	}
	on := r.Method == http.MethodPut
	if on {
		l, err := h.linkTo(host)
		if err != nil {
			status := http.StatusServiceUnavailable
			if errors.Is(err, errNotPaired) {
				status = http.StatusNotFound
			}
			http.Error(w, strings.TrimPrefix(strings.TrimPrefix(err.Error(), "offline: "), "not paired: "), status)
			return
		}
		raw, err := l.Call(r.Context(), ReqList, struct{}{})
		if err != nil {
			http.Error(w, host+": "+err.Error(), http.StatusBadGateway)
			return
		}
		var ls []listed
		_ = json.Unmarshal(raw, &ls)
		found := false
		for _, x := range ls {
			if x.Kind == KindProvider && x.Name == name {
				found = true
			}
		}
		if !found {
			http.Error(w, fmt.Sprintf("%s does not offer the provider %s to %s", host, name, h.peers.Name()), http.StatusNotFound)
			return
		}
	}
	if err := h.use(host, name, on); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": host + ":" + name, "used": on})
}
