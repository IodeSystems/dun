// Package relay is dun-acp's hostless mode's relay (docs/relay.md): WebSocket
// mailboxes. A host dials out and claims its mailbox by signing a fresh
// challenge with its Ed25519 key; devices connect to the mailbox by its id;
// the relay forwards opaque frames between them. It also matches the two
// sides of a pairing by a short code's nameplate (pair.go). It holds no
// keys and sees no content: every frame it forwards is a Noise message (or
// a pairing message under a PAKE key), and it logs connections, never
// frames.
package relay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/sysorigin"
)

// Host link frames, binary: op (1 byte), channel (4, big-endian), payload.
const (
	OpOpen  = 1 // relay → host: a device connected on this channel
	OpData  = 2 // either way: a frame for the channel's other end
	OpClose = 3 // either way: the channel is gone
)

const linkHeader = 5

// MaxFrame bounds one forwarded frame: a Noise message is at most 65535
// bytes.
const MaxFrame = 65535

// ClaimLabel is what a host signs, before the relay's nonce, to claim its
// mailbox.
const ClaimLabel = "dun-relay-claim-v1\n"

var (
	pingEvery = 25 * time.Second
	readWait  = 60 * time.Second
	// deviceQueue: frames a device may fall behind before it is dropped (it
	// reconnects and its session resumes).
	deviceQueue = 512
	// hostQueue: frames the host may fall behind.
	hostQueue = 4096
	// maxChannels: devices on one mailbox at once.
	maxChannels = 256
	// maxMailboxes: hosts on the relay at once.
	maxMailboxes = 10000
)

//go:embed install.sh
var installScript []byte

// Server is the relay.
type Server struct {
	// pingEvery: how often each WebSocket is pinged (0: the package's
	// pingEvery); a test sets it on its own server.
	pingEvery time.Duration
	// PlateTTL is how long a pairing code waits for its other side (0:
	// five minutes); a test sets it on its own server.
	PlateTTL time.Duration
	// Logf logs connections (never frames).
	Logf func(string, ...any)
	// Origins a browser page may connect from, beside the relay's own.
	Origins []string
	// TrustProxies are the proxies in front (--trust-proxy) whose
	// X-Forwarded-For names a pairing wait's address; none: the peer's.
	TrustProxies []netip.Prefix
	// PublicURL is where people reach the app and relay
	// (https://dun.example.org); "" derives it from each request (its
	// Host, and X-Forwarded-Proto / X-Forwarded-Host / Forwarded from a
	// proxy in front). Nothing in the relay names a fixed domain: anyone
	// self-hosts it at theirs (docs/relay.md "Self-hosting").
	PublicURL string
	// MetricsToken guards /metrics (Authorization: Bearer); "" turns
	// /metrics off.
	MetricsToken string
	// Version is the serving dun-acp's version and Release whether it is a
	// signed release's build; /relay/info reports both, and the app shows
	// them ("development build" when Release is false).
	Version string
	Release bool
	// Latest is the newest signed release's dun-acp ("" not known), from
	// the app's release check (update.Checker): /relay/info reports it
	// beside Version, and the System dialog shows both. nil: none.
	Latest func() string
	// ReleaseKeys are the minisign public key lines (base64) a release
	// manifest must be signed with: the binary's own pinned keys. /install.sh
	// carries them, and checks the manifest's signature with them before it
	// installs anything (docs/relay.md "Updating").
	ReleaseKeys []string
	// STUN are the STUN servers devices and hosts should use for the
	// direct path over WebRTC (docs/relay.md "As built (direct: WebRTC)"),
	// as /relay/info reports them; STUNPort, when STUN is empty, reports
	// stun:<the public URL's host>:<port> (the relay's own responder,
	// serve --stun-addr). Neither: none, host candidates only.
	STUN     []string
	STUNPort int
	// InviteKeys are the operator's invite keys (EnableInvites): with any,
	// the relay is invite-only.
	InviteKeys []ed25519.PublicKey
	// Resolver checks an email's domain takes mail (MX, else A/AAAA);
	// nil is net.DefaultResolver (tests inject one).
	Resolver Resolver

	adm    *admissions
	mailer Mailer
	now    func() time.Time

	mu    sync.Mutex
	hosts map[string]*hostLink
	pairs *plates
	// seen: per mailbox, since when its host is connected, or when it
	// last was (remove.go's /relay/seen). In memory only: started says
	// since when the relay knows.
	seen    map[string]seenRec
	started time.Time

	m metrics
}

