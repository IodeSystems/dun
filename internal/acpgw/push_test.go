package acpgw

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/webpush"
	"github.com/iodesystems/std/testwait"
)

// testPushService is a push endpoint: it decrypts each push with its
// subscription's private key and hands the plaintext over; gone says it
// answers 410.
type testPushService struct {
	srv  *httptest.Server
	ua   *ecdh.PrivateKey
	auth []byte
	gone atomic.Bool
	got  chan pushPayload
}

func newTestPushService(t *testing.T) *testPushService {
	p := &testPushService{auth: make([]byte, 16), got: make(chan pushPayload, 16)}
	p.ua, _ = ecdh.P256().GenerateKey(rand.Reader)
	_, _ = rand.Read(p.auth)
	p.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p.gone.Load() {
			w.WriteHeader(http.StatusGone)
			return
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") || r.Header.Get("Content-Encoding") != "aes128gcm" {
			http.Error(w, "not a web push", http.StatusBadRequest)
			return
		}
		b, _ := io.ReadAll(r.Body)
		pt, err := webpush.Decrypt(p.ua, p.auth, b)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var pl pushPayload
		if err := json.Unmarshal(pt, &pl); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p.got <- pl
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *testPushService) body(path, host string, titles bool) string {
	b, _ := json.Marshal(map[string]any{
		"endpoint": p.srv.URL + path,
		"keys":     map[string]string{"p256dh": base64.RawURLEncoding.EncodeToString(p.ua.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(p.auth)},
		"host":     host, "titles": titles,
	})
	return string(b)
}

func pushReq(t *testing.T, hs *httptest.Server, method, path, body string, auth bool) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
	if auth {
		req.Header.Set("Authorization", "Bearer tok")
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, string(b)
}

// fakeItems is a settable waiting list.
type fakeItems struct {
	mu    sync.Mutex
	items []waitItem
}

func (f *fakeItems) set(it ...waitItem) {
	f.mu.Lock()
	f.items = it
	f.mu.Unlock()
}

func (f *fakeItems) read(context.Context) ([]waitItem, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]waitItem(nil), f.items...), true
}

func TestPush_KeyAndSubscriptions(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	s.Home = t.TempDir()
	if c, _ := pushReq(t, hs, "GET", "/push/key", "", false); c != http.StatusUnauthorized {
		t.Fatalf("no token: %d", c)
	}
	c, b := pushReq(t, hs, "GET", "/push/key", "", true)
	var k struct{ Key string }
	_ = json.Unmarshal([]byte(b), &k)
	if pub, err := webpush.Decode(k.Key); c != 200 || err != nil || len(pub) != 65 {
		t.Fatalf("key: %d %s", c, b)
	}
	fi, err := os.Stat(filepath.Join(s.Home, "push.key"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("push.key: %v %v", fi, err)
	}
	if _, b2 := pushReq(t, hs, "GET", "/h/"+s.Name+"/push/key", "", true); b2 != b {
		t.Fatalf("the key at /h/<self>/: %s, then %s", b, b2)
	}
	ps := newTestPushService(t)
	for _, bad := range []string{`{}`, `{"endpoint":"http://x/y"}`, strings.Replace(ps.body("/a", "box", false), `"host":"box"`, `"host":"../x"`, 1)} {
		if c, _ := pushReq(t, hs, "POST", "/push/subscriptions", bad, true); c != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, c)
		}
	}
	if c, _ := pushReq(t, hs, "POST", "/push/subscriptions", ps.body("/a", "box", false), false); c != http.StatusUnauthorized {
		t.Fatalf("POST without a token: %d", c)
	}
	for _, body := range []string{ps.body("/a", "box", false), ps.body("/a", "box", true), ps.body("/b", "box", false)} {
		if c, b := pushReq(t, hs, "POST", "/push/subscriptions", body, true); c != http.StatusNoContent {
			t.Fatalf("POST: %d %s", c, b)
		}
	}
	read := func() []pushSubRec {
		var subs []pushSubRec
		b, _ := os.ReadFile(filepath.Join(s.Home, "push", "subscriptions.json"))
		_ = json.Unmarshal(b, &subs)
		return subs
	}
	if subs := read(); len(subs) != 2 || !subs[0].Titles || subs[1].Endpoint != ps.srv.URL+"/b" {
		t.Fatalf("kept: %+v", subs)
	}
	if fi, _ := os.Stat(filepath.Join(s.Home, "push", "subscriptions.json")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("subscriptions.json mode %v", fi.Mode())
	}
	if c, _ := pushReq(t, hs, "DELETE", "/push/subscriptions", `{"endpoint":"`+ps.srv.URL+`/a"}`, true); c != http.StatusNoContent {
		t.Fatalf("DELETE: %d", c)
	}
	if subs := read(); len(subs) != 1 || subs[0].Endpoint != ps.srv.URL+"/b" {
		t.Fatalf("after DELETE: %+v", subs)
	}
}

