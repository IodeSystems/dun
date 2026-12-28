package acpgw

// Links resolve to previews (docs/dun-acp.md "Links resolve to previews";
// docs/decisions.md 2026-12-11). Carl: "We want to scan the output, and ask
// the session host if they can/or do proxy the resource. Proxied resources
// have a LRU." Three host-scoped routes:
//
//	POST /resolve              the desk's candidates (paths, localhost URLs)
//	                           answered: can this host serve each, what it is
//	POST /preview/open         a capability for a folder (an HTML file's) or a
//	                           loopback port: {cap, url}
//	GET  /preview/stats        the previews' cache (lru.go)
//	ANY  /preview/c/<cap>/…    what the capability serves: the folder's files,
//	                           or the port's answers (HTTP and WebSocket)
//
// The capability is the only credential /preview/c/ takes: the frame that
// loads it is sandboxed to an opaque origin (the response's CSP sandbox),
// so the browser sends it none of the desk's cookies, and the desk's API
// refuses it (Origin: null). A relaying gateway passes /preview/c/ through
// ungated (hosts.go); the host checks the capability.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	previewContent  = "/preview/c/" // the capability's own path
	previewIdle     = 12 * time.Hour
	previewMaxCaps  = 256
	previewMaxBody  = 20 << 20 // a file served, an answer rewritten or kept
	resolveMaxItems = 64
)

// previewCSP makes whatever a preview serves an opaque origin, even opened
// on its own in a tab: it cannot read the desk's storage or cookies, and
// its requests carry none. Only the desk may frame it.
const previewCSP = "sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads; frame-ancestors 'self'"

type previewCap struct {
	id   string
	kind string // "file": dir's files; "port": the loopback port's answers
	dir  string // resolved
	port int
	used time.Time
}

type previewHub struct {
	mu    sync.Mutex
	caps  map[string]*previewCap
	cache *lru
	tr    *http.Transport // to loopback only (dialLoopback)
	ws    *httputil.ReverseProxy
}

func newPreviewHub() *previewHub {
	h := &previewHub{caps: map[string]*previewCap{}, cache: newLRU(previewCacheBytes, previewCacheEntries)}
	h.tr = &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			_, p, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			port, err := strconv.Atoi(p)
			if err != nil {
				return nil, err
			}
			return dialLoopback(ctx, port) // the URL's host is never looked up
		},
		ResponseHeaderTimeout: 2 * time.Minute,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConnsPerHost:   8,
	}
	h.ws = &httputil.ReverseProxy{
		Transport: h.tr,
		Rewrite: func(pr *httputil.ProxyRequest) {
			ri, _ := pr.In.Context().Value(previewCtx{}).(previewReq)
			pr.Out.URL = loopbackURL(ri.port, ri.rest, pr.In.URL.RawQuery)
			pr.Out.Host = pr.Out.URL.Host
			outHeaders(pr.Out.Header, ri.port)
		},
		ModifyResponse: func(res *http.Response) error {
			previewHeaders(res.Header)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "the port did not answer: "+scrub(err), http.StatusBadGateway)
		},
	}
	return h
}

type previewCtx struct{}
type previewReq struct {
	port int
	rest string
}

// dialLoopback connects to port on this machine's loopback, 127.0.0.1 then
// [::1]: no name is looked up, and a connection whose far end is not a
// loopback address is refused.
func dialLoopback(ctx context.Context, port int) (net.Conn, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("port %d: 1 to 65535", port)
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	var last error
	for _, ip := range []string{"127.0.0.1", "::1"} {
		c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
		if err != nil {
			last = err
			continue
		}
		if ta, ok := c.RemoteAddr().(*net.TCPAddr); !ok || !ta.IP.IsLoopback() {
			c.Close()
			last = fmt.Errorf("port %d: not a loopback address", port)
			continue
		}
		return c, nil
	}
	return nil, last
}

// loopbackURL is the port's URL for rest: its Host header names localhost,
// as a dev server expects; the dialer ignores it.
func loopbackURL(port int, rest, rawQuery string) *url.URL {
	return &url.URL{Scheme: "http", Host: "localhost:" + strconv.Itoa(port), Path: "/" + rest, RawQuery: rawQuery}
}