// metrics are the relay's counters: connections and bytes, never who
// talks to whom or what.
type metrics struct {
	hostClaims, hostClaimsBad, deviceConns, deviceRefused atomic.Int64
	bytesToHost, bytesToDevice                            atomic.Int64
	plates, platesClaimed, platesUnknown, platesExpired   atomic.Int64

	lmu     sync.Mutex
	labeled map[string]int64 // "name\x00label\x00value" → count
}

// count adds one to a counter with one label (label "" for none).
func (m *metrics) count(name, label, value string) {
	m.lmu.Lock()
	defer m.lmu.Unlock()
	if m.labeled == nil {
		m.labeled = map[string]int64{}
	}
	m.labeled[name+"\x00"+label+"\x00"+value]++
}

// labeledHelp: the labeled counters, always shown (at 0 until counted).
var labeledHelp = []struct{ name, label, help string }{
	{"dun_relay_invites_redeemed_total", "", "Invites redeemed: systems admitted."},
	{"dun_relay_invites_refused_total", "reason", "Invite redemptions refused, by reason."},
	{"dun_relay_vouches_total", "", "Members admitted by a member of their system."},
	{"dun_relay_vouches_refused_total", "reason", "Vouches refused, by reason."},
	{"dun_relay_not_admitted_total", "at", "Requests refused because the system is not admitted (host, device, pair, vouch)."},
	{"dun_relay_members_dropped_total", "", "Members their system removed (a host or device dropped)."},
	{"dun_relay_removed_refused_total", "at", "Claims and connections refused because the system removed the host (host, device)."},
	{"dun_relay_revocations_total", "kind", "Revocations applied (system, invite, user)."},
	{"dun_relay_users_bound_total", "how", "Systems bound to a user (invite, operator, verified)."},
	{"dun_relay_operator_refused_total", "reason", "Operator statements (user set, listing) refused, by reason."},
	{"dun_relay_email_codes_total", "result", "Confirmation codes mailed (sent, failed)."},
	{"dun_relay_email_refused_total", "reason", "Email registrations and confirmations refused, by reason."},
}

// New makes a relay.
func New(logf func(string, ...any)) *Server {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return &Server{Logf: logf, hosts: map[string]*hostLink{}, pairs: newPlates(), now: time.Now, seen: map[string]seenRec{}, started: time.Now()}
}

// EnableInvites makes the relay invite-only: only systems admitted by an
// invite signed with one of keys use it. Its admissions are kept in
// stateDir (AdmitFile), so they last across restarts.
func (s *Server) EnableInvites(keys []ed25519.PublicKey, stateDir string) error {
	if len(keys) == 0 {
		return errors.New("no invite keys")
	}
	a, err := openAdmissions(stateDir)
	if err != nil {
		return err
	}
	s.InviteKeys, s.adm = keys, a
	return nil
}

// SetMailer sets what sends confirmation codes to self-registered users
// (docs/relay.md "Users"); without one, an invite that names no user
// cannot be redeemed. The log mailer is refused unless dev.
func (s *Server) SetMailer(m Mailer, dev bool) error {
	if _, ok := m.(LogMailer); ok && !dev {
		return errDevMailer
	}
	s.mailer = m
	return nil
}

// InviteOnly reports whether the relay admits only invited systems.
func (s *Server) InviteOnly() bool { return s.adm != nil }

// SetClock replaces the relay's clock (tests).
func (s *Server) SetClock(now func() time.Time) {
	s.now = now
	s.started = now()
}

