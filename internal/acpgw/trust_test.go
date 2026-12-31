package acpgw

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/hosttrust"
)

// The host's isolation and its trust runs, as the security overview reads
// them: a host as its person's own user has none; a separate-user host
// lists its folders and sandbox from the machine's unit files, its steps
// and scripts, and asks for a run; an approval the system has not given
// is refused.
func TestHostTrust(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, strings.TrimSpace(string(b))
	}
	state := func() trustAnswer {
		t.Helper()
		c, b := do("GET", "/host/trust", "")
		if c != 200 {
			t.Fatalf("/host/trust: %d %s", c, b)
		}
		var a trustAnswer
		if err := json.Unmarshal([]byte(b), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	me, _ := user.Current()

	a := state()
	if a.Linked || a.Isolation.Separate || a.Isolation.User != me.Username {
		t.Fatalf("your own user: %+v", a)
	}
	if c, _ := do("POST", "/host/trust/ask", `{"step":"grant","arg":"/home/carl/x"}`); c != http.StatusConflict {
		t.Fatalf("asked with no trust: %d", c)
	}

	// Set up as a separate user (this test's), with a fake root's units.
	home, root := t.TempDir(), t.TempDir()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)
	ls := &acpsys.LogState{Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: pub}, {Kind: acpsys.KindDevice, Key: pub2}}}
	if _, err := hosttrust.Link(hosttrust.Setup{Host: "box", User: me.Username, Person: "carl", PersonHome: "/home/carl", Home: home, Gateway: home, Unit: "dun-acp", Queue: t.TempDir()}, ls); err != nil {
		t.Fatal(err)
	}
	svc, err := hosttrust.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	svc.Approved = func(string, string, []byte) bool { return false }
	s.EnableTrust(svc, "trust.0123456789abcdef")
	s.TrustRoot = root
	d := filepath.Join(root, "etc/systemd/system")
	_ = os.MkdirAll(filepath.Join(d, "dun-acp.service.d"), 0o755)
	_ = os.WriteFile(filepath.Join(d, "dun-acp.service"), []byte("[Service]\nUser=dun\nExecStart=/x serve\nNoNewPrivileges=yes\nProtectHome=tmpfs\n"), 0o644)
	_ = os.WriteFile(filepath.Join(d, "dun-acp.service.d", "grants.conf"), []byte("[Service]\nBindPaths=/home/carl/src/dun\n"), 0o644)

	a = state()
	if !a.Linked || !a.Isolation.Separate || a.Isolation.Person != "carl" || a.Isolation.Folders != 1 || a.Subject != "trust.0123456789abcdef" {
		t.Fatalf("separate: %+v", a)
	}
	if strings.Join(a.Machine.Hardening, ",") != "User=dun,NoNewPrivileges=yes,ProtectHome=tmpfs" || strings.Join(a.Machine.Folders, ",") != "/home/carl/src/dun" {
		t.Fatalf("machine: %+v", a.Machine)
	}
	if len(a.Scripts) == 0 || len(a.Steps) == 0 {
		t.Fatalf("steps %v scripts %v", a.Steps, a.Scripts)
	}
	c, b := do("POST", "/host/trust/ask", `{"step":"grant","arg":"/home/carl/.ssh"}`)
	if c != http.StatusBadRequest {
		t.Fatalf("~/.ssh asked: %d %s", c, b)
	}
	c, b = do("POST", "/host/trust/ask", `{"step":"grant","arg":"/home/carl/src/aw4"}`)
	var v hosttrust.RunView
	if c != 200 || json.Unmarshal([]byte(b), &v) != nil || v.State != "pending" || v.Draft == nil || v.Script != "folder-grant.sh" {
		t.Fatalf("ask: %d %s", c, b)
	}
	body, _ := json.Marshal(map[string]any{"id": v.ID, "canon": v.Draft.Canon, "sig": make([]byte, 64)})
	if c, b := do("POST", "/host/trust/approve", string(body)); c != http.StatusConflict {
		t.Fatalf("approved with no system approval: %d %s", c, b)
	}
	// The second device asks for its own draft: its key names the grant.
	c, b = do("GET", "/host/trust?device="+url.QueryEscape(base64.StdEncoding.EncodeToString(pub2)), "")
	var a2 trustAnswer
	if c != 200 || json.Unmarshal([]byte(b), &a2) != nil || len(a2.Devices) != 2 || len(a2.Runs) != 1 || a2.Runs[0].Draft == nil ||
		a2.Runs[0].Draft.Key != trust.KeyID(pub2) || !bytes.Equal(a2.Runs[0].Draft.Device, pub2) {
		t.Fatalf("the second device's state: %d %s", c, b)
	}
	if c, b := do("GET", "/host/trust?device=!", ""); c != http.StatusBadRequest {
		t.Fatalf("a bad device: %d %s", c, b)
	}
	body, _ = json.Marshal(map[string]any{"id": v.ID, "canon": v.Draft.Canon, "sig": make([]byte, 64), "device": make([]byte, 32)})
	if c, b := do("POST", "/host/trust/approve", string(body)); c != http.StatusConflict || !strings.Contains(b, "not pinned") {
		t.Fatalf("an unpinned device's approval: %d %s", c, b)
	}
	if c, b := do("POST", "/host/trust/deny", `{"id":"`+v.ID+`","reason":"eyJhbGciOiJIUzI1NiJ9AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"}`); c != http.StatusBadRequest || b != "this looks like a key or token: rephrase or drop it" {
		t.Fatalf("a key as the reason: %d %s", c, b)
	}
	if c, b := do("POST", "/host/trust/deny", `{"id":"`+v.ID+`","reason":"not now"}`); c != 200 || !strings.Contains(b, `"state":"rejected"`) {
		t.Fatalf("deny: %d %s", c, b)
	}
	if c, b := do("GET", "/host", ""); c != 200 || !strings.Contains(b, `"separate":true`) {
		t.Fatalf("/host's isolation: %d %s", c, b)
	}
}

