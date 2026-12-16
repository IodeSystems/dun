package acpgw

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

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