// ServeHTTP serves /relay/info, /relay/host, /relay/dev/<mailbox>,
// /relay/pair and /install.sh.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/relay/info":
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		info := map[string]any{"relay": 1, "hostless": true, "public": s.Public(r), "version": s.Version, "release": s.Release, "invite": s.InviteOnly(),
			"pair_for": true, "system_origin": systemOrigin(s.Public(r))}
		if s.Latest != nil {
			if v := s.Latest(); v != "" {
				info["latest"] = v
			}
		}
		if st := s.stunURLs(r); len(st) > 0 {
			info["stun"] = st
		}
		_ = json.NewEncoder(w).Encode(info)
	case r.URL.Path == "/healthz":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok\n"))
	case r.URL.Path == "/metrics":
		s.serveMetrics(w, r)
	case r.URL.Path == "/relay/host":
		s.serveHost(w, r)
	case strings.HasPrefix(r.URL.Path, "/relay/dev/"):
		s.serveDevice(w, r, strings.TrimPrefix(r.URL.Path, "/relay/dev/"))
	case r.URL.Path == "/relay/pair":
		s.servePair(w, r)
	case r.URL.Path == "/relay/redeem":
		s.serveRedeem(w, r)
	case r.URL.Path == "/relay/vouch":
		s.serveVouch(w, r)
	case r.URL.Path == "/relay/drop":
		s.serveDrop(w, r)
	case r.URL.Path == "/relay/seen":
		s.serveSeen(w, r)
	case r.URL.Path == "/relay/revoke":
		s.serveRevoke(w, r)
	case r.URL.Path == "/relay/admitted":
		s.serveAdmitted(w, r)
	case r.URL.Path == "/relay/verify":
		s.serveVerify(w, r)
	case r.URL.Path == "/relay/user":
		s.serveUserSet(w, r)
	case r.URL.Path == "/relay/systems":
		s.serveSystems(w, r)
	case r.URL.Path == "/install.sh":
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(InstallScript(s.ReleaseKeys))
	default:
		http.NotFound(w, r)
	}
}

// Handles reports whether path is the relay's.
func Handles(path string) bool {
	return strings.HasPrefix(path, "/relay/") || path == "/install.sh" || path == "/healthz" || path == "/metrics"
}

// stunURLs are the STUN servers /relay/info reports.
func (s *Server) stunURLs(r *http.Request) []string {
	if len(s.STUN) > 0 {
		return s.STUN
	}
	if s.STUNPort <= 0 {
		return nil
	}
	u, err := url.Parse(s.Public(r))
	if err != nil || u.Hostname() == "" {
		return nil
	}
	return []string{"stun:" + net.JoinHostPort(u.Hostname(), strconv.Itoa(s.STUNPort))}
}

// Public is the app's public URL: PublicURL, else what r says it reached
// (through a proxy: X-Forwarded-Proto and X-Forwarded-Host, or RFC 7239's
// Forwarded). The desk shows it in the install line, so a code always
// travels with its relay.
func (s *Server) Public(r *http.Request) string {
	if s.PublicURL != "" {
		return strings.TrimRight(s.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if p, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ","); strings.TrimSpace(p) != "" {
		scheme = strings.ToLower(strings.TrimSpace(p))
	}
	if h, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Host"), ","); strings.TrimSpace(h) != "" {
		host = strings.TrimSpace(h)
	}
	first, _, _ := strings.Cut(r.Header.Get("Forwarded"), ",")
	for _, kv := range strings.Split(first, ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(kv), "=")
		v = strings.Trim(v, `"`)
		switch strings.ToLower(k) {
		case "proto":
			scheme = strings.ToLower(v)
		case "host":
			host = v
		}
	}
	if scheme != "https" {
		scheme = "http"
	}
	return scheme + "://" + host
}

