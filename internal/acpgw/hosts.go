package acpgw

// Many hosts: the routes that belong to a host, and the relay that serves
// another host's through this gateway. Every host-scoped route is reachable
// as /h/<host>/<route>; this gateway's own also as the bare /<route>. For
// another host the gateway reverse-proxies the request, HTTP or WebSocket,
// to that host's gateway with that host's token, which never leaves this
// process. Design: docs/dun-acp.md "Many hosts as built".

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// RelayHeader marks a request a gateway relayed, naming the gateway that
// relayed it. A relayed request may not be relayed again (one hop), so
// gateways that name each other cannot loop.
const RelayHeader = "Dun-Acp-Relayed-By"

// HostConfig is another host's gateway in hosts.json.
type HostConfig struct {
	URL string `json:"url"`
	// TokenFile holds that gateway's token (its `dun-acp token`); a
	// relative path is relative to the hosts file's directory.
	TokenFile string `json:"token_file,omitempty"`
	// Token inline; TokenFile is better, as the hosts file is then not a
	// secret.
	Token string `json:"token,omitempty"`
}

// HostsFile is ~/.config/dun-acp/hosts.json.
type HostsFile struct {
	Hosts map[string]HostConfig `json:"hosts"`
}

// ValidName reports whether n may name a host or an agent: letters,
// digits, '.', '_' and '-', up to 64, not starting with a punctuation mark.
func ValidName(n string) bool { return agentName.MatchString(n) }

