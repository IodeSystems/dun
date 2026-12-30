package acpgw

// Web Push: the desk's notifications when no desk runs (docs/dun-acp.md
// "Notifications", level 2; docs/decisions.md "Desk notifications"). The
// gateway makes its own VAPID key pair in its home the first time it is
// asked for it (push.key, mode 0600, as host.key), keeps each device's
// subscription (push/subscriptions.json), and when a new item waits on
// the person (an ask, a proposal, a budget pause, a session's permission) sends every
// subscription one RFC 8291 push, coalesced over a few seconds. No push
// service account: the subscription was made with this key, which is the
// whole contract (internal/webpush).
//
//	GET    /push/key             {key}: the public key, base64url (a browser's applicationServerKey)
//	POST   /push/subscriptions   {endpoint, keys: {p256dh, auth}, host, titles?} → 204 (again: replaces it)
//	DELETE /push/subscriptions   {endpoint} → 204
//
// The payload says counts and kinds, the item to open, and the host's
// name as the desk knows it ({host, counts: {ask: 2, budget: 1}, kind,
// open, waiting}); titles only for a subscription that asked for them.
// The push service sees when and how large, never what.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/iodesystems/dun/internal/webpush"
)

// The item kinds, in the order a payload names them; the desk's notify.ts
// KINDS are the same.
const (
	kindAsk        = "ask"
	kindProposal   = "proposal"
	kindBudget     = "budget"
	kindPermission = "permission"
)

var pushKinds = []string{kindAsk, kindProposal, kindBudget, kindPermission}

var (
	// pushPoll is how often the waiting items are read while any device
	// is subscribed (dund's asks come by asking); a permission kicks it.
	pushPoll = 10 * time.Second
	// pushCoalesce gathers the items that arrive within it into one push.
	pushCoalesce = 3 * time.Second
	// pushTTL is how long a push service keeps an undelivered push.
	pushTTL = 24 * time.Hour
	// pushTimeout bounds one push service's answer.
	pushTimeout = 10 * time.Second
)

const (
	pushKeyFile  = "push.key"
	pushDir      = "push"
	pushSubsFile = "subscriptions.json"
	pushSeenFile = "seen.json"
	// pushSub is the VAPID JWT's contact: dun's site, the same for every
	// gateway (it names the software, not its person).
	pushSub = "https://dun.iodesystems.com"
	// maxPushSubs bounds the devices kept.
	maxPushSubs = 64
)

// waitItem is one thing waiting on the person: its id (stable while it
// waits), its kind, its title (sent only to a subscription that wants
// titles) and what the desk opens for it ("ask:<id>", "wait:<agent>/<sid>").
type waitItem struct {
	ID    string
	Kind  string
	Title string
	Open  string
}

// pushSubRec is a kept subscription.
type pushSubRec struct {
	Endpoint string `json:"endpoint"`
	P256DH   string `json:"p256dh"`
	Auth     string `json:"auth"`
	// Host is this gateway's name as the subscribing desk knows it: the
	// push names it, so a click opens the item on the right host.
	Host   string    `json:"host"`
	Titles bool      `json:"titles,omitempty"`
	At     time.Time `json:"at"`
}

// pushHub is the sender: the key, the subscriptions, what was sent.
type pushHub struct {
	s *Server

	mu      sync.Mutex
	key     *webpush.Key
	subs    []pushSubRec
	loaded  bool
	seen    map[string]bool // the items sent (or there when it started), while they wait
	primed  bool            // seen is read (or made) once
	pending []waitItem      // new items, for the next push
	timer   *time.Timer

	// items reads what waits now; complete false when part of it could
	// not be read (dund did not answer): then nothing is forgotten.
	items func(ctx context.Context) ([]waitItem, bool)
	// client sends the pushes (tests: an httptest TLS server's).
	client *http.Client
	// sent is told each push's outcome (tests).
	sent func(endpoint string, payload []byte, err error)

	// poll and coalesce are pushPoll and pushCoalesce (tests: shorter).
	poll, coalesce time.Duration

	kick chan struct{}
	stop chan struct{}
	once sync.Once
	run  sync.Once
	// wg counts the loop and an armed or running flush: close waits for
	// them, so nothing writes the home after Server.Close.
	wg sync.WaitGroup
}