func (s *Server) serveMetrics(w http.ResponseWriter, r *http.Request) {
	if s.MetricsToken == "" {
		http.NotFound(w, r)
		return
	}
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(got), []byte(s.MetricsToken)) != 1 {
		http.Error(w, "a bearer token is required", http.StatusUnauthorized)
		return
	}
	s.mu.Lock()
	hosts := len(s.hosts)
	devices := 0
	for _, h := range s.hosts {
		h.mu.Lock()
		devices += len(h.chans)
		h.mu.Unlock()
	}
	s.mu.Unlock()
	open := s.pairs.waiting()
	inviteOnly, admittedN, revokedN := 0, 0, 0
	if s.adm != nil {
		inviteOnly = 1
		admittedN, revokedN = s.adm.counts()
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	m := &s.m
	for _, l := range []struct {
		name, kind, help string
		v                int64
	}{
		{"dun_relay_invite_only", "gauge", "1 when the relay admits only invited systems.", int64(inviteOnly)},
		{"dun_relay_systems_admitted", "gauge", "Systems admitted by an invite and not revoked.", int64(admittedN)},
		{"dun_relay_systems_revoked", "gauge", "Systems whose admission was revoked.", int64(revokedN)},
		{"dun_relay_hosts_connected", "gauge", "Hosts on the relay now.", int64(hosts)},
		{"dun_relay_devices_connected", "gauge", "Device channels open now.", int64(devices)},
		{"dun_relay_nameplates_open", "gauge", "Pairing codes waiting now.", int64(open)},
		{"dun_relay_host_claims_total", "counter", "Mailbox claims that verified.", m.hostClaims.Load()},
		{"dun_relay_host_claims_bad_total", "counter", "Mailbox claims that did not verify.", m.hostClaimsBad.Load()},
		{"dun_relay_device_connections_total", "counter", "Device connections to a connected host.", m.deviceConns.Load()},
		{"dun_relay_device_refused_total", "counter", "Device connections refused (host offline, too many).", m.deviceRefused.Load()},
		{"dun_relay_bytes_to_host_total", "counter", "Bytes relayed from devices to hosts.", m.bytesToHost.Load()},
		{"dun_relay_bytes_to_device_total", "counter", "Bytes relayed from hosts to devices.", m.bytesToDevice.Load()},
		{"dun_relay_nameplates_total", "counter", "Pairing codes allocated.", m.plates.Load()},
		{"dun_relay_nameplates_claimed_total", "counter", "Pairing codes claimed.", m.platesClaimed.Load()},
		{"dun_relay_nameplates_unknown_total", "counter", "Claims of no such code.", m.platesUnknown.Load()},
		{"dun_relay_nameplates_expired_total", "counter", "Pairing codes that expired unclaimed.", m.platesExpired.Load()},
	} {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s %s\n%s %d\n", l.name, l.help, l.name, l.kind, l.name, l.v)
	}
	m.lmu.Lock()
	defer m.lmu.Unlock()
	for _, l := range labeledHelp {
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", l.name, l.help, l.name)
		var rows []string
		for k, v := range m.labeled {
			name, rest, _ := strings.Cut(k, "\x00")
			label, value, _ := strings.Cut(rest, "\x00")
			if name != l.name {
				continue
			}
			if label == "" {
				rows = append(rows, fmt.Sprintf("%s %d", name, v))
			} else {
				rows = append(rows, fmt.Sprintf("%s{%s=%q} %d", name, label, value, v))
			}
		}
		if len(rows) == 0 && l.label == "" {
			rows = append(rows, l.name+" 0")
		}
		sort.Strings(rows)
		for _, r := range rows {
			fmt.Fprintln(w, r)
		}
	}
}

// keysMark is install.sh's placeholder for the release keys.
const keysMark = "__DUN_RELEASE_KEYS__"

// InstallScript is install.sh with keys (minisign public key lines) in
// place of its placeholder. A line that is not base64 is dropped, so the
// script's single-quoted string cannot be broken out of. With no keys the
// script refuses to download a release (--binary still works).
func InstallScript(keys []string) []byte {
	var ok []string
	for _, k := range keys {
		k = strings.TrimSpace(k)
		if k != "" && strings.Trim(k, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=") == "" {
			ok = append(ok, k)
		}
	}
	return bytes.Replace(installScript, []byte(keysMark), []byte(strings.Join(ok, " ")), 1)
}

// systemOrigin is the origin a system's desk has on this app
// (docs/relay.md "One origin per system"), {label} standing for the
// system's label: the public URL with the label in front of its host.
func systemOrigin(public string) string {
	scheme, host, ok := strings.Cut(public, "://")
	if !ok {
		return ""
	}
	return scheme + "://{label}." + host
}

// originOK refuses a page from another site (a page anywhere could
// otherwise use a visitor's browser to take nameplates); a client that is
// not a browser sends no Origin. A system's own origin on this app
// (<label>.<the app's host>) is the app's too.
func (s *Server) originOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	host := u.Host
	if _, base, ok := sysorigin.Split(u.Host); ok {
		host = base
		if _, port, err := net.SplitHostPort(u.Host); err == nil {
			host = net.JoinHostPort(base, port)
		}
		if strings.EqualFold(u.Host, r.Host) {
			return true
		}
	}
	if strings.EqualFold(host, r.Host) {
		return true
	}
	if p, err := url.Parse(s.Public(r)); err == nil && strings.EqualFold(host, p.Host) {
		return true
	}
	for _, a := range s.Origins {
		if strings.EqualFold(strings.TrimRight(a, "/"), o) {
			return true
		}
	}
	return false
}

