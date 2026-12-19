package hostlink

// The system's calls for the desk (docs/relay.md "The desk's calls"):
// state, History, drafting, proposing and approving a change, passkeys,
// the lock, gossip, and "Prove isolation". Each is a stream a device opens
// inside its tunnel, so the device is the tunnel's authenticated key; a
// host of the system may call /_sys/gossip only.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/isolation"
	"github.com/iodesystems/dun/internal/sysorigin"
	"github.com/iodesystems/dun/internal/tunnel"
	"github.com/iodesystems/dun/internal/webauthn"
)

// lockedPaths are what a locked device may call (the lock is enforced).
var lockedPaths = map[string]bool{"/_sys/challenge": true, "/_sys/unlock": true, "/_sys/lock": true}

// IsolationFile is where a host keeps the canaries planted in it.
const IsolationFile = "isolation-canaries.json"

// maxCanaries bounds a "Prove isolation" check.
const maxCanaries = 16

// status is the HTTP status for an error of the system's calls.
func status(err error) int {
	switch {
	case errors.Is(err, acpsys.ErrNotJoined), errors.Is(err, acpsys.ErrLogMoved), errors.Is(err, acpsys.ErrBehind):
		return http.StatusConflict
	case errors.Is(err, acpsys.ErrOtherSystem), errors.Is(err, acpsys.ErrNotDevice):
		return http.StatusForbidden
	case errors.Is(err, acpsys.ErrTooMany):
		return http.StatusTooManyRequests
	case errors.Is(err, acpsys.ErrNoProposal), errors.Is(err, acpsys.ErrNoChallenge):
		return http.StatusGone
	case errors.Is(err, acpsys.ErrTOTPWrong), errors.Is(err, acpsys.ErrTOTPUsed), errors.Is(err, acpsys.ErrTicket),
		errors.Is(err, acpsys.ErrNoPasskey), errors.Is(err, webauthn.ErrSignature), errors.Is(err, webauthn.ErrChallenge),
		errors.Is(err, webauthn.ErrFlags), errors.Is(err, webauthn.ErrRP), errors.Is(err, webauthn.ErrCounter):
		return http.StatusUnauthorized
	case errors.Is(err, acpsys.ErrWouldNotApply):
		return http.StatusUnprocessableEntity
	}
	return http.StatusBadRequest
}

