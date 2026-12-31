package acpgw

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/iodesystems/agentkit/trust"
	"github.com/iodesystems/dun/internal/acpsys"
	"github.com/iodesystems/dun/internal/hosttrust"
)

const (
	askTrustDoc     = `mutation($b: dun_TrustAskArgsInput!) { dun { v1 { askTrust(body: $b) { id state script fingerprint fresh draft { device key domain canon sha256 } } } } }`
	approveTrustDoc = `mutation($b: dun_TrustApproveArgsInput!) { dun { v1 { approveTrust(body: $b) { id state } } } }`
	denyTrustDoc    = `mutation($b: dun_TrustDenyArgsInput!) { dun { v1 { denyTrust(body: $b) { id state } } } }`
)

// askTrust, approveTrust and denyTrust call what /host/trust/ask,
// /approve and /deny call, with the same bytes: an approval needs the
// system's approval by the device (hosttrust.Service.Approved) and the
// device's signature over the draft, checked by trust against its pinned
// key, and the run's fingerprint as the desk showed it, on either path;
// each refusal is the route's, status and words.
func TestTrustOpsCheckWhatTheRoutesCheck(t *testing.T) {
	t.Parallel()
	s, hs := newTestServer(t)
	// No trust here: the route's 409, either path.
	rc, rmsg := routePost(t, hs, "POST", "/host/trust/ask", `{"step":"grant","arg":"/home/carl/x"}`)
	if oc, omsg := opCode(t, hs, askTrustDoc, map[string]any{"b": map[string]any{"step": "grant", "arg": "/home/carl/x"}}); oc != rc || omsg != rmsg || rc != http.StatusConflict {
		t.Fatalf("no trust: op %d %q, route %d %q", oc, omsg, rc, rmsg)
	}

	me, _ := user.Current()
	home := t.TempDir()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	ls := &acpsys.LogState{Members: []acpsys.Member{{Kind: acpsys.KindDevice, Key: pub}}}
	if _, err := hosttrust.Link(hosttrust.Setup{Host: "box", User: me.Username, Person: "carl", PersonHome: "/home/carl", Home: home, Gateway: home, Unit: "dun-acp", Queue: t.TempDir()}, ls); err != nil {
		t.Fatal(err)
	}
	svc, err := hosttrust.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	approved := map[string]string{} // run id → the draft's sha256 the system approved
	svc.Approved = func(id, sha string, device []byte) bool { return approved[id] == sha && bytes.Equal(device, pub) }
	s.EnableTrust(svc, "trust.0123456789abcdef")

	ask := func() hosttrust.RunView {
		t.Helper()
		v := mustOp(t, hs, askTrustDoc, map[string]any{"b": map[string]any{"step": "grant", "arg": "/home/carl/src/aw4", "device": base64.StdEncoding.EncodeToString(pub)}}, "askTrust")
		var r hosttrust.RunView
		if err := json.Unmarshal(v, &r); err != nil || r.State != trust.StatePending || r.Draft == nil || !bytes.Equal(r.Draft.Device, pub) || r.Draft.Key != trust.KeyID(pub) ||
			len(r.Fingerprint) != trust.FingerprintLen || r.Fresh != trust.FreshCodeAndFingerprint {
			t.Fatalf("askTrust: %v %s", err, v)
		}
		return r
	}
	v := ask()
	// The route's draft for the same run is the op's, byte for byte.
	code, b := routePost(t, hs, "GET", "/host/trust?device="+url.QueryEscape(base64.StdEncoding.EncodeToString(pub)), "")
	var st trustAnswer
	if code != 200 || json.Unmarshal([]byte(b), &st) != nil || len(st.Runs) != 1 || st.Runs[0].ID != v.ID || !bytes.Equal(st.Runs[0].Draft.Canon, v.Draft.Canon) ||
		st.Runs[0].Fingerprint != v.Fingerprint || st.Runs[0].Fresh != v.Fresh {
		t.Fatalf("/host/trust: %d %s", code, b)
	}
	rc, rmsg = routePost(t, hs, "POST", "/host/trust/ask", `{"step":"grant","arg":"/home/carl/.ssh"}`)
	if oc, omsg := opCode(t, hs, askTrustDoc, map[string]any{"b": map[string]any{"step": "grant", "arg": "/home/carl/.ssh"}}); oc != rc || omsg != rmsg || rc != http.StatusBadRequest {
		t.Fatalf("~/.ssh: op %d %q, route %d %q", oc, omsg, rc, rmsg)
	}

	sig := ed25519.Sign(priv, append([]byte(v.Draft.Domain), v.Draft.Canon...))
	b64 := base64.StdEncoding.EncodeToString
	fp := v.Fingerprint // as the desk showed it
	approve := func(canon, sig, dev []byte) map[string]any {
		return map[string]any{"b": map[string]any{"id": v.ID, "canon": b64(canon), "sig": b64(sig), "device": b64(dev), "fingerprint": fp}}
	}
	routeApprove := func(canon, sig, dev []byte) (int, string) {
		body, _ := json.Marshal(map[string]any{"id": v.ID, "canon": canon, "sig": sig, "device": dev, "fingerprint": fp})
		return routePost(t, hs, "POST", "/host/trust/approve", string(body))
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	for _, c := range []struct {
		what           string
		canon, sig, by []byte
	}{
		{"signed, the system has not approved it", v.Draft.Canon, sig, pub},
		{"an unpinned device", v.Draft.Canon, sig, other.Public().(ed25519.PublicKey)},
	} {
		rc, rmsg := routeApprove(c.canon, c.sig, c.by)
		if oc, omsg := opCode(t, hs, approveTrustDoc, approve(c.canon, c.sig, c.by)); oc != rc || omsg != rmsg || rc != http.StatusConflict {
			t.Fatalf("%s: op %d %q, route %d %q", c.what, oc, omsg, rc, rmsg)
		}
	}
	approved[v.ID] = v.Draft.SHA256
	// The system approved it; another key's signature: trust refuses it.
	bad := ed25519.Sign(other, append([]byte(v.Draft.Domain), v.Draft.Canon...))
	rc, rmsg = routeApprove(v.Draft.Canon, bad, pub)
	if oc, omsg := opCode(t, hs, approveTrustDoc, approve(v.Draft.Canon, bad, pub)); oc != rc || omsg != rmsg || rc != http.StatusConflict {
		t.Fatalf("another key's signature: op %d %q, route %d %q", oc, omsg, rc, rmsg)
	}
	// Another draft than the one approved: the system's approval is of
	// its sha256.
	if oc, _ := opCode(t, hs, approveTrustDoc, approve(append(v.Draft.Canon, ' '), sig, pub)); oc != http.StatusConflict {
		t.Fatalf("another canon: %d", oc)
	}
	if oc, omsg := opCode(t, hs, approveTrustDoc, map[string]any{"b": map[string]any{"id": v.ID, "canon": "!", "sig": b64(sig)}}); oc != http.StatusBadRequest || omsg != "canon: base64" {
		t.Fatalf("a bad canon: %d %q", oc, omsg)
	}
	// The fingerprint missing, or another request's: refused in plain
	// words on either path, and the run still waits.
	other6 := "AAAAAA"
	if v.Fingerprint == other6 {
		other6 = "BBBBBB"
	}
	for _, f := range []string{"", other6} {
		fp = f
		rc, rmsg := routeApprove(v.Draft.Canon, sig, pub)
		if oc, omsg := opCode(t, hs, approveTrustDoc, approve(v.Draft.Canon, sig, pub)); oc != rc || omsg != rmsg || rc != http.StatusConflict || rmsg != "the code doesn't match this request" {
			t.Fatalf("fingerprint %q: op %d %q, route %d %q", f, oc, omsg, rc, rmsg)
		}
	}
	if r, _ := svc.Run(t.Context(), v.ID, pub); r.State != trust.StatePending {
		t.Fatalf("after a refused fingerprint: %s", r.State)
	}
	fp = v.Fingerprint
	if got := mustOp(t, hs, approveTrustDoc, approve(v.Draft.Canon, sig, pub), "approveTrust"); string(got) != `{"id":"`+v.ID+`","state":"approved"}` {
		t.Fatalf("approveTrust: %s", got)
	}
	if _, err := os.Stat(filepath.Join(svc.Setup.Queue, v.ID)); err != nil {
		t.Fatalf("not queued for root's drain: %v", err)
	}

	w := ask()
	key := "eyJhbGciOiJIUzI1NiJ9AbCdEfGhIjKlMnOpQrStUvWxYz0123456789"
	rc, rmsg = routePost(t, hs, "POST", "/host/trust/deny", `{"id":"`+w.ID+`","reason":"`+key+`"}`)
	if oc, omsg := opCode(t, hs, denyTrustDoc, map[string]any{"b": map[string]any{"id": w.ID, "reason": key}}); oc != rc || omsg != rmsg || rc != http.StatusBadRequest {
		t.Fatalf("a key as the reason: op %d %q, route %d %q", oc, omsg, rc, rmsg)
	}
	if got := mustOp(t, hs, denyTrustDoc, map[string]any{"b": map[string]any{"id": w.ID, "reason": "not now"}}, "denyTrust"); string(got) != `{"id":"`+w.ID+`","state":"rejected"}` {
		t.Fatalf("denyTrust: %s", got)
	}
}