// A pending request arrives in the Trust window: before any ask,
// GET /host/trust lists no pending run; after an ask, the ask returns
// the run pending with its draft and both GET /host/trust and
// GET /host/trust?device= list exactly that pending run with its draft.
// The desk polls GET /host/trust, so this listing is what makes the
// request show for approval.
func TestTrust_PendingRequestArrivesInTrustWindow(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, strings.TrimSpace(string(b))
	}
	state := func(path string) trustAnswer {
		t.Helper()
		c, b := do("GET", path, "")
		if c != 200 {
			t.Fatalf("%s: %d %s", path, c, b)
		}
		var a trustAnswer
		if err := json.Unmarshal([]byte(b), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	pending := func(a trustAnswer) []hosttrust.RunView {
		t.Helper()
		var out []hosttrust.RunView
		for _, r := range a.Runs {
			if r.State == "pending" {
				out = append(out, r)
			}
		}
		return out
	}

	me, _ := user.Current()
	home := t.TempDir()
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	ls := &acpsys.LogState{Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: pub}}}
	if _, err := hosttrust.Link(hosttrust.Setup{Host: "box", User: me.Username, Person: "carl", PersonHome: "/home/carl", Home: home, Gateway: home, Unit: "dun-acp", Queue: t.TempDir()}, ls); err != nil {
		t.Fatal(err)
	}
	svc, err := hosttrust.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	s.EnableTrust(svc, "trust.0123456789abcdef")

	// Absence: nothing has been asked, so no pending run is listed.
	if got := pending(state("/host/trust")); len(got) != 0 {
		t.Fatalf("before any ask, pending runs: %+v", got)
	}

	c, b := do("POST", "/host/trust/ask", `{"step":"grant","arg":"/home/carl/src/aw4"}`)
	var v hosttrust.RunView
	if c != 200 || json.Unmarshal([]byte(b), &v) != nil || v.ID == "" || v.State != "pending" || v.Draft == nil || v.Draft.Key == "" || len(v.Draft.Canon) == 0 {
		t.Fatalf("ask: %d %s", c, b)
	}

	// Positive: the polled listing shows exactly this pending run, with
	// its draft, both without and with ?device= for its pinned device.
	for _, path := range []string{"/host/trust", "/host/trust?device=" + url.QueryEscape(base64.StdEncoding.EncodeToString(pub))} {
		got := pending(state(path))
		if len(got) != 1 || got[0].ID != v.ID || got[0].Draft == nil || len(got[0].Draft.Canon) == 0 {
			t.Fatalf("%s: pending runs %+v, want exactly the asked run %q with a draft", path, got, v.ID)
		}
		if got[0].Draft.Key != trust.KeyID(pub) || !bytes.Equal(got[0].Draft.Device, pub) {
			t.Fatalf("%s: draft %+v, want the pinned device's key", path, got[0].Draft)
		}
	}
}