func newPushHub(s *Server) *pushHub {
	h := &pushHub{s: s, seen: map[string]bool{}, kick: make(chan struct{}, 1), stop: make(chan struct{}),
		poll: pushPoll, coalesce: pushCoalesce}
	h.items = s.waitingItems
	return h
}

// close stops the loop and the flush timer, and waits for a scan or a
// flush in flight.
func (h *pushHub) close() {
	h.once.Do(func() {
		close(h.stop)
		h.mu.Lock()
		if h.timer != nil && h.timer.Stop() {
			h.wg.Done() // the flush it would have run
		}
		h.timer = nil
		h.mu.Unlock()
	})
	h.wg.Wait()
}

// StartPush runs the sender (dun-acp serve): it reads what waits while a
// device is subscribed.
func (s *Server) StartPush() {
	s.push.run.Do(func() {
		s.push.wg.Add(1)
		go func() { defer s.push.wg.Done(); s.push.loop() }()
	})
}

// pushKick says something may wait now (a permission asked).
func (s *Server) pushKick() {
	select {
	case s.push.kick <- struct{}{}:
	default:
	}
}

func (h *pushHub) home() string { return h.s.Home }

// keyLocked is the VAPID key, made the first time. h.mu is held.
func (h *pushHub) keyLocked() (*webpush.Key, error) {
	if h.key != nil {
		return h.key, nil
	}
	if h.home() == "" {
		return nil, errors.New("this gateway has no home to keep a push key in")
	}
	k, err := webpush.LoadOrCreateKey(filepath.Join(h.home(), pushKeyFile))
	if err != nil {
		return nil, err
	}
	h.key = k
	return k, nil
}

// loadLocked reads the subscriptions once. h.mu is held.
func (h *pushHub) loadLocked() {
	if h.loaded || h.home() == "" {
		return
	}
	h.loaded = true
	b, err := os.ReadFile(filepath.Join(h.home(), pushDir, pushSubsFile))
	if err == nil {
		_ = json.Unmarshal(b, &h.subs)
	}
}

func (h *pushHub) writeLocked(name string, v any) error {
	dir := filepath.Join(h.home(), pushDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(v)
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// servePushKey serves GET /push/key.
func (s *Server) servePushKey(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "GET", http.StatusMethodNotAllowed)
		return
	}
	h := s.push
	h.mu.Lock()
	k, err := h.keyLocked()
	h.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"key": k.PublicString()})
}