// serveLogSys serves the log's calls; false when path is none of them.
// reply records what it answers; unrecorded answers without the record
// (an answer carrying the TOTP secret).
func (l *Link) serveLogSys(path, method string, body, peer []byte, reply, unrecorded func(int, any)) bool {
	fail := func(err error) { reply(status(err), map[string]string{"error": err.Error()}) }
	post := method == http.MethodPost
	decode := func(v any) bool {
		if len(body) == 0 {
			body = []byte("{}")
		}
		if err := json.Unmarshal(body, v); err != nil {
			reply(http.StatusBadRequest, map[string]string{"error": err.Error()})
			return false
		}
		return true
	}
	switch {
	case path == "/_sys/state" && method == http.MethodGet:
		v, err := l.Host.View(peer)
		if err != nil {
			fail(err)
			return true
		}
		reply(http.StatusOK, v)
	case path == "/_sys/history" && method == http.MethodGet:
		h, err := l.Host.History(peer)
		if err != nil {
			fail(err)
			return true
		}
		reply(http.StatusOK, map[string]any{"history": h})
	case path == "/_sys/draft" && post:
		var req acpsys.DraftRequest
		if !decode(&req) {
			return true
		}
		l.draft(peer, req, reply, fail)
	case path == "/_sys/revoke" && post:
		var req struct {
			Key []byte `json:"key"`
		}
		if !decode(&req) {
			return true
		}
		l.draft(peer, acpsys.DraftRequest{Op: acpsys.OpRemove, Key: req.Key}, reply, fail)
	case path == "/_sys/rename" && post:
		var req struct {
			Key  []byte `json:"key,omitempty"`
			Name string `json:"name"`
		}
		if !decode(&req) {
			return true
		}
		l.draft(peer, acpsys.DraftRequest{Op: acpsys.OpRename, Key: req.Key, Name: req.Name}, reply, fail)
	case path == "/_sys/propose" && post:
		var req struct {
			Change acpsys.Change `json:"change"`
		}
		if !decode(&req) {
			return true
		}
		p, err := l.Host.Propose(req.Change, peer)
		if err != nil {
			fail(err)
			return true
		}
		reply(http.StatusOK, p)
	case path == "/_sys/approve" && post:
		var req acpsys.ApproveRequest
		if !decode(&req) {
			return true
		}
		l.changing.Add(1)
		a, err := l.Host.Approve(req, peer)
		if err != nil {
			l.changing.Add(-1)
			fail(err)
			return true
		}
		if a.TOTPSecret != nil {
			// Not recorded: it carries the TOTP secret (for a new host's
			// pairing); the record has the rest.
			rec := *a
			rec.TOTPSecret = nil
			b, _ := json.Marshal(rec)
			l.record("sys out "+path, b)
			unrecorded(http.StatusOK, a)
			clear(a.TOTPSecret)
		} else {
			reply(http.StatusOK, a)
		}
		l.changing.Add(-1)
		if !l.Host.Joined() {
			l.leave() // this host approved its own removal: answered first
		}
	case path == "/_sys/challenge" && post:
		var req struct {
			Purpose string `json:"purpose"`
		}
		if !decode(&req) {
			return true
		}
		c, err := l.Host.Challenge(peer, req.Purpose)
		if err != nil {
			fail(err)
			return true
		}
		reply(http.StatusOK, map[string]any{"challenge": c, "rp": l.rpHint()})
	case path == "/_sys/passkey/register" && post:
		var req webauthn.Registration
		if !decode(&req) {
			return true
		}
		d, err := l.Host.RegisterPasskey(peer, req)
		if err != nil {
			fail(err)
			return true
		}
		reply(http.StatusOK, d)
	case path == "/_sys/unlock" && post:
		var req acpsys.UnlockRequest
		if !decode(&req) {
			return true
		}
		u, err := l.Host.Unlock(peer, req)
		if err != nil {
			fail(err)
			return true
		}
		reply(http.StatusOK, u)
	case path == "/_sys/lock" && post:
		if err := l.Host.Lock(peer); err != nil {
			fail(err)
			return true
		}
		reply(http.StatusOK, map[string]bool{"locked": true})
		// Everything but this answer ends: the device opens its tunnel
		// again to unlock.
		if l.Host.LockEnforced() {
			time.AfterFunc(l.leaveGrace(), func() {
				l.srv.CloseWhere(func(p []byte) bool { return string(p) == string(peer) }, errors.New("this device locked"))
			})
		}
	case path == "/_sys/gossip" && post:
		var g acpsys.Gossip
		if !decode(&g) {
			return true
		}
		out, err := l.Host.Exchange(g)
		if err != nil {
			fail(err)
			return true
		}
		reply(http.StatusOK, out)
	case path == "/_sys/isolation/plant" && post:
		c, err := l.plant()
		if err != nil {
			fail(err)
			return true
		}
		reply(http.StatusOK, map[string]string{"canary": c})
	case path == "/_sys/isolation" && post:
		var req struct {
			Canaries []string `json:"canaries"`
		}
		if !decode(&req) {
			return true
		}
		if len(req.Canaries) == 0 || len(req.Canaries) > maxCanaries {
			fail(errors.New("check 1 to 16 canaries"))
			return true
		}
		for _, c := range req.Canaries {
			if !isolation.Valid(c) {
				fail(errors.New("a canary is " + isolation.Prefix + "and 32 hex (what /_sys/isolation/plant gives)"))
				return true
			}
		}
		rep := isolation.Scan(l.Host.Home(), req.Canaries, l.logLines(), nil)
		reply(http.StatusOK, map[string]any{"host": l.Host.Keys.Mailbox(), "system": l.Host.Label(), "report": rep})
	default:
		return false
	}
	return true
}