// pushTest is a gateway with the sender on fake items and one device.
func pushTest(t *testing.T, titles bool, it ...waitItem) (*Server, *testPushService, *fakeItems) {
	t.Helper()
	s, hs := newTestServer(t)
	s.push.coalesce, s.push.poll = 20*time.Millisecond, time.Hour
	s.Home = t.TempDir()
	ps := newTestPushService(t)
	f := &fakeItems{}
	f.set(it...)
	s.push.items = f.read
	s.push.client = ps.srv.Client()
	if c, b := pushReq(t, hs, "POST", "/push/subscriptions", ps.body("/dev", "box", titles), true); c != http.StatusNoContent {
		t.Fatalf("subscribe: %d %s", c, b)
	}
	// The first scan ever: what waits already is not news; it is kept as seen.
	testwait.Until(t, "the first scan's seen file", 0, func() bool {
		_, err := os.Stat(filepath.Join(s.Home, "push", "seen.json"))
		return err == nil
	})
	return s, ps, f
}

func TestPush_NewItemsCoalescedOnce(t *testing.T) {
	t.Parallel()
	old := waitItem{ID: "ask:old", Kind: kindAsk, Title: "Old one", Open: "ask:old"}
	s, ps, f := pushTest(t, false, old)
	a1 := waitItem{ID: "ask:a1", Kind: kindAsk, Title: "Which parser?", Open: "ask:a1"}
	a2 := waitItem{ID: "ask:a2", Kind: kindAsk, Title: "Ship it?", Open: "ask:a2"}
	b1 := waitItem{ID: "ask:b1", Kind: kindBudget, Title: "Budget reached", Open: "ask:b1"}
	f.set(old, a1, a2, b1)
	s.pushKick()
	p := testwait.Recv(t, "the push", 0, ps.got)
	if p.Host != "box" || p.Counts[kindAsk] != 2 || p.Counts[kindBudget] != 1 || len(p.Counts) != 2 || p.Waiting != 4 || p.Open != "ask:b1" || p.Kind != kindBudget || len(p.Titles) != 0 {
		t.Fatalf("payload %+v", p)
	}
	// Read again with nothing new: no second push.
	s.pushKick()
	s.pushKick()
	testwait.Never(t, "a second push", 100*time.Millisecond, func() bool { return len(ps.got) > 0 })
	// a1 answered, then it waits again: news again.
	f.set(old, a2, b1)
	s.pushKick()
	testwait.Until(t, "a1 forgotten", 0, func() bool {
		s.push.mu.Lock()
		defer s.push.mu.Unlock()
		return !s.push.seen["ask:a1"]
	})
	f.set(old, a1, a2, b1)
	s.pushKick()
	if p := testwait.Recv(t, "a1's second push", 0, ps.got); p.Counts[kindAsk] != 1 || p.Open != "ask:a1" {
		t.Fatalf("payload %+v", p)
	}
}

func TestPush_TitlesOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	s, ps, f := pushTest(t, true)
	f.set(waitItem{ID: "wait:fake/s1#1", Kind: kindPermission, Title: "Run make test", Open: "wait:fake/s1"})
	s.pushKick()
	p := testwait.Recv(t, "the push", 0, ps.got)
	if len(p.Titles) != 1 || p.Titles[0] != "Run make test" || p.Open != "wait:fake/s1" || p.Counts[kindPermission] != 1 {
		t.Fatalf("payload %+v", p)
	}
}