// productSigners is a product's signing key for the test: one key for
// every product, the signature a label of what was signed.
type productSigners struct{}

func (productSigners) Check(_ context.Context, _ trust.Requester, s trust.SignSpec) (string, error) {
	if s.Product != "dun" {
		return "", fmt.Errorf("no key for product %q", s.Product)
	}
	return "ed25519:dun", nil
}

func (productSigners) SignProduct(_ context.Context, s trust.SignSpec, _ []byte) ([]byte, error) {
	return []byte("signature of " + s.Product + " " + s.Version + ": " + s.Comment), nil
}

func (productSigners) Public(_ context.Context, _ trust.SignSpec) (string, []byte, error) {
	return "ed25519:dun", []byte("the dun product key"), nil
}

// The desk's history of trusted commands and its signed items, as GET
// /host/trust answers them: a finished run's row carries its script sha,
// host, run user and result; the signed-items listing shows a product, a
// release and a grant; a host with neither answers empty lists, no error.
func TestTrust_HistoryShowsRunsAndSignedItems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, hs := newTestServer(t)
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, hs.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, strings.TrimSpace(string(b))
	}
	state := func() trustAnswer {
		t.Helper()
		c, b := do("GET", "/host/trust", "")
		if c != 200 {
			t.Fatalf("/host/trust: %d %s", c, b)
		}
		var a trustAnswer
		if err := json.Unmarshal([]byte(b), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}

	// A host set up as a separate user. Its Authority holds a product
	// signer (Options.Signers) and a server-held key that may sign profile
	// grants: a grant is signed at its claim, by a server-held key, and
	// dun's own keys are all external, scoped to root runs.
	home, root := t.TempDir(), t.TempDir()
	_, dev, _ := ed25519.GenerateKey(rand.Reader) // the system's device, which approves the run
	devPub := dev.Public().(ed25519.PublicKey)
	hostKey, _, _ := ed25519.GenerateKey(rand.Reader) // trust exec's host key
	_, srv, _ := ed25519.GenerateKey(rand.Reader)     // the server-held profile key
	ls := &acpsys.LogState{Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: devPub}}}
	if _, err := hosttrust.Link(hosttrust.Setup{Host: "box", User: "dun", Person: "carl", PersonHome: "/home/carl", Home: home, Gateway: home, Unit: "dun-acp", Queue: t.TempDir()}, ls); err != nil {
		t.Fatal(err)
	}
	if err := hosttrust.SetHostKey(home, hex.EncodeToString(hostKey)); err != nil {
		t.Fatal(err)
	}
	svc, err := hosttrust.OpenWith(home, hosttrust.Options{
		Keys: func(base trust.Keys, _ trust.Scope) trust.Keys {
			return trust.StaticKeys(base.X25519(), append(base.Signing(), trust.SigningKey{Signer: srv, Scope: trust.KindScope(trust.ScopeProfile)})...)
		},
		Signers: productSigners{},
		// The policy asks runs only; the test seeds signed items.
		TestAskable: func(r trust.Request) bool { return r.Kind == trust.KindSign || r.Kind == trust.KindGrant },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	s.EnableTrust(svc, "trust.0123456789abcdef")
	s.TrustRoot = root
	d := filepath.Join(root, "etc/systemd/system")
	_ = os.MkdirAll(d, 0o755)
	_ = os.WriteFile(filepath.Join(d, "dun-acp.service"), []byte("[Service]\nUser=dun\nExecStart=/x serve\n"), 0o644)

	// A host with no runs and no signed items: empty lists, no error.
	if a := state(); len(a.Runs) != 0 || len(a.Signed) != 0 {
		t.Fatalf("nothing asked yet: runs %+v signed %+v", a.Runs, a.Signed)
	}

	// A run, asked, approved by the system and signed by the device, then
	// claimed and reported by trust exec: finished, with its result.
	c, b := do("POST", "/host/trust/ask", `{"step":"grant","arg":"/home/carl/src/dun"}`)
	var v hosttrust.RunView
	if c != 200 || json.Unmarshal([]byte(b), &v) != nil || v.State != "pending" || v.Draft == nil {
		t.Fatalf("ask: %d %s", c, b)
	}
	svc.Approved = func(id, sha string, device []byte) bool {
		return id == v.ID && sha == v.Draft.SHA256 && bytes.Equal(device, devPub)
	}
	sig := ed25519.Sign(dev, append([]byte(v.Draft.Domain), v.Draft.Canon...))
	body, _ := json.Marshal(map[string]any{"id": v.ID, "canon": v.Draft.Canon, "sig": sig, "device": devPub, "fingerprint": v.Fingerprint})
	if c, b := do("POST", "/host/trust/approve", string(body)); c != 200 {
		t.Fatalf("approve: %d %s", c, b)
	}
	var pub [32]byte
	copy(pub[:], hostKey)
	rec := trust.HostRecord{Name: "box", Pub: pub}
	claim, err := svc.Authority().ClaimRun(ctx, rec, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Authority().ReportRun(ctx, rec, v.ID, claim.ResultToken, trust.LiftResult{ExitCode: 0, Stdout: "granted"}); err != nil {
		t.Fatal(err)
	}

	// A product and a release signed, and a profile grant approved.
	me, _ := trust.TokenRequester(trust.ViaSession, "release", "the release job on box")
	prehash := strings.Repeat("cd", 64)
	for _, q := range []trust.SignAsk{
		{Product: "dun", File: "dun-1.0.0.tar.gz", Prehash: prehash, Comment: "dun 1.0.0 for linux/amd64", Ctx: trust.Context{Name: "the release job on box"}},
		{Product: "dun", Version: "v1.2.3", Prehash: prehash, Comment: "dun v1.2.3", Ctx: trust.Context{Name: "the release job on box"}},
	} {
		_, p, err := svc.Authority().AskSign(ctx, me, q, "")
		if err != nil || p.ID == "" {
			t.Fatalf("ask sign %q %q: %+v %v", q.Product, q.Version, p, err)
		}
		if err := svc.Authority().Decide(ctx, p.ID, trust.Decision{Verdict: trust.Approve, Fresh: true, Fingerprint: p.Fingerprint, By: "carl"}); err != nil {
			t.Fatalf("decide %s: %v", p.ID, err)
		}
	}
	_, p, err := svc.Authority().AskGrant(ctx, me, trust.GrantAsk{Diff: []trust.Change{{Dimension: "net.domains", Kind: trust.Subset, Ask: "example.com"}}, Expiry: time.Hour, Ctx: trust.Context{Name: "an agent on box", Box: "box-1"}}, "")
	if err != nil || p.ID == "" {
		t.Fatalf("ask grant: %+v %v", p, err)
	}
	if err := svc.Authority().Decide(ctx, p.ID, trust.Decision{Verdict: trust.Approve, Fresh: true, Fingerprint: p.Fingerprint, By: "carl"}); err != nil {
		t.Fatalf("decide grant: %v", err)
	}

	// GET /host/trust: the finished run's row, and the signed items.
	a := state()
	if len(a.Runs) != 1 {
		t.Fatalf("runs: %+v", a.Runs)
	}
	r := a.Runs[0]
	if r.State != trust.StateOK || r.Result == nil || r.Result.ExitCode != 0 || r.Result.Stdout != "granted" {
		t.Fatalf("the finished run: %+v", r)
	}
	if r.Host != "box" || r.RunAs != "root" {
		t.Fatalf("the run's host and user: %+v", r)
	}
	var scriptSHA string
	for _, sc := range a.Scripts {
		if sc.Name == "folder-grant.sh" {
			scriptSHA = sc.SHA256
		}
	}
	if r.SHA256 == "" || r.SHA256 != scriptSHA {
		t.Fatalf("the run's script sha %q, the script's %q", r.SHA256, scriptSHA)
	}
	var product, release, grant *hosttrust.SignedView
	for i := range a.Signed {
		it := &a.Signed[i]
		switch {
		case it.Kind == "grant":
			grant = it
		case it.Product == "dun" && it.Version == "":
			product = it
		case it.Product == "dun" && it.Version == "v1.2.3":
			release = it
		}
	}
	for name, it := range map[string]*hosttrust.SignedView{"a product": product, "a release": release, "a grant": grant} {
		if it == nil {
			t.Fatalf("no %s among %+v", name, a.Signed)
		}
	}
	if product.File != "dun-1.0.0.tar.gz" || product.Prehash != prehash || len(product.Signature) == 0 || product.KeyID != "ed25519:dun" || product.State != trust.StateApproved {
		t.Fatalf("the product: %+v", product)
	}
	if release.Version != "v1.2.3" || len(release.Signature) == 0 {
		t.Fatalf("the release: %+v", release)
	}
	if len(grant.Diff) != 1 || grant.Diff[0].Dimension != "net.domains" || grant.State != trust.StateApproved {
		t.Fatalf("the grant: %+v", grant)
	}
	// What was approved: the asked dimension (the ttl dimension rides
	// along with the expiry).
	var grantedNet bool
	for _, ch := range grant.Granted {
		if ch.Dimension == "net.domains" && ch.Approved == "example.com" {
			grantedNet = true
		}
	}
	if !grantedNet {
		t.Fatalf("the grant's approved change: %+v", grant.Granted)
	}
}

// Trust comes with the install: the setup Link records (the producer
// trust-setup.sh drives through `dun-acp trust link`) is enough for
// Open to bring the embedded Authority up in-process, and for
// EnableTrust to offer it through GET /host/trust; a home with no
// trust setup brings none up, and no separate trust server is dialed
// (only the local httptest server is used here).
func TestTrust_ComesWithTheInstall(t *testing.T) {
	t.Parallel()
	getTrust := func(hsURL string) trustAnswer {
		t.Helper()
		req, _ := http.NewRequest("GET", hsURL+"/host/trust", nil)
		req.Header.Set("Authorization", "Bearer tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		if r.StatusCode != 200 {
			t.Fatalf("/host/trust: %d %s", r.StatusCode, strings.TrimSpace(string(b)))
		}
		var a trustAnswer
		if err := json.Unmarshal(b, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}

	// Positive: a device key pinned at the link, a home linked to it,
	// the embedded Authority opened from that home, offered by the
	// gateway.
	s, hs := newTestServer(t)
	home := t.TempDir()
	devPub, _, _ := ed25519.GenerateKey(rand.Reader)
	hostKey, _, _ := ed25519.GenerateKey(rand.Reader)
	ls := &acpsys.LogState{Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: devPub}}}
	if _, err := hosttrust.Link(hosttrust.Setup{Host: "box", User: "dun", Person: "carl", PersonHome: "/home/carl", Home: home, Gateway: home, Unit: "dun-acp", Queue: t.TempDir()}, ls); err != nil {
		t.Fatal(err)
	}
	if err := hosttrust.SetHostKey(home, hex.EncodeToString(hostKey)); err != nil {
		t.Fatal(err)
	}
	svc, err := hosttrust.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if svc == nil {
		t.Fatal("Open of a linked home: nil Service")
	}
	if svc.Authority() == nil {
		t.Fatal("Open of a linked home: no embedded Authority")
	}
	t.Cleanup(func() { _ = svc.Close() })
	s.EnableTrust(svc, "trust.0123456789abcdef")

	a := getTrust(hs.URL)
	if !a.Linked || !a.HostKey {
		t.Fatalf("the linked home through the gateway: %+v", a)
	}
	if len(a.Devices) != 1 || !bytes.Equal(a.Devices[0], devPub) || !bytes.Equal(a.Device, devPub) {
		t.Fatalf("the pinned device: %+v", a.Devices)
	}
	if len(a.Steps) == 0 || len(a.Scripts) == 0 {
		t.Fatalf("the enrollment offer: steps %v scripts %v", a.Steps, a.Scripts)
	}

	// Absence: a fresh empty home opens to nothing, and a server with
	// EnableTrust never called reports no trust.
	empty := t.TempDir()
	if svc, err := hosttrust.OpenWith(empty, hosttrust.Options{}); svc != nil || err != nil {
		t.Fatalf("OpenWith of an empty home: %v, %v", svc, err)
	}
	if svc, err := hosttrust.Open(empty); svc != nil || err != nil {
		t.Fatalf("Open of an empty home: %v, %v", svc, err)
	}
	_, hs2 := newTestServer(t)
	a = getTrust(hs2.URL)
	if a.Linked || a.HostKey || len(a.Devices) != 0 || len(a.Steps) != 0 || len(a.Scripts) != 0 {
		t.Fatalf("a home with no trust setup: %+v", a)
	}
}