func (l *Link) draft(peer []byte, req acpsys.DraftRequest, reply func(int, any), fail func(error)) {
	d, err := l.Host.Draft(peer, req)
	if err != nil {
		fail(err)
		return
	}
	reply(http.StatusOK, d)
}

// plant writes a new canary into this host's home and log, and returns
// it.
func (l *Link) plant() (string, error) {
	c := isolation.New()
	p := filepath.Join(l.Host.Home(), IsolationFile)
	var f struct {
		Canaries []string `json:"canaries"`
	}
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &f)
	}
	f.Canaries = append(f.Canaries, c)
	if len(f.Canaries) > 64 {
		f.Canaries = f.Canaries[len(f.Canaries)-64:]
	}
	b, _ := json.Marshal(f)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return "", err
	}
	l.Logf("dun-acp: isolation canary planted: %s", c)
	return c, nil
}

// bases are the app's hosts a system's origin may hang off
// (<label>.<base>): the relay's, the public URL it reports, serve
// --origin's; and, for the ones on this machine, the port with it
// (sysorigin.LocalBase), the gateway's own first: on loopback a passkey
// ceremony's origin is checked port and all.
func (l *Link) bases() []string {
	// Not l.Host.Desk(): bases runs under the host's lock (its WebOrigin);
	// serve gives the link the same URL as Gateway.
	urls := []string{l.Gateway, l.Relay}
	if d := l.directPath(); d != nil {
		d.mu.Lock()
		urls = append(urls, d.public)
		d.mu.Unlock()
	}
	l.mu.Lock()
	urls = append(urls, l.public)
	l.mu.Unlock()
	urls = append(urls, l.Origins...)
	var out []string
	for i, u := range urls {
		if i >= 1 { // the gateway is no app host, only a port
			out = append(out, sysorigin.Base(u))
		}
		if b := sysorigin.LocalBase(u); b != "" {
			out = append(out, b)
		}
	}
	return out
}

// webOrigin is the host's acpsys.Host.WebOrigin.
func (l *Link) webOrigin(origin, label string) (string, error) {
	return sysorigin.WebOrigin(origin, label, l.bases())
}

// rpHint is the relying party ids a passkey of this system may have: the
// desk picks the one its own origin's hostname is.
func (l *Link) rpHint() []string {
	label := l.Host.Label()
	out := []string{label + ".localhost"}
	for _, b := range l.bases() {
		if b != "" && b != "localhost" && !strings.HasPrefix(b, "localhost:") {
			out = append(out, label+"."+b)
		}
	}
	return out
}

func (l *Link) leaveGrace() time.Duration {
	if l.LeaveGrace > 0 {
		return l.LeaveGrace
	}
	return 2 * time.Second
}

// maxLogLines is how many of its log lines a link keeps for a scan.
const maxLogLines = 4096

func (l *Link) keepLog(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	if len(l.lines) > maxLogLines {
		l.lines = append([]string(nil), l.lines[len(l.lines)-maxLogLines/2:]...)
	}
}

func (l *Link) logLines() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

// record hands what crossed this link to Record (the isolation test).
func (l *Link) record(kind string, b []byte) {
	if l.Record != nil {
		l.Record(kind, append([]byte(nil), b...))
	}
}

// refuse answers a stream with an error, recorded.
func (l *Link) refuse(st *tunnel.Stream, code int, err error) {
	b, _ := json.Marshal(map[string]string{"error": err.Error()})
	l.record("refused "+st.Open.Path, b)
	if st.Open.Kind == "ws" {
		_ = st.Head(tunnel.HeadMsg{Status: code})
		st.Reset(1008, err.Error())
		return
	}
	readBody(st, maxSysBody)
	answer(st, code, map[string]string{"error": err.Error()})
}
