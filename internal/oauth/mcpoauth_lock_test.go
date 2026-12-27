package oauth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/dun/internal/oauth/oauthtest"
	"github.com/iodesystems/dun/internal/testwait"
)

// rotatingIdP is a token endpoint that rotates refresh tokens and detects
// reuse: a refresh token is good once; presenting a spent one revokes the
// whole family (every token issued from it), as Auth0, Okta and others do.
// The first refresh's answer is held until gate closes, so a second process
// has the chance to race it.
type rotatingIdP struct {
	mu       sync.Mutex
	current  string          // the one live refresh token; "" once revoked
	spent    map[string]bool // refresh tokens already used
	valid    map[string]bool // access tokens still good
	n        int
	refresh  int      // refresh requests
	other    []string // requests that are not a refresh: a login, discovery
	gate     chan struct{}
	gateOnce sync.Once
}

func (p *rotatingIdP) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if r.URL.Path != "/token" || r.PostForm.Get("grant_type") != "refresh_token" {
		p.mu.Lock()
		p.other = append(p.other, r.Method+" "+r.URL.Path)
		p.mu.Unlock()
		http.NotFound(rw, r)
		return
	}
	rt := r.PostForm.Get("refresh_token")
	p.mu.Lock()
	p.refresh++
	first := p.refresh == 1
	if rt == "" || rt != p.current {
		if p.spent[rt] { // reuse: the family is revoked
			p.current = ""
			for k := range p.valid {
				p.valid[k] = false
			}
		}
		p.mu.Unlock()
		tokenErr(rw, "invalid_grant")
		return
	}
	// Rotated the moment it is presented: the old one is spent now, though
	// its answer has not gone back yet.
	p.spent[rt] = true
	p.n++
	at, nrt := fmt.Sprintf("at-%d", p.n), fmt.Sprintf("rt-%d", p.n)
	p.current, p.valid[at] = nrt, true
	gate := p.gate
	p.mu.Unlock()
	if first {
		<-gate
	}
	rw.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(rw).Encode(map[string]any{"access_token": at, "token_type": "Bearer",
		"expires_in": 3600, "refresh_token": nrt})
}

func tokenErr(rw http.ResponseWriter, code string) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(http.StatusBadRequest)
	fmt.Fprintf(rw, `{"error":%q}`, code)
}

// lockChildEnv names a child's directory; lockChildN is which child it is.
const (
	lockChildEnv = "DUN_OAUTH_LOCK_CHILD"
	lockChildN   = "DUN_OAUTH_LOCK_CHILD_N"
)