// servePushSubs serves POST and DELETE /push/subscriptions.
func (s *Server) servePushSubs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.gate(w, r); !ok {
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "POST or DELETE", http.StatusMethodNotAllowed)
		return
	}
	var body pushSubArgs
	b, _ := io.ReadAll(io.LimitReader(r.Body, 8192))
	if err := json.Unmarshal(b, &body); err != nil {
		http.Error(w, "a subscription is JSON: {endpoint, keys: {p256dh, auth}, host}", http.StatusBadRequest)
		return
	}
	if e := s.pushSubscribe(r.Method == http.MethodPost, body); e != nil {
		e.write(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pushSubArgs is POST (subscribe) and DELETE /push/subscriptions' body,
// and the mutations subscribePush's and unsubscribePush's: DELETE's needs
// only endpoint.
type pushSubArgs struct {
	Endpoint string   `json:"endpoint"`
	Keys     pushKeys `json:"keys" required:"false"`
	Host     string   `json:"host" required:"false"`
	Titles   bool     `json:"titles,omitempty"`
}

// pushKeys are a subscription's keys, base64url.
type pushKeys struct {
	P256DH string `json:"p256dh"`
	Auth   string `json:"auth"`
}

// pushSubscribe keeps the browser's subscription (on) or drops it.
func (s *Server) pushSubscribe(on bool, body pushSubArgs) *opErr {
	u, err := url.Parse(body.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || len(body.Endpoint) > 2048 {
		return &opErr{http.StatusBadRequest, "endpoint: a push service's https URL"}
	}
	h := s.push
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.home() == "" {
		return &opErr{http.StatusNotFound, "this gateway keeps no subscriptions"}
	}
	h.loadLocked()
	kept := h.subs[:0:0]
	for _, x := range h.subs {
		if x.Endpoint != body.Endpoint {
			kept = append(kept, x)
		}
	}
	if on {
		p, err1 := webpush.Decode(body.Keys.P256DH)
		a, err2 := webpush.Decode(body.Keys.Auth)
		if err1 != nil || err2 != nil || len(p) != 65 || len(a) != 16 {
			return &opErr{http.StatusBadRequest, "keys: p256dh (65 octets) and auth (16), base64url"}
		}
		if !ValidName(body.Host) {
			return &opErr{http.StatusBadRequest, "host: this host's name as the desk knows it"}
		}
		if _, err := h.keyLocked(); err != nil {
			return &opErr{http.StatusNotFound, err.Error()}
		}
		if len(kept) >= maxPushSubs {
			kept = kept[1:] // the oldest goes
		}
		kept = append(kept, pushSubRec{Endpoint: body.Endpoint, P256DH: body.Keys.P256DH, Auth: body.Keys.Auth, Host: body.Host, Titles: body.Titles, At: time.Now().UTC()})
	}
	h.subs = kept
	if err := h.writeLocked(pushSubsFile, h.subs); err != nil {
		return &opErr{http.StatusInternalServerError, err.Error()}
	}
	if on {
		s.StartPush()
	}
	return nil
}

// waitingItems is what waits on the person on this host: the open asks
// (the gateway's and dund's, as /plans merges them; a budget ask is a
// budget pause) and the sessions a permission or a form waits on. An ask
// that waits on a session (owner first: To set) is not the person's.
func (s *Server) waitingItems(ctx context.Context) ([]waitItem, bool) {
	var out []waitItem
	complete := true
	gw := s.tasks.listing()
	asks := gw.Asks
	if s.msg.dund() != "" {
		l, err := s.dundPlans(ctx)
		complete = err == nil
		asks = append(asks, l.Asks...)
	}
	seen := map[string]bool{}
	for _, a := range asks {
		if seen[a.ID] || a.To != "" {
			continue
		}
		seen[a.ID] = true
		k := kindAsk
		switch {
		case a.Budget:
			k = kindBudget
		case len(a.Artifacts) > 0:
			k = kindProposal
		}
		t := a.Question
		if t == "" {
			t = a.StepTitle
		}
		out = append(out, waitItem{ID: "ask:" + a.ID, Kind: k, Title: t, Open: "ask:" + a.ID})
	}
	for _, a := range s.agentList() {
		a.mu.Lock()
		for id, r := range a.in {
			if r.sid == "" {
				continue
			}
			var p struct {
				Message  string `json:"message"`
				ToolCall struct {
					Title string `json:"title"`
				} `json:"toolCall"`
			}
			_ = json.Unmarshal(r.m.get("params"), &p)
			t := p.ToolCall.Title
			if t == "" {
				t = p.Message
			}
			out = append(out, waitItem{ID: "wait:" + a.Name + "/" + r.sid + "#" + id, Kind: kindPermission, Title: t, Open: "wait:" + a.Name + "/" + r.sid})
		}
		a.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, complete
}

func (h *pushHub) loop() {
	t := time.NewTicker(h.poll)
	defer t.Stop()
	h.scan()
	for {
		select {
		case <-t.C:
		case <-h.kick:
		case <-h.stop:
			return
		}
		h.scan()
	}
}

// scan reads what waits and queues what is new.
func (h *pushHub) scan() {
	h.mu.Lock()
	h.loadLocked()
	if len(h.subs) == 0 {
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	go func() { // close ends the read
		select {
		case <-h.stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	items, complete := h.items(ctx)
	cancel()
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := false
	if !h.primed {
		h.primed = true
		var kept []string
		if b, err := os.ReadFile(filepath.Join(h.home(), pushDir, pushSeenFile)); err == nil && json.Unmarshal(b, &kept) == nil {
			for _, id := range kept {
				h.seen[id] = true
			}
		} else {
			// The first scan ever: what waits already is not news.
			for _, it := range items {
				h.seen[it.ID] = true
			}
			changed = true // kept, so a restart knows it
		}
	}
	now := map[string]bool{}
	for _, it := range items {
		now[it.ID] = true
		if !h.seen[it.ID] {
			h.seen[it.ID] = true
			h.pending = append(h.pending, it)
			changed = true
		}
	}
	if complete {
		for id := range h.seen {
			if !now[id] {
				delete(h.seen, id) // answered: if it waits again, it is news again
				changed = true
			}
		}
	}
	if changed {
		ids := make([]string, 0, len(h.seen))
		for id := range h.seen {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		_ = h.writeLocked(pushSeenFile, ids)
	}
	select {
	case <-h.stop:
		return // closed: no flush is armed
	default:
	}
	if len(h.pending) > 0 && h.timer == nil {
		waiting := len(items)
		h.wg.Add(1)
		h.timer = time.AfterFunc(h.coalesce, func() { defer h.wg.Done(); h.flush(waiting) })
	}
}

// pushPayload is a push's plaintext.
type pushPayload struct {
	Host    string         `json:"host"`
	Counts  map[string]int `json:"counts"`
	Kind    string         `json:"kind"`
	Open    string         `json:"open"`
	Waiting int            `json:"waiting"`
	Titles  []string       `json:"titles,omitempty"`
}

// payloadFor is the push of items (the new ones, oldest first) for sub.
func payloadFor(items []waitItem, waiting int, sub pushSubRec) []byte {
	p := pushPayload{Host: sub.Host, Counts: map[string]int{}, Waiting: waiting}
	for _, it := range items {
		p.Counts[it.Kind]++
	}
	if len(items) > 0 {
		last := items[len(items)-1] // the newest: the one a click opens
		p.Kind, p.Open = last.Kind, last.Open
	}
	if sub.Titles {
		for i := len(items) - 1; i >= 0 && len(p.Titles) < 3; i-- {
			if t := strings.TrimSpace(items[i].Title); t != "" {
				if r := []rune(t); len(r) > 120 {
					t = string(r[:119]) + "…"
				}
				p.Titles = append(p.Titles, t)
			}
		}
	}
	b, _ := json.Marshal(p)
	return b
}

// flush sends the pending items to every subscription, and drops those
// the push service says are gone.
func (h *pushHub) flush(waiting int) {
	h.mu.Lock()
	items := h.pending
	h.pending, h.timer = nil, nil
	subs := append([]pushSubRec(nil), h.subs...)
	k, err := h.keyLocked()
	client := h.client
	h.mu.Unlock()
	if err != nil || len(items) == 0 {
		return
	}
	if client == nil {
		client = &http.Client{Timeout: pushTimeout}
	}
	snd := &webpush.Sender{Key: k, Sub: pushSub, Client: client, TTL: pushTTL}
	var gone []string
	for _, sub := range subs {
		p, err1 := webpush.Decode(sub.P256DH)
		a, err2 := webpush.Decode(sub.Auth)
		if err1 != nil || err2 != nil {
			continue
		}
		body := payloadFor(items, waiting, sub)
		ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
		err := snd.Send(ctx, webpush.Subscription{Endpoint: sub.Endpoint, P256DH: p, Auth: a}, body, webpush.Options{Topic: "waiting"})
		cancel()
		if errors.Is(err, webpush.ErrGone) {
			gone = append(gone, sub.Endpoint)
		} else if err != nil {
			h.s.Logf("dun-acp: push to %s: %v", hostOf(sub.Endpoint), err)
		}
		if h.sent != nil {
			h.sent(sub.Endpoint, body, err)
		}
	}
	if len(gone) == 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	kept := h.subs[:0:0]
	for _, x := range h.subs {
		drop := false
		for _, g := range gone {
			drop = drop || x.Endpoint == g
		}
		if !drop {
			kept = append(kept, x)
		}
	}
	h.subs = kept
	_ = h.writeLocked(pushSubsFile, h.subs)
}

// hostOf is an endpoint's host, for the log (the path is the device's).
func hostOf(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil {
		return u.Host
	}
	return "?"
}