// outHeaders strips what is the desk's or a gateway's from a request on its
// way to the port: credentials, the relay's token, where it came from.
func outHeaders(h http.Header, port int) {
	for _, k := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Referer", RelayHeader, "Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Accept-Encoding"} {
		h.Del(k)
	}
	if h.Get("Origin") != "" { // a dev server's WebSocket checks it
		h.Set("Origin", "http://localhost:"+strconv.Itoa(port))
	}
	var keep []string
	for _, p := range strings.Split(h.Get("Sec-WebSocket-Protocol"), ",") {
		if p = strings.TrimSpace(p); p != "" && !strings.HasPrefix(p, TokenProtocolPrefix) {
			keep = append(keep, p)
		}
	}
	h.Del("Sec-WebSocket-Protocol")
	if len(keep) > 0 {
		h.Set("Sec-WebSocket-Protocol", strings.Join(keep, ", "))
	}
}

// previewHeaders makes an answer a preview's: nothing that could set or
// clear the gateway site's cookies or state, the sandbox, and open CORS
// without credentials (an opaque origin's module scripts and fetches are
// cross-origin; the capability, not the origin, is the credential).
func previewHeaders(h http.Header) {
	for _, k := range []string{"Set-Cookie", "Set-Cookie2", "Clear-Site-Data", "Strict-Transport-Security", "Alt-Svc", "Service-Worker-Allowed",
		"Content-Security-Policy", "Content-Security-Policy-Report-Only", "X-Frame-Options", "Refresh", "Report-To", "Reporting-Endpoints", "NEL",
		"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Cross-Origin-Opener-Policy", "Cross-Origin-Embedder-Policy", "Cross-Origin-Resource-Policy"} {
		h.Del(k)
	}
	h.Set("Content-Security-Policy", previewCSP)
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
}

func newCapID() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// grant is the capability for a target, the one already open for it if any.
func (h *previewHub) grant(kind, dir string, port int) *previewCap {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	var oldest *previewCap
	for id, c := range h.caps {
		if now.Sub(c.used) > previewIdle {
			delete(h.caps, id)
			continue
		}
		if c.kind == kind && c.dir == dir && c.port == port {
			c.used = now
			return c
		}
		if oldest == nil || c.used.Before(oldest.used) {
			oldest = c
		}
	}
	if len(h.caps) >= previewMaxCaps && oldest != nil {
		delete(h.caps, oldest.id)
	}
	c := &previewCap{id: newCapID(), kind: kind, dir: dir, port: port, used: now}
	h.caps[c.id] = c
	return c
}

func (h *previewHub) lookup(id string) *previewCap {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.caps[id]
	if c == nil {
		return nil
	}
	if time.Since(c.used) > previewIdle {
		delete(h.caps, id)
		return nil
	}
	c.used = time.Now()
	return c
}

// open reports whether a capability is open for the target.
func (h *previewHub) open(kind, dir string, port int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.caps {
		if c.kind == kind && c.dir == dir && c.port == port && time.Since(c.used) <= previewIdle {
			return true
		}
	}
	return false
}

// servePreview is /preview/…: the capability's content ungated, the rest
// gated.
func (s *Server) servePreview(w http.ResponseWriter, r *http.Request) {
	if rest, ok := strings.CutPrefix(r.URL.Path, previewContent); ok {
		id, sub, _ := strings.Cut(rest, "/")
		s.previews.serveContent(w, r, s, id, sub)
		return
	}
	if _, ok := s.gate(w, r); !ok {
		return
	}
	switch r.URL.Path {
	case "/preview/open":
		s.previewOpen(w, r)
	case "/preview/stats":
		writeJSON(w, 200, map[string]any{"cache": s.previews.cache.stats(), "open": s.previews.count()})
	default:
		http.NotFound(w, r)
	}
}

func (h *previewHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.caps)
}

// previewPlaces is where a preview may read: the session roots and dun's
// output places, as /fs/image (images.go).
func (s *Server) previewConfine(p string) (string, error) { return confineImage(p, s.personRoots()) }