// Two sessions are two processes on one token file. When both find the
// token expired at once, one refreshes and the other waits on the file's
// lock and takes what it stored: one refresh, so a server that rotates
// refresh tokens and revokes the family on reuse logs nobody out, and
// nobody is asked to log in.
func TestOAuth_TwoProcessesRefreshOnce(t *testing.T) {
	if dir := os.Getenv(lockChildEnv); dir != "" {
		lockChild(t, dir, os.Getenv(lockChildN))
		return
	}
	home := t.TempDir()
	dir := t.TempDir()
	idp := &rotatingIdP{current: "rt-0", spent: map[string]bool{}, valid: map[string]bool{"at-0": true},
		gate: make(chan struct{})}
	srv := httptest.NewServer(idp)
	defer srv.Close()
	defer idp.gateOnce.Do(func() { close(idp.gate) })

	// The stored token: expired, with a refresh token.
	tok := oauthToken{AccessToken: "at-0", TokenType: "Bearer", RefreshToken: "rt-0",
		Expiry: time.Now().Add(-time.Minute), ClientID: "c", TokenEndpoint: srv.URL + "/token", AuthMethod: "none"}
	b, _ := json.Marshal(tok)
	if err := os.MkdirAll(filepath.Join(home, "oauth"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "oauth", "srv.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	// The first refresh is answered only once the other process waits on
	// the lock: without the lock, the second would present the spent
	// refresh token meanwhile.
	go func() {
		testwait.Eventually(t, func() bool {
			m, _ := filepath.Glob(filepath.Join(dir, "waiting-*"))
			return len(m) > 0
		})
		idp.gateOnce.Do(func() { close(idp.gate) })
	}()

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestOAuth_TwoProcessesRefreshOnce$", "-test.count=1")
			cmd.Env = append(os.Environ(), "DUN_HOME="+home, lockChildEnv+"="+dir, fmt.Sprintf("%s=%d", lockChildN, i))
			if out, err := cmd.CombinedOutput(); err != nil {
				errs <- fmt.Errorf("child %d: %v\n%s", i, err, out)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	if m, _ := filepath.Glob(filepath.Join(dir, "waiting-*")); len(m) != 1 {
		t.Errorf("one process waits on the other's refresh; waited: %v", m)
	}
	idp.mu.Lock()
	defer idp.mu.Unlock()
	if idp.refresh != 1 {
		t.Errorf("refresh requests: %d, want 1", idp.refresh)
	}
	if len(idp.other) != 0 {
		t.Errorf("requests other than the refresh (a login?): %v", idp.other)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "login-*")); len(m) != 0 {
		t.Errorf("a login was asked for: %v", m)
	}
	for i := range 2 {
		got, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("result-%d", i)))
		if err != nil {
			t.Fatalf("child %d: no result: %v", i, err)
		}
		v := strings.TrimPrefix(string(got), "Bearer ")
		if !idp.valid[v] {
			t.Errorf("child %d sends %q, not a live token (family revoked: %v)", i, v, idp.current == "")
		}
	}
	var after oauthToken
	if b, err := os.ReadFile(filepath.Join(home, "oauth", "srv.json")); err != nil || json.Unmarshal(b, &after) != nil {
		t.Fatalf("token file: %v", err)
	} else if after.RefreshToken != idp.current || idp.current == "" {
		t.Errorf("stored refresh token %q, live one %q", after.RefreshToken, idp.current)
	}
}

// lockChild is one session: it asks for the token and writes what it got.
func lockChild(t *testing.T, dir, n string) {
	lockWaitHook = func() {
		_ = os.WriteFile(filepath.Join(dir, "waiting-"+n), nil, 0o600)
	}
	login := func(string, string) {
		_ = os.WriteFile(filepath.Join(dir, "login-"+n), nil, 0o600)
	}
	c := NewClient("srv", "http://127.0.0.1:1/mcp", Spec{ClientID: "c"}, login, nil)
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	v, err := c.Authorization(ctx)
	if err != nil || v == "" {
		t.Fatalf("authorization %q %v", v, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "result-"+n), []byte(v), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Two clients on one token file that both need a login: one logs in, the
// other waits on the lock (told a login another session started is under
// way) and takes the token it stored. One browser login for both.
func TestOAuth_OneLoginServesTheWaiter(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	w := oauthtest.NewWorld(t)
	b := &oauthtest.Browser{}
	waiting := make(chan struct{})
	var once sync.Once
	lockWaitHook = func() { once.Do(func() { close(waiting) }) }
	defer func() { lockWaitHook = nil }()

	var mu sync.Mutex
	waits := 0
	// The person opens the login only once the other client waits on it.
	notify := func(id, u string) {
		if u == "" {
			mu.Lock()
			waits++
			mu.Unlock()
			return
		}
		go func() {
			<-waiting
			b.Notify(id, u)
		}()
	}
	spec := Spec{ClientID: w.ClientID, RedirectPort: oauthtest.FreePort(t)}
	a := NewClient("snow", w.MCPURL(), spec, notify, nil)
	c := NewClient("snow", w.MCPURL(), spec, notify, nil)
	ctx, cancel := context.WithDeadline(context.Background(), testwait.Deadline(t))
	defer cancel()
	errs := make(chan error, 2)
	for _, oc := range []*Client{a, c} {
		go func() { errs <- oc.Ensure(ctx) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if b.Count() != 1 {
		t.Errorf("logins opened: %d, want 1", b.Count())
	}
	if waits != 1 {
		t.Errorf("waits shown: %d, want 1", waits)
	}
	va, _ := a.Authorization(ctx)
	vc, _ := c.Authorization(ctx)
	if va == "" || va != vc {
		t.Errorf("tokens %q and %q, want one", va, vc)
	}
}