func TestPush_SeenKeptAcrossARestart(t *testing.T) {
	t.Parallel()
	s, ps, f := pushTest(t, false)
	a := waitItem{ID: "ask:a", Kind: kindAsk, Open: "ask:a"}
	f.set(a)
	s.pushKick()
	testwait.Recv(t, "the push", 0, ps.got)
	// A new hub on the same home: a still waits, and was sent.
	h := newPushHub(s)
	h.items, h.client = f.read, ps.srv.Client()
	h.scan()
	h.mu.Lock()
	n := len(h.pending)
	h.mu.Unlock()
	if n != 0 {
		t.Fatalf("after a restart %d item(s) queued again", n)
	}
}

func TestPush_GoneSubscriptionDropped(t *testing.T) {
	t.Parallel()
	s, ps, f := pushTest(t, false)
	ps.gone.Store(true)
	done := make(chan error, 1)
	s.push.mu.Lock()
	s.push.sent = func(_ string, _ []byte, err error) { done <- err }
	s.push.mu.Unlock()
	f.set(waitItem{ID: "ask:a", Kind: kindAsk, Open: "ask:a"})
	s.pushKick()
	if err := testwait.Recv(t, "the push's outcome", 0, done); err != webpush.ErrGone {
		t.Fatalf("outcome %v", err)
	}
	testwait.Until(t, "the subscription dropped", 0, func() bool {
		b, _ := os.ReadFile(filepath.Join(s.Home, "push", "subscriptions.json"))
		return strings.TrimSpace(string(b)) == "[]"
	})
}

func TestPayloadFor_CountsKindsOnly(t *testing.T) {
	t.Parallel()
	items := []waitItem{{ID: "1", Kind: kindAsk, Title: "secret plan", Open: "ask:1"}, {ID: "2", Kind: kindPermission, Title: "rm -rf", Open: "wait:a/s"}}
	b := string(payloadFor(items, 5, pushSubRec{Host: "box"}))
	if strings.Contains(b, "secret") || strings.Contains(b, "rm -rf") {
		t.Fatalf("a title without titles on: %s", b)
	}
	var p pushPayload
	_ = json.Unmarshal([]byte(b), &p)
	for k := range p.Counts {
		found := false
		for _, x := range pushKinds {
			found = found || x == k
		}
		if !found {
			t.Fatalf("kind %q is not in pushKinds", k)
		}
	}
	if long := string(payloadFor([]waitItem{{Kind: kindAsk, Title: strings.Repeat("x", 500)}}, 1, pushSubRec{Titles: true})); len(long) > 400 {
		t.Fatalf("a long title is not cut: %d", len(long))
	}
}

func TestWaitingItems_APermissionIsOneItem(t *testing.T) {
	t.Parallel()
	s, _ := newTestServer(t)
	a := s.agent("fake")
	a.mu.Lock()
	a.in[`"g1"`] = &inReq{sid: "s1", m: msg{f: fields{"params": json.RawMessage(`{"sessionId":"s1","toolCall":{"title":"Run make test"}}`)}}}
	a.in[`"g2"`] = &inReq{sid: "", m: msg{f: fields{}}} // no session: nothing to open
	a.mu.Unlock()
	items, complete := s.waitingItems(context.Background())
	if !complete || len(items) != 1 {
		t.Fatalf("items %+v complete %v", items, complete)
	}
	if it := items[0]; it.Kind != kindPermission || it.Open != "wait:fake/s1" || it.Title != "Run make test" || it.ID != `wait:fake/s1#"g1"` {
		t.Fatalf("item %+v", it)
	}
}

// Close waits for the push loop's scan in flight, its read ended by the
// close: nothing writes the home after Close returns (a scan's seen.json
// raced TestPushOpsEqualTheirRoutes's TempDir removal under load).
func TestPushCloseWaitsForTheScan(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	s, hs := newTestServer(t)
	s.Home = home
	entered := make(chan struct{}, 1)
	s.push.items = func(ctx context.Context) ([]waitItem, bool) {
		entered <- struct{}{}
		<-ctx.Done() // a dund that does not answer
		return nil, false
	}
	ps := newTestPushService(t)
	if code, msg := pushReq(t, hs, "POST", "/push/subscriptions", ps.body("/a", "box", true), true); code != http.StatusNoContent {
		t.Fatalf("subscribe: %d %s", code, msg)
	}
	testwait.Recv(t, "the loop's scan", 0, entered)
	s.Close()
	if _, err := os.Stat(filepath.Join(home, pushDir, pushSeenFile)); err != nil {
		t.Fatalf("Close returned before the scan's write: %v", err)
	}
}