func (s *Server) upgrade(w http.ResponseWriter, r *http.Request) (*websocket.Conn, bool) {
	if !s.originOK(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return nil, false
	}
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }} // checked above
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return nil, false
	}
	return ws, true
}

func (s *Server) pingInterval() time.Duration {
	if s.pingEvery > 0 {
		return s.pingEvery
	}
	return pingEvery
}

// keepAlive pings ws every interval and extends its read deadline on each
// pong; it returns when done closes.
func keepAlive(ws *websocket.Conn, wmu *sync.Mutex, done <-chan struct{}, every time.Duration) {
	_ = ws.SetReadDeadline(time.Now().Add(readWait))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(readWait)) })
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				wmu.Lock()
				err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second))
				wmu.Unlock()
				if err != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()
}

// hostLink is a host's connection: its devices are channels on it.
type hostLink struct {
	s       *Server
	mailbox string
	ws      *websocket.Conn
	wmu     sync.Mutex
	out     chan []byte
	done    chan struct{}
	once    sync.Once

	mu    sync.Mutex
	chans map[uint32]*devLink
	next  uint32
}

// closeWith tells the host why, then drops it.
func (h *hostLink) closeWith(code int, why string) {
	h.wmu.Lock()
	_ = h.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, why), time.Now().Add(time.Second))
	h.wmu.Unlock()
	h.shut()
}

func (h *hostLink) shut() {
	h.once.Do(func() {
		close(h.done)
		_ = h.ws.Close()
	})
}

func linkFrame(op byte, ch uint32, p []byte) []byte {
	b := make([]byte, linkHeader+len(p))
	b[0] = op
	binary.BigEndian.PutUint32(b[1:], ch)
	copy(b[linkHeader:], p)
	return b
}

// send queues a frame to the host; a host that falls hostQueue behind is
// dropped (it reconnects).
func (h *hostLink) send(b []byte) bool {
	select {
	case <-h.done:
		return false
	case h.out <- b:
		return true
	default:
		h.s.Logf("relay: host %s fell behind; dropping it", short(h.mailbox))
		h.shut()
		return false
	}
}