// LoadHosts reads the hosts file at path. A missing file is no other
// hosts. Each host's token is read now (from token_file, else token).
func LoadHosts(path string) (map[string]HostConfig, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return map[string]HostConfig{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f HostsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := map[string]HostConfig{}
	for name, h := range f.Hosts {
		if !ValidName(name) {
			return nil, fmt.Errorf("%s: host name %q: letters, digits, '.', '_' and '-', up to 64", path, name)
		}
		if _, err := hostURL(h.URL); err != nil {
			return nil, fmt.Errorf("%s: host %q: %w", path, name, err)
		}
		if h.TokenFile != "" {
			p := h.TokenFile
			if rest, ok := strings.CutPrefix(p, "~/"); ok {
				if home, err := os.UserHomeDir(); err == nil {
					p = filepath.Join(home, rest)
				}
			} else if !filepath.IsAbs(p) {
				p = filepath.Join(filepath.Dir(path), p)
			}
			t, err := os.ReadFile(p)
			if err != nil {
				return nil, fmt.Errorf("%s: host %q: token_file: %w", path, name, err)
			}
			h.Token = strings.TrimSpace(string(t))
		}
		if h.Token == "" {
			return nil, fmt.Errorf("%s: host %q has no token (token_file, the path of a file holding its gateway's token)", path, name)
		}
		out[name] = h
	}
	return out, nil
}

// hostURL parses a host's gateway URL: http or https, with a host, and no
// user, query or fragment (nothing secret may ride in it, as /hosts shows
// it). A path is a prefix the gateway is served under.
func hostURL(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil {
		return nil, fmt.Errorf("url: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("url %q: http:// or https:// and a host", s)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("url %q: no user, query or fragment (the token goes in token_file)", s)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u, nil
}

// hostRoute is a route that belongs to a host.
type hostRoute struct {
	pattern string // "/agents" exactly; "/fs/" and anything under it
	serve   http.HandlerFunc
	setupOK bool // served in setup mode too (setup.go); the rest answer 503 there
}

// hostRoute registers a host-scoped route: this gateway serves it at
// pattern and at /h/<its name>/pattern, and relays /h/<another host>/
// pattern to that host's gateway. A pattern ending in "/" takes every
// path under it. The handler sees the bare path (/fs/list, never
// /h/x/fs/list) and gates the request itself (s.gate); a relayed one has
// been gated here and is gated again by the far gateway, against its token.
func (s *Server) hostRoute(pattern string, serve http.HandlerFunc) {
	s.routes = append(s.routes, hostRoute{pattern: pattern, serve: serve})
}

// setupRoute is a hostRoute served in setup mode too (setup.go).
func (s *Server) setupRoute(pattern string, serve http.HandlerFunc) {
	s.routes = append(s.routes, hostRoute{pattern: pattern, serve: serve, setupOK: true})
}

// route is the host-scoped route serving path, or nil.
func (s *Server) route(path string) http.HandlerFunc {
	for _, rt := range s.routes {
		if path == rt.pattern || (strings.HasSuffix(rt.pattern, "/") && strings.HasPrefix(path, rt.pattern)) {
			if rt.setupOK {
				return rt.serve
			}
			return s.unlessSetup(rt.serve) // setup.go
		}
	}
	return nil
}

// serveHost serves /h/<host>/<route>: rest is "<host>/<route>".
func (s *Server) serveHost(w http.ResponseWriter, r *http.Request, rest string) {
	name, route, _ := strings.Cut(rest, "/")
	route = "/" + route
	if r.Header.Get(RelayHeader) != "" {
		http.Error(w, "a relayed request is not relayed again: gateways relay one hop", http.StatusForbidden)
		return
	}
	h := s.route(route)
	if h == nil {
		http.NotFound(w, r)
		return
	}
	if name == s.Name {
		r2 := r.Clone(r.Context())
		r2.URL.Path, r2.URL.RawPath = route, ""
		h(w, r2)
		return
	}
	s.hostsMu.RLock()
	rm := s.remotes[name]
	s.hostsMu.RUnlock()
	if rm == nil {
		http.Error(w, fmt.Sprintf("no host %q (hosts.json on this gateway names the others)", name), http.StatusNotFound)
		return
	}
	if strings.HasPrefix(route, previewContent) {
		// A preview's own requests carry no credential but its capability,
		// which the host checks (preview.go): its frame is an opaque origin
		// and the browser sends it none of this site's cookies.
		rm.relay(w, r, route, "")
		return
	}
	proto, ok := s.gate(w, r)
	if !ok {
		return
	}
	rm.relay(w, r, route, proto)
}

// remote is another host's gateway.
type remote struct {
	name  string
	url   *url.URL
	token string
	self  string // this gateway's name, sent in RelayHeader
	logf  func(string, ...any)
	proxy *httputil.ReverseProxy
	http  *http.Client

	mu     sync.Mutex
	probed time.Time
	last   HostStatus
}

// Relay timeouts: reaching the far gateway, and its answer's headers (a
// find over a big tree takes a while). A WebSocket, once open, has none.
var (
	relayDial    = 5 * time.Second
	relayHeaders = 2 * time.Minute
	probeTimeout = 3 * time.Second
	probeFresh   = 5 * time.Second
	// probeNow is the probe cache's clock: time.Now but in tests, which
	// move it on past probeFresh instead of waiting it out.
	probeNow = time.Now
)

type relayCtx struct{}

type relayInfo struct {
	route string
	proto string // the subprotocol the browser's token came in, answered to it
}

func newRemote(name string, h HostConfig, self string, logf func(string, ...any)) (*remote, error) {
	u, err := hostURL(h.URL)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{
		Proxy:                 nil, // a host's gateway is reached directly, as configured
		DialContext:           (&net.Dialer{Timeout: relayDial, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   relayDial,
		ResponseHeaderTimeout: relayHeaders,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConnsPerHost:   8,
	}
	rm := &remote{name: name, url: u, token: h.Token, self: self, logf: logf, http: &http.Client{Transport: tr, Timeout: probeTimeout}}
	rm.proxy = &httputil.ReverseProxy{
		Transport: tr,
		Rewrite:   rm.rewrite,
		ModifyResponse: func(res *http.Response) error {
			res.Header.Del("Set-Cookie") // the far gateway's cookies are not this site's
			ri, _ := res.Request.Context().Value(relayCtx{}).(relayInfo)
			if res.StatusCode == http.StatusSwitchingProtocols && ri.proto != "" && res.Header.Get("Sec-WebSocket-Protocol") == "" {
				// The browser offered its token as a subprotocol and must
				// see one answered; the far gateway was sent none.
				res.Header.Set("Sec-WebSocket-Protocol", ri.proto)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logf("dun-acp: relay to %s: %v", name, err)
			http.Error(w, fmt.Sprintf("host %s is unreachable: %v", name, scrub(err)), http.StatusBadGateway)
		},
		ErrorLog: nil,
	}
	return rm, nil
}

// scrub is err as a person may see it: the failure, not the request.
func scrub(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timed out"
	}
	return err.Error()
}

// rewrite makes the far gateway's request: its URL, this route, and its
// token in place of anything of the browser's (cookies, the browser's
// token, its Origin and Referer). Forwarded and X-Forwarded-* are dropped
// by the proxy itself.
func (rm *remote) rewrite(pr *httputil.ProxyRequest) {
	ri, _ := pr.In.Context().Value(relayCtx{}).(relayInfo)
	u := *rm.url
	u.Path = rm.url.Path + ri.route
	u.RawPath = ""
	u.RawQuery = pr.In.URL.RawQuery
	pr.Out.URL = &u
	pr.Out.Host = u.Host
	h := pr.Out.Header
	for _, k := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Origin", "Referer", RelayHeader} {
		h.Del(k)
	}
	var keep []string
	for _, p := range websocket.Subprotocols(pr.In) {
		if !strings.HasPrefix(p, TokenProtocolPrefix) {
			keep = append(keep, p)
		}
	}
	h.Del("Sec-WebSocket-Protocol")
	if len(keep) > 0 {
		h.Set("Sec-WebSocket-Protocol", strings.Join(keep, ", "))
	}
	h.Set("Authorization", "Bearer "+rm.token)
	h.Set(RelayHeader, rm.self)
}

// relay serves r, already gated, from the far gateway's route. A
// WebSocket is relayed as raw bytes both ways once the far side accepts
// it: frames, pings and closes pass unchanged, and a slow reader slows
// the writer (TCP's own backpressure; no queue grows here).
func (rm *remote) relay(w http.ResponseWriter, r *http.Request, route, proto string) {
	ctx := context.WithValue(r.Context(), relayCtx{}, relayInfo{route: route, proto: proto})
	rm.proxy.ServeHTTP(w, r.WithContext(ctx))
}

// HostStatus is one row of /hosts.
type HostStatus struct {
	Name      string `json:"name"`
	URL       string `json:"url,omitempty"` // never with the token
	Self      bool   `json:"self,omitempty"`
	Reachable bool   `json:"reachable"`
	Error     string `json:"error,omitempty"`
	// From the host's /agents:
	RFDRevision string      `json:"rfdRevision,omitempty"`
	Home        string      `json:"home,omitempty"`
	Agents      []AgentInfo `json:"agents"`
	Version     string      `json:"version,omitempty"`
	Release     bool        `json:"release,omitempty"`
	// OS is the host's runtime.GOOS, when its gateway says (the desk
	// keeps it, for the restart line while the host is down).
	OS string `json:"os,omitempty"`
	detectAnswer
}

// status asks the far gateway's /agents, at most every probeFresh.
func (rm *remote) status(ctx context.Context) HostStatus {
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if !rm.probed.IsZero() && probeNow().Sub(rm.probed) < probeFresh {
		return rm.last
	}
	st := HostStatus{Name: rm.name, URL: rm.url.String(), Agents: []AgentInfo{}}
	ans, err := rm.probe(ctx)
	if err != nil {
		st.Error = err.Error()
	} else {
		st.Reachable = true
		st.RFDRevision, st.Home = ans.RFDRevision, ans.Home
		st.Version, st.Release, st.OS = ans.Version, ans.Release, ans.OS
		st.detectAnswer = ans.detectAnswer
		if ans.Agents != nil {
			st.Agents = ans.Agents
		}
	}
	rm.probed, rm.last = probeNow(), st
	return st
}

func (rm *remote) probe(ctx context.Context) (agentsAnswer, error) {
	var ans agentsAnswer
	u := *rm.url
	u.Path += "/agents"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return ans, err
	}
	req.Header.Set("Authorization", "Bearer "+rm.token)
	req.Header.Set(RelayHeader, rm.self)
	res, err := rm.http.Do(req)
	if err != nil {
		return ans, errors.New(scrub(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		msg := strings.TrimSpace(string(b))
		if res.StatusCode == http.StatusUnauthorized {
			msg = "its gateway refused the token in hosts.json"
		}
		return ans, fmt.Errorf("%s: %s", res.Status, msg)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&ans); err != nil {
		return ans, fmt.Errorf("its /agents: %w", err)
	}
	return ans, nil
}

// SetHosts sets the other hosts this gateway relays (hosts.json).
func (s *Server) SetHosts(hosts map[string]HostConfig) error {
	rs := map[string]*remote{}
	names := make([]string, 0, len(hosts))
	for name, h := range hosts {
		if name == s.Name {
			return fmt.Errorf("host %q in hosts.json is this gateway's own name (serve --name)", name)
		}
		rm, err := newRemote(name, h, s.Name, s.Logf)
		if err != nil {
			return fmt.Errorf("host %q: %w", name, err)
		}
		rs[name] = rm
		names = append(names, name)
	}
	sort.Strings(names)
	s.hostsMu.Lock()
	s.remotes, s.remoteNames = rs, names
	s.hostsMu.Unlock()
	return nil
}

// forget drops the probe cache: the next status asks the far gateway now
// (the desk's Try again).
func (rm *remote) forget() {
	rm.mu.Lock()
	rm.probed = time.Time{}
	rm.mu.Unlock()
}

// serveHostEdit is DELETE /hosts/<name>: the desk's "Remove from
// hosts.json" for a host it cannot use (docs/relay.md "When a host is
// down"). It rewrites hosts.json without the host, keeping everything
// else in the file as it was, and relays to the hosts left.
func (s *Server) serveHostEdit(w http.ResponseWriter, r *http.Request, name string) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodDelete {
		http.Error(w, "DELETE", http.StatusMethodNotAllowed)
		return
	}
	if s.HostsPath == "" {
		http.Error(w, "this gateway has no hosts.json to edit", http.StatusConflict)
		return
	}
	if name == s.Name {
		http.Error(w, "this gateway is not in its own hosts.json", http.StatusBadRequest)
		return
	}
	if err := RemoveHost(s.HostsPath, name); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errNoSuchHost) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	hs, err := LoadHosts(s.HostsPath)
	if err == nil {
		err = s.SetHosts(hs)
	}
	if err != nil {
		http.Error(w, fmt.Sprintf("%s: %v", s.HostsPath, err), http.StatusInternalServerError)
		return
	}
	s.Logf("dun-acp: host %s removed from %s (from the desk)", name, s.HostsPath)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

var errNoSuchHost = errors.New("no such host in hosts.json")

// RemoveHost rewrites the hosts file at path without the host name; the
// file's other hosts and fields are kept byte for byte (re-indented).
func RemoveHost(path, name string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var hosts map[string]json.RawMessage
	if raw, ok := top["hosts"]; ok {
		if err := json.Unmarshal(raw, &hosts); err != nil {
			return fmt.Errorf("%s: hosts: %w", path, err)
		}
	}
	if _, ok := hosts[name]; !ok {
		return fmt.Errorf("%q: %w", name, errNoSuchHost)
	}
	delete(hosts, name)
	hb, err := json.Marshal(hosts)
	if err != nil {
		return err
	}
	top["hosts"] = hb
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), fi.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// serveHosts is GET /hosts: this host first, then each other host, with
// its agents or why it cannot be reached. Never a token.
func (s *Server) serveHosts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	ans := s.agentsAnswer(r.Context())
	s.hostsMu.RLock()
	names, remotes := s.remoteNames, s.remotes
	s.hostsMu.RUnlock()
	fresh := r.URL.Query().Get("fresh") == "1" // Try again: past the probe cache
	out := make([]HostStatus, 1+len(names))
	out[0] = HostStatus{Name: s.Name, Self: true, Reachable: true, RFDRevision: ans.RFDRevision, Home: ans.Home, Agents: ans.Agents, Version: ans.Version, Release: ans.Release, detectAnswer: ans.detectAnswer, OS: runtime.GOOS}
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), probeTimeout)
			defer cancel()
			if fresh {
				remotes[n].forget()
			}
			out[i+1] = remotes[n].status(ctx)
		}()
	}
	wg.Wait()
	writeJSON(w, http.StatusOK, map[string]any{"self": s.Name, "hosts": out})
}

// DefaultName is this gateway's name when serve has no --name: the
// host's name, cut at its first dot, if it is a valid name.
func DefaultName() (string, error) {
	h, err := os.Hostname()
	if err != nil {
		return "", err
	}
	if ValidName(h) {
		return h, nil
	}
	if short, _, _ := strings.Cut(h, "."); ValidName(short) {
		return short, nil
	}
	return "", fmt.Errorf("the host's name %q is not a valid gateway name: give serve --name", h)
}