func (s *Server) previewOpen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path string `json:"path"`
		Port int    `json:"port"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return
	}
	if req.Port != 0 {
		if req.Port < 1 || req.Port > 65535 {
			http.Error(w, "port: 1 to 65535", http.StatusBadRequest)
			return
		}
		c := s.previews.grant("port", "", req.Port)
		writeJSON(w, 200, map[string]string{"cap": c.id, "url": "preview/c/" + c.id + "/"})
		return
	}
	real, err := s.previewConfine(req.Path)
	if err != nil {
		fileError(w, err)
		return
	}
	fi, err := os.Stat(real)
	if err != nil {
		fileError(w, err)
		return
	}
	dir, entry := filepath.Dir(real), filepath.Base(real)
	if fi.IsDir() {
		dir, entry = real, ""
	}
	c := s.previews.grant("file", dir, 0)
	writeJSON(w, 200, map[string]string{"cap": c.id, "url": "preview/c/" + c.id + "/" + url.PathEscape(entry)})
}

// serveContent serves /preview/c/<id>/<rest>.
func (h *previewHub) serveContent(w http.ResponseWriter, r *http.Request, s *Server, id, rest string) {
	c := h.lookup(id)
	if c == nil {
		previewHeaders(w.Header())
		http.Error(w, "this preview is closed or expired: open it again from the session", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
		// A preflight, answered here: the port never sees the desk's.
		hd := w.Header()
		previewHeaders(hd)
		hd.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
		if a := r.Header.Get("Access-Control-Request-Headers"); a != "" {
			hd.Set("Access-Control-Allow-Headers", a)
		}
		hd.Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	bundle := r.URL.Query().Has("dun-bundle")
	switch c.kind {
	case "file":
		h.serveFile(w, r, s, c, rest, bundle)
	case "port":
		if bundle {
			h.serveBundle(w, r, c, rest, func(rel string) ([]byte, string, error) { return h.portGet(r.Context(), c.port, rel) })
			return
		}
		h.serveProxy(w, r, c, rest)
	}
}

// depthPrefix is the relative path from a resource at rest to its
// capability's root: "./", "../", "../../", …
func depthPrefix(rest string) string {
	n := strings.Count(strings.TrimPrefix(rest, "/"), "/")
	if n == 0 {
		return "./"
	}
	return strings.Repeat("../", n)
}

func contentType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".js", ".mjs", ".cjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json"
	case ".svg":
		return "image/svg+xml"
	case ".wasm":
		return "application/wasm"
	case ".txt", ".md":
		return "text/plain; charset=utf-8"
	}
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return "application/octet-stream"
}

// fileUnder is rest inside the capability's folder, resolved, refused when
// it leaves the folder (.., a symlink out) or the places a preview reads.
func (s *Server) fileUnder(c *previewCap, rest string) (string, error) {
	clean := path.Clean("/" + rest)
	p := filepath.Join(c.dir, filepath.FromSlash(clean))
	real, err := resolve(p)
	if err != nil {
		return "", err
	}
	if !within(c.dir, real) {
		return "", fmt.Errorf("%s: %w", rest, errOutside)
	}
	if _, err := s.previewConfine(real); err != nil {
		return "", err
	}
	return real, nil
}

func (h *previewHub) serveFile(w http.ResponseWriter, r *http.Request, s *Server, c *previewCap, rest string, bundle bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		previewHeaders(w.Header())
		http.Error(w, "a folder's preview is read only", http.StatusMethodNotAllowed)
		return
	}
	if bundle {
		h.serveBundle(w, r, c, rest, func(rel string) ([]byte, string, error) {
			real, err := s.fileUnder(c, rel)
			if err != nil {
				return nil, "", err
			}
			b, _, err := h.fileBytes(real, rel)
			return b, contentType(real), err
		})
		return
	}
	previewHeaders(w.Header())
	real, err := s.fileUnder(c, rest)
	if err != nil {
		fileError(w, err)
		return
	}
	if fi, err := os.Stat(real); err == nil && fi.IsDir() {
		if rest != "" && !strings.HasSuffix(rest, "/") {
			http.Redirect(w, r, path.Base(rest)+"/", http.StatusFound)
			return
		}
		rest += "index.html"
		if real, err = s.fileUnder(c, rest); err != nil {
			fileError(w, err)
			return
		}
	}
	b, etag, err := h.fileBytes(real, rest)
	if err != nil {
		fileError(w, err)
		return
	}
	hd := w.Header()
	hd.Set("Content-Type", contentType(real))
	hd.Set("Cache-Control", "private, no-cache")
	hd.Set("ETag", etag)
	if inm := r.Header.Get("If-None-Match"); inm != "" && inm == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	hd.Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(200)
	if r.Method != http.MethodHead {
		_, _ = w.Write(b)
	}
}

var errPreviewTooLarge = fmt.Errorf("larger than %d MiB", previewMaxBody>>20)

// fileBytes is a file's bytes as a preview serves them (HTML and CSS with
// their root-relative URLs made relative), from the cache when its mtime
// and size are what was kept.
func (h *previewHub) fileBytes(real, rest string) ([]byte, string, error) {
	fi, err := os.Stat(real)
	if err != nil {
		return nil, "", err
	}
	if fi.Size() > previewMaxBody {
		return nil, "", errPreviewTooLarge
	}
	etag := fmt.Sprintf(`"%x-%x"`, fi.ModTime().UnixNano(), fi.Size())
	key := fileCacheKey(real, fi, rest)
	if v, ok := h.cache.get(key); ok {
		return v.body, etag, nil
	}
	b, err := os.ReadFile(real)
	if err != nil {
		return nil, "", err
	}
	b = rewriteFor(contentType(real), b, depthPrefix(rest), 0)
	h.cache.put(&cached{key: key, status: 200, body: b, stored: time.Now()})
	return b, etag, nil
}

func fileCacheKey(real string, fi os.FileInfo, rest string) string {
	return fmt.Sprintf("f\x00%s\x00%d\x00%d\x00%d", real, fi.ModTime().UnixNano(), fi.Size(), strings.Count(strings.TrimPrefix(rest, "/"), "/"))
}

// ---- rewriting: a root-relative URL ("/app.js") means the capability's root

var (
	attrDQ    = regexp.MustCompile(`(?i)(\s(?:src|href|action|poster|formaction)\s*=\s*")/([^/"][^"]*)?"`)
	attrSQ    = regexp.MustCompile(`(?i)(\s(?:src|href|action|poster|formaction)\s*=\s*')/([^/'][^']*)?'`)
	cssURL    = regexp.MustCompile(`(?i)url\(\s*(["']?)/([^/)"'][^)"']*)`)
	headOpen  = regexp.MustCompile(`(?i)<head(\s[^>]*)?>`)
	htmlOpen  = regexp.MustCompile(`(?i)<html(\s[^>]*)?>`)
	importMap = regexp.MustCompile(`(?i)<script[^>]*type\s*=\s*["']?importmap`)
)

// rewriteFor rewrites an HTML or CSS body for a resource at depth pre, of
// a capability for port (0: a folder's).
func rewriteFor(ct string, b []byte, pre string, port int) []byte {
	switch {
	case strings.HasPrefix(ct, "text/html"):
		return rewriteHTML(b, pre, port)
	case strings.HasPrefix(ct, "text/css"):
		return cssURL.ReplaceAll(b, []byte("url(${1}"+pre+"${2}"))
	}
	return b
}

// previewShim runs first in a preview's page: the URLs its scripts make at
// run time (fetch, XMLHttpRequest, WebSocket, EventSource) that are
// root-relative ("/api/x"), or name the port's own origin
// (http://localhost:PORT/…), go under the capability's root instead of the
// gateway's. The page's own code: it grants nothing the page lacks.
const previewShim = `<script>(()=>{const R=new URL(%s,location.href).href,P=%d;` +
	`const fix=u=>{if(typeof u!=="string")return u;if(/^\/(?!\/)/.test(u))return R+u.slice(1);` +
	`const m=P&&u.match(/^(https?|wss?):\/\/(?:localhost|127\.0\.0\.1|\[::1\]|0\.0\.0\.0):(\d+)(\/[^]*)?$/);` +
	`if(m&&+m[2]===P){const r=R+(m[3]||"/").slice(1);return m[1][0]==="w"?r.replace(/^http/,"ws"):r}return u};` +
	`const F=window.fetch;window.fetch=function(i,o){return F.call(this,typeof i==="string"?fix(i):i instanceof URL?fix(i.href):i,o)};` +
	`const X=XMLHttpRequest.prototype.open;XMLHttpRequest.prototype.open=function(m,u,...a){return X.call(this,m,fix(String(u)),...a)};` +
	`const W=window.WebSocket;if(W){const S=function(u,p){u=String(u);if(/^\/(?!\/)/.test(u))u=R.replace(/^http/,"ws")+u.slice(1);return new W(fix(u),p)};` +
	`S.prototype=W.prototype;Object.assign(S,{CONNECTING:0,OPEN:1,CLOSING:2,CLOSED:3});window.WebSocket=S}` +
	`const E=window.EventSource;if(E){const S=function(u,o){return new E(fix(String(u)),o)};S.prototype=E.prototype;window.EventSource=S}` +
	`})()</script>`

// rewriteHTML makes an HTML page's root-relative URLs relative to its
// capability's root (pre), in its attributes and CSS, and adds an import
// map so a module's root-relative imports land there too ("/" maps to the
// root; the root to itself, so what is already under it is left alone),
// and previewShim for the URLs its scripts make.
func rewriteHTML(b []byte, pre string, port int) []byte {
	b = attrDQ.ReplaceAll(b, []byte(`${1}`+pre+`${2}"`))
	b = attrSQ.ReplaceAll(b, []byte(`${1}`+pre+`${2}'`))
	b = cssURL.ReplaceAll(b, []byte("url(${1}"+pre+"${2}"))
	q, _ := json.Marshal(pre)
	tag := []byte(fmt.Sprintf(previewShim, q, port))
	if !importMap.Match(b) {
		m, _ := json.Marshal(map[string]any{"imports": map[string]string{"/": pre, pre: pre}})
		tag = append([]byte(`<script type="importmap">`+string(m)+`</script>`), tag...)
	}
	for _, re := range []*regexp.Regexp{headOpen, htmlOpen} {
		if loc := re.FindIndex(b); loc != nil {
			return append(append(append([]byte{}, b[:loc[1]]...), tag...), b[loc[1]:]...)
		}
	}
	return append(tag, b...)
}

// ---- the loopback proxy

func (h *previewHub) serveProxy(w http.ResponseWriter, r *http.Request, c *previewCap, rest string) {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		h.ws.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), previewCtx{}, previewReq{port: c.port, rest: rest})))
		return
	}
	u := loopbackURL(c.port, rest, r.URL.RawQuery)
	out, err := http.NewRequestWithContext(r.Context(), r.Method, u.String(), r.Body)
	if err != nil {
		previewHeaders(w.Header())
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out.Header = r.Header.Clone()
	outHeaders(out.Header, c.port)
	for _, k := range []string{"Connection", "Keep-Alive", "Te", "Trailer", "Transfer-Encoding", "Upgrade", "Proxy-Connection"} {
		out.Header.Del(k)
	}
	out.ContentLength = r.ContentLength
	pre := depthPrefix(rest)
	key := fmt.Sprintf("p\x00%d\x00%s?%s", c.port, rest, r.URL.RawQuery)
	cacheable := r.Method == http.MethodGet && r.Header.Get("Range") == ""
	var kept *cached
	if cacheable {
		out.Header.Del("If-None-Match")
		out.Header.Del("If-Modified-Since")
		if v, ok := h.cache.get(key); ok {
			if v.maxAge > 0 && time.Since(v.stored) < v.maxAge {
				serveCached(w, r, v)
				return
			}
			kept = v
			if e := v.header.Get("ETag"); e != "" {
				out.Header.Set("If-None-Match", e)
			}
			if lm := v.header.Get("Last-Modified"); lm != "" {
				out.Header.Set("If-Modified-Since", lm)
			}
		}
	}
	res, err := h.tr.RoundTrip(out)
	if err != nil {
		previewHeaders(w.Header())
		http.Error(w, fmt.Sprintf("localhost:%d did not answer: %s", c.port, scrub(err)), http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	if kept != nil && res.StatusCode == http.StatusNotModified {
		kept.stored = time.Now()
		serveCached(w, r, kept)
		return
	}
	hd := w.Header()
	for k, vs := range res.Header {
		switch http.CanonicalHeaderKey(k) {
		case "Connection", "Keep-Alive", "Transfer-Encoding", "Trailer", "Upgrade", "Proxy-Authenticate":
			continue
		}
		hd[k] = vs
	}
	previewHeaders(hd)
	if loc := res.Header.Get("Location"); loc != "" {
		hd.Set("Location", relocate(loc, c.port, pre))
	}
	ct := res.Header.Get("Content-Type")
	rewrite := strings.HasPrefix(ct, "text/html") || strings.HasPrefix(ct, "text/css")
	maxAge, store := cachePolicy(res)
	store = store && cacheable && res.StatusCode == 200
	if !store {
		h.cache.drop(key)
	}
	if !rewrite && !store {
		hd.Del("Content-Length")
		if res.ContentLength >= 0 {
			hd.Set("Content-Length", strconv.FormatInt(res.ContentLength, 10))
		}
		w.WriteHeader(res.StatusCode)
		flushCopy(w, res.Body)
		return
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, previewMaxBody+1))
	if err != nil {
		http.Error(w, "reading the answer: "+err.Error(), http.StatusBadGateway)
		return
	}
	if len(b) > previewMaxBody { // too big to rewrite or keep: what was read, then the rest
		hd.Del("Content-Length")
		w.WriteHeader(res.StatusCode)
		_, _ = w.Write(b)
		flushCopy(w, res.Body)
		return
	}
	if rewrite {
		b = rewriteFor(ct, b, pre, c.port)
	}
	if store {
		keep := http.Header{}
		for _, k := range []string{"Content-Type", "ETag", "Last-Modified", "Cache-Control", "Content-Language"} {
			if v := res.Header.Get(k); v != "" {
				keep.Set(k, v)
			}
		}
		v := &cached{key: key, status: 200, header: keep, body: b, stored: time.Now(), maxAge: maxAge}
		h.cache.put(v)
		if inm := r.Header.Get("If-None-Match"); inm != "" && inm == keep.Get("ETag") {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	hd.Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(res.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = w.Write(b)
	}
}

// cachePolicy is how long an answer is fresh and whether it may be kept:
// not with no-store or a Vary beyond Accept-Encoding, and only with a
// validator to ask again with or a max-age.
func cachePolicy(res *http.Response) (time.Duration, bool) {
	cc := strings.ToLower(res.Header.Get("Cache-Control"))
	if strings.Contains(cc, "no-store") {
		return 0, false
	}
	if v := res.Header.Get("Vary"); v != "" && !strings.EqualFold(strings.TrimSpace(v), "Accept-Encoding") {
		return 0, false
	}
	var maxAge time.Duration
	if !strings.Contains(cc, "no-cache") {
		for _, d := range strings.Split(cc, ",") {
			if n, ok := strings.CutPrefix(strings.TrimSpace(d), "max-age="); ok {
				if s, err := strconv.Atoi(n); err == nil && s > 0 {
					maxAge = time.Duration(s) * time.Second
				}
			}
		}
	}
	return maxAge, maxAge > 0 || res.Header.Get("ETag") != "" || res.Header.Get("Last-Modified") != ""
}

func serveCached(w http.ResponseWriter, r *http.Request, v *cached) {
	hd := w.Header()
	for k, vs := range v.header {
		hd[k] = vs
	}
	previewHeaders(hd)
	hd.Set("X-Dun-Preview-Cache", "hit")
	if inm := r.Header.Get("If-None-Match"); inm != "" && inm == v.header.Get("ETag") {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	hd.Set("Content-Length", strconv.Itoa(len(v.body)))
	w.WriteHeader(v.status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(v.body)
	}
}

// relocate is a redirect's Location as the preview's: one to the port's own
// origin or root-relative goes under the capability.
func relocate(loc string, port int, pre string) string {
	u, err := url.Parse(loc)
	if err != nil {
		return loc
	}
	if u.IsAbs() {
		if !isLoopbackHost(u.Hostname()) || portOf(u) != port {
			return loc // elsewhere: a new tab's business
		}
	} else if !strings.HasPrefix(u.Path, "/") {
		return loc
	}
	out := pre + strings.TrimPrefix(u.Path, "/")
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		out += "#" + u.Fragment
	}
	return out
}

func flushCopy(w http.ResponseWriter, r io.Reader) {
	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			_ = rc.Flush()
		}
		if err != nil {
			return
		}
	}
}

// portGet is a GET of rel on the port, through the cache, for a bundle.
func (h *previewHub) portGet(ctx context.Context, port int, rel string) ([]byte, string, error) {
	u, err := url.Parse(rel)
	if err != nil {
		return nil, "", err
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "/"+strings.TrimPrefix(u.Path, "/"), nil)
	req.URL.RawQuery = u.RawQuery
	rec := &memWriter{h: http.Header{}}
	h.serveProxy(rec, req, &previewCap{kind: "port", port: port}, strings.TrimPrefix(u.Path, "/"))
	if rec.code != 0 && rec.code != 200 {
		return nil, "", fmt.Errorf("%s: %d", rel, rec.code)
	}
	return rec.b.Bytes(), rec.h.Get("Content-Type"), nil
}

type memWriter struct {
	h    http.Header
	code int
	b    bytes.Buffer
}

func (m *memWriter) Header() http.Header { return m.h }
func (m *memWriter) WriteHeader(c int) {
	if m.code == 0 {
		m.code = c
	}
}
func (m *memWriter) Write(p []byte) (int, error) {
	if m.code == 0 {
		m.code = 200
	}
	if m.b.Len()+len(p) > previewMaxBody {
		return 0, errPreviewTooLarge
	}
	return m.b.Write(p)
}
func (m *memWriter) Flush() {}

// ---- resolve: can this host serve what the desk found, and what is it

// isLoopbackHost reports whether a URL's host names this machine's loopback
// as written: localhost (and *.localhost), 127.0.0.0/8, ::1, 0.0.0.0 (a
// server "listening on 0.0.0.0" is reached on loopback).
func isLoopbackHost(h string) bool {
	h = strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || h == "0.0.0.0" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func portOf(u *url.URL) int {
	if p := u.Port(); p != "" {
		n, _ := strconv.Atoi(p)
		return n
	}
	if u.Scheme == "https" {
		return 443
	}
	return 80
}

// RefAnswer is one answer of POST /resolve.
type RefAnswer struct {
	OK   bool   `json:"ok"`
	Kind string `json:"kind,omitempty"` // image, html, text, dir, other; app (a loopback port)
	Path string `json:"path,omitempty"` // resolved, absolute
	Size int64  `json:"size,omitempty"`
	// Mtime is the file's, in ms since the epoch.
	Mtime int64 `json:"mtime,omitempty"`
	Port  int   `json:"port,omitempty"`
	// URLPath is the loopback URL's path and query.
	URLPath string `json:"urlPath,omitempty"`
	// Proxied: a preview of it is open here; Cached: the cache holds it.
	Proxied bool   `json:"proxied,omitempty"`
	Cached  bool   `json:"cached,omitempty"`
	Why     string `json:"why,omitempty"` // when not ok
}

var (
	textExt  = regexp.MustCompile(`(?i)\.(txt|md|markdown|rst|log|csv|tsv|json|jsonl|ya?ml|toml|ini|cfg|conf|env|xml|go|mod|sum|rs|py|rb|js|mjs|cjs|jsx|ts|tsx|css|scss|less|sh|bash|zsh|fish|c|h|cc|cpp|hpp|java|kt|kts|swift|m|php|pl|lua|sql|graphql|proto|vue|svelte|astro|tf|nix|dockerfile|makefile|gradle|diff|patch)$`)
	imageExt = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|svg|avif|bmp)$`)
	htmlExt  = regexp.MustCompile(`(?i)\.html?$`)
)

func (s *Server) serveResolve(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST", http.StatusMethodNotAllowed)
		return
	}
	var req resolveArgs
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, 200, refAnswers{s.resolveRefs(r.Context(), req)})
}

// resolveArgs is POST /resolve's body and the mutation resolveRefs': the
// session's folder, and the links (a path, or a loopback URL).
type resolveArgs struct {
	Cwd   string    `json:"cwd,omitempty"`
	Items []refItem `json:"items"`
}

type refItem struct {
	Path string `json:"path,omitempty"`
	URL  string `json:"url,omitempty"`
}

// refAnswers is POST /resolve's answer: one per item, in order.
type refAnswers struct {
	Items []RefAnswer `json:"items"`
}

// resolveRefs resolves each link (at most resolveMaxItems): what it is,
// and a preview of it opened here when one can be. It opens previews, so
// its op is a mutation.
func (s *Server) resolveRefs(ctx context.Context, req resolveArgs) []RefAnswer {
	if len(req.Items) > resolveMaxItems {
		req.Items = req.Items[:resolveMaxItems]
	}
	out := make([]RefAnswer, len(req.Items))
	ports := map[int]bool{} // listening, asked once per request
	var wg sync.WaitGroup
	var pmu sync.Mutex
	for i, it := range req.Items {
		if it.URL != "" {
			u, err := url.Parse(it.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !isLoopbackHost(u.Hostname()) {
				out[i] = RefAnswer{Why: "not a loopback URL"}
				continue
			}
			if u.Scheme == "https" {
				out[i] = RefAnswer{Why: "https on loopback is not proxied"}
				continue
			}
			port := portOf(u)
			p := u.EscapedPath()
			if p == "" {
				p = "/"
			}
			if u.RawQuery != "" {
				p += "?" + u.RawQuery
			}
			out[i] = RefAnswer{Kind: "app", Port: port, URLPath: p}
			wg.Add(1)
			go func() {
				defer wg.Done()
				pmu.Lock()
				up, asked := ports[port]
				pmu.Unlock()
				if !asked {
					ctx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
					c, err := dialLoopback(ctx, port)
					cancel()
					up = err == nil
					if c != nil {
						c.Close()
					}
					pmu.Lock()
					ports[port] = up
					pmu.Unlock()
				}
				o := &out[i]
				o.OK = up
				if !up {
					o.Why = fmt.Sprintf("nothing listens on port %d", port)
					return
				}
				o.Proxied = s.previews.open("port", "", port)
				rest, q, _ := strings.Cut(strings.TrimPrefix(p, "/"), "?")
				o.Cached = s.previews.cache.has(fmt.Sprintf("p\x00%d\x00%s?%s", port, rest, q))
			}()
			continue
		}
		out[i] = s.resolvePath(it.Path, req.Cwd)
	}
	wg.Wait()
	return out
}

func (s *Server) resolvePath(p, cwd string) RefAnswer {
	if p == "" || strings.ContainsRune(p, 0) {
		return RefAnswer{Why: "no path"}
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, rest)
		}
	}
	if !filepath.IsAbs(p) {
		if !filepath.IsAbs(cwd) {
			return RefAnswer{Why: "a relative path and no session folder"}
		}
		p = filepath.Join(cwd, p)
	}
	p = filepath.Clean(p)
	fi, err := os.Stat(p)
	if err != nil {
		return RefAnswer{Path: p, Why: "not found"}
	}
	real, err := s.previewConfine(p)
	if err != nil {
		return RefAnswer{Path: p, Why: "outside the session's folders and dun's output"}
	}
	o := RefAnswer{OK: true, Path: p, Size: fi.Size(), Mtime: fi.ModTime().UnixMilli()}
	_, rootErr := confine(p, s.personRoots()) // what the editor and the files window open
	switch {
	case fi.IsDir():
		o.Kind = "dir"
	case imageExt.MatchString(p) && fi.Size() <= maxImage && imageType(real, head(real, 4096)) != "":
		o.Kind = "image"
	case htmlExt.MatchString(p):
		o.Kind = "html"
		o.Proxied = s.previews.open("file", filepath.Dir(real), 0)
		o.Cached = s.previews.cache.has(fileCacheKey(real, fi, ""))
	case fi.Size() <= maxFile && (textExt.MatchString(p) || isText(head(real, 8000))):
		o.Kind = "text"
	default:
		o.Kind = "other"
	}
	if rootErr != nil && o.Kind != "image" && o.Kind != "html" {
		return RefAnswer{Path: p, Why: "outside the session's folders"}
	}
	return o
}

func head(p string, n int) []byte {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	b := make([]byte, n)
	k, _ := io.ReadFull(f, b)
	return b[:k]
}

// ---- bundles: the hostless app's previews (bundle.go has the inliner)

func (h *previewHub) serveBundle(w http.ResponseWriter, r *http.Request, c *previewCap, rest string, get func(rel string) ([]byte, string, error)) {
	previewHeaders(w.Header())
	if rest == "" || strings.HasSuffix(rest, "/") {
		rest += "index.html"
	}
	b, ct, err := get(rest)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if !strings.HasPrefix(ct, "text/html") {
		http.Error(w, "only a page is bundled", http.StatusUnsupportedMediaType)
		return
	}
	out := inline(b, rest, get)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(out)
}