func (h *hostLink) writer() {
	for {
		select {
		case <-h.done:
			return
		case b := <-h.out:
			h.wmu.Lock()
			_ = h.ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
			err := h.ws.WriteMessage(websocket.BinaryMessage, b)
			h.wmu.Unlock()
			if err != nil {
				h.shut()
				return
			}
		}
	}
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// claim is the host's answer to the challenge.
type claim struct {
	T   string `json:"t"`
	Key string `json:"key"` // base64 Ed25519 public key
	Sig string `json:"sig"` // base64 signature over ClaimLabel + nonce
}

func (s *Server) serveHost(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.upgrade(w, r)
	if !ok {
		return
	}
	ws.SetReadLimit(MaxFrame + linkHeader)
	nonce := make([]byte, 32)
	if _, err := rand.Read(nonce); err != nil {
		_ = ws.Close()
		return
	}
	_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := ws.WriteJSON(map[string]string{"t": "challenge", "nonce": base64.StdEncoding.EncodeToString(nonce)}); err != nil {
		_ = ws.Close()
		return
	}
	_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
	var c claim
	if err := ws.ReadJSON(&c); err != nil || c.T != "claim" {
		_ = ws.Close()
		return
	}
	key, err1 := base64.StdEncoding.DecodeString(c.Key)
	sig, err2 := base64.StdEncoding.DecodeString(c.Sig)
	if err1 != nil || err2 != nil || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize ||
		!ed25519.Verify(ed25519.PublicKey(key), append([]byte(ClaimLabel), nonce...), sig) {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4401, "bad claim"), time.Now().Add(time.Second))
		_ = ws.Close()
		s.m.hostClaimsBad.Add(1)
		s.Logf("relay: a host's claim did not verify")
		return
	}
	mb := acpsys.MailboxID(key)
	if !s.admittedMailbox(mb) {
		// Counted before the host is told, as a device's refusal: the
		// count is in /metrics once the host has its answer.
		if s.removedMailbox(mb) {
			s.m.count("dun_relay_removed_refused_total", "at", "host")
			s.Logf("relay: host %s refused: its system removed it", short(mb))
			closeWS(ws, CloseRemoved, Removed)
			return
		}
		s.m.count("dun_relay_not_admitted_total", "at", "host")
		s.Logf("relay: host %s refused: its system is not admitted", short(mb))
		closeWS(ws, CloseNotAdmitted, NotAdmitted)
		return
	}
	h := &hostLink{s: s, mailbox: mb, ws: ws, out: make(chan []byte, hostQueue), done: make(chan struct{}), chans: map[uint32]*devLink{}}
	s.mu.Lock()
	old := s.hosts[mb]
	if old == nil && len(s.hosts) >= maxMailboxes {
		s.mu.Unlock()
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4503, "relay full"), time.Now().Add(time.Second))
		_ = ws.Close()
		return
	}
	s.hosts[mb] = h
	s.rememberSeenLocked(mb, true)
	s.mu.Unlock()
	if old != nil {
		old.shut() // the host reconnected; its old link is gone
	}
	if !s.admittedMailbox(mb) {
		// Dropped (remove.go) or revoked between the check above and
		// now: those close only the links they find.
		code, why := CloseNotAdmitted, NotAdmitted
		if s.removedMailbox(mb) {
			code, why = CloseRemoved, Removed
		}
		h.closeWith(code, why)
	}
	_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := ws.WriteJSON(map[string]string{"t": "ok", "mailbox": mb}); err != nil {
		h.shut()
	}
	s.m.hostClaims.Add(1)
	s.Logf("relay: host %s connected", short(mb))
	go h.writer()
	keepAlive(ws, &h.wmu, h.done, h.s.pingInterval())
	defer func() {
		h.shut()
		s.mu.Lock()
		if s.hosts[mb] == h {
			delete(s.hosts, mb)
			s.rememberSeenLocked(mb, false)
		}
		s.mu.Unlock()
		h.mu.Lock()
		chans := h.chans
		h.chans = map[uint32]*devLink{}
		h.mu.Unlock()
		for _, d := range chans {
			d.endAfterQueued()
		}
		s.Logf("relay: host %s gone", short(mb))
	}()
	for {
		typ, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		if typ != websocket.BinaryMessage || len(b) < linkHeader {
			return
		}
		ch := binary.BigEndian.Uint32(b[1:])
		h.mu.Lock()
		d := h.chans[ch]
		h.mu.Unlock()
		switch b[0] {
		case OpData:
			if d != nil {
				d.send(b[linkHeader:])
			}
		case OpClose:
			if d != nil {
				d.closeAfterQueued()
			}
		default:
			return
		}
	}
}

// devLink is a device's connection: a channel on its host's link.
type devLink struct {
	h    *hostLink
	ch   uint32
	ws   *websocket.Conn
	wmu  sync.Mutex
	out  chan []byte
	done chan struct{}
	once sync.Once
	// hostGone is closed when the host's link ends: the writer writes the
	// frames queued before it, then drops the device's connection.
	hostGone chan struct{}
	in       atomic.Int64 // bytes, both ways, for the close log line
	outN     atomic.Int64
}

func (d *devLink) shut() {
	d.once.Do(func() {
		close(d.done)
		_ = d.ws.Close()
	})
}

// closeAfterQueued closes the device's connection once the frames queued
// before it are written: the host's last word (a session's close) arrives.
func (d *devLink) closeAfterQueued() {
	select {
	case <-d.done:
	case d.out <- nil:
	default:
		d.shut()
	}
}

// endAfterQueued drops the device's connection once the frames the host
// sent before its link ended are written (its last answer, a session's
// close). No close frame: as when the host's link drops, the device sees
// the connection end (1006) and redials.
func (d *devLink) endAfterQueued() { close(d.hostGone) }

func (d *devLink) send(p []byte) {
	b := append([]byte(nil), p...)
	select {
	case <-d.done:
	case d.out <- b:
	default:
		d.h.s.Logf("relay: a device on %s fell behind; dropping it", short(d.h.mailbox))
		d.shut()
	}
}

func (d *devLink) writer() {
	for {
		select {
		case <-d.done:
			return
		case b := <-d.out:
			if !d.write(b) {
				return
			}
		case <-d.hostGone:
			// The host's reader queued every frame before it closed
			// hostGone: write them, then drop the connection.
			for {
				select {
				case b := <-d.out:
					if !d.write(b) {
						return
					}
					continue
				default:
				}
				break
			}
			d.shut()
			return
		}
	}
}

// write writes one queued frame; nil is the host's close of the channel.
// It reports whether the connection is still open.
func (d *devLink) write(b []byte) bool {
	if b == nil {
		d.wmu.Lock()
		_ = d.ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		d.wmu.Unlock()
		d.shut()
		return false
	}
	d.wmu.Lock()
	_ = d.ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
	err := d.ws.WriteMessage(websocket.BinaryMessage, b)
	d.wmu.Unlock()
	if err != nil {
		d.shut()
		return false
	}
	d.outN.Add(int64(len(b)))
	d.h.s.m.bytesToDevice.Add(int64(len(b)))
	return true
}

// ErrNoHost: the mailbox's host is not connected.
var ErrNoHost = errors.New("relay: the host is not connected")

func (s *Server) serveDevice(w http.ResponseWriter, r *http.Request, mb string) {
	if len(mb) != 32 || strings.Trim(mb, "0123456789abcdef") != "" {
		http.NotFound(w, r)
		return
	}
	if !s.sameSystem(r, mb) {
		s.m.deviceRefused.Add(1)
		s.m.count("dun_relay_other_system_refused_total", "at", "device")
		http.Error(w, "this page is another system's: it may not reach this host", http.StatusForbidden)
		return
	}
	ws, ok := s.upgrade(w, r)
	if !ok {
		return
	}
	ws.SetReadLimit(MaxFrame)
	s.mu.Lock()
	h := s.hosts[mb]
	s.mu.Unlock()
	if !s.admittedMailbox(mb) {
		s.m.deviceRefused.Add(1)
		if s.removedMailbox(mb) {
			// A device that has not seen the removal yet: it syncs.
			s.m.count("dun_relay_removed_refused_total", "at", "device")
			closeWS(ws, CloseRemoved, Removed)
			return
		}
		s.m.count("dun_relay_not_admitted_total", "at", "device")
		closeWS(ws, CloseNotAdmitted, NotAdmitted)
		return
	}
	if h == nil {
		s.m.deviceRefused.Add(1)
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4404, "host offline"), time.Now().Add(time.Second))
		_ = ws.Close()
		return
	}
	d := &devLink{h: h, ws: ws, out: make(chan []byte, deviceQueue), done: make(chan struct{}), hostGone: make(chan struct{})}
	h.mu.Lock()
	if len(h.chans) >= maxChannels {
		h.mu.Unlock()
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4429, "too many devices"), time.Now().Add(time.Second))
		_ = ws.Close()
		return
	}
	h.next++
	d.ch = h.next
	h.chans[d.ch] = d
	h.mu.Unlock()
	if !h.send(linkFrame(OpOpen, d.ch, nil)) {
		d.shut()
	}
	s.m.deviceConns.Add(1)
	s.Logf("relay: device channel %d on %s opened", d.ch, short(mb))
	go d.writer()
	keepAlive(ws, &d.wmu, d.done, d.h.s.pingInterval())
	defer func() {
		d.shut()
		h.mu.Lock()
		if h.chans[d.ch] == d {
			delete(h.chans, d.ch)
		}
		h.mu.Unlock()
		h.send(linkFrame(OpClose, d.ch, nil))
		s.Logf("relay: device channel %d on %s closed (%d bytes in, %d out)", d.ch, short(mb), d.in.Load(), d.outN.Load())
	}()
	go func() {
		<-d.done
		_ = ws.Close()
	}()
	for {
		typ, b, err := ws.ReadMessage()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(readWait))
		if typ != websocket.BinaryMessage {
			return
		}
		d.in.Add(int64(len(b)))
		s.m.bytesToHost.Add(int64(len(b)))
		if !h.send(linkFrame(OpData, d.ch, b)) {
			return
		}
	}
}
