package relay

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/iodesystems/dun/internal/acpsys"
)

// A system's page (its own origin, <label>.<app host>) reaches its own
// hosts' mailboxes; a page of another system is refused before the
// WebSocket opens, on a relay that knows whose mailbox it is.
func TestSystemOriginsOnTheRelay(t *testing.T) {
	op := newKey(t)
	r := newInviteRelay(t, op, t.TempDir())
	dev, host, dev2, host2 := newKey(t), newKey(t), newKey(t), newKey(t)
	sysA, sysB := newSys(), newSys()
	if c, m := r.redeem(r.invite(2, time.Now().Add(time.Hour)), sysA, dev, pubOf(host)); c != 200 {
		t.Fatalf("redeem A: %d %v", c, m)
	}
	if c, m := r.redeem(r.invite(2, time.Now().Add(time.Hour)), sysB, dev2, pubOf(host2)); c != 200 {
		t.Fatalf("redeem B: %d %v", c, m)
	}
	hl, err := r.host(host)
	if err != nil {
		t.Fatal(err)
	}
	defer hl.Close()
	app := strings.TrimPrefix(r.srv.URL, "http://")
	dial := func(label string) (int, error) {
		h := http.Header{"Origin": {"http://" + label + "." + app}}
		ws, resp, err := websocket.DefaultDialer.Dial(wsURL(r.srv, "/relay/dev/"+acpsys.MailboxID(pubOf(host))), h)
		if ws != nil {
			_ = ws.Close()
		}
		if resp == nil {
			return 0, err
		}
		return resp.StatusCode, err
	}
	if code, err := dial(sysA); code != http.StatusSwitchingProtocols {
		t.Fatalf("A's page to A's host: %d %v", code, err)
	}
	if code, _ := dial(sysB); code != http.StatusForbidden {
		t.Fatalf("B's page to A's host: %d", code)
	}
	// A page of an unknown site is refused as before.
	h := http.Header{"Origin": {"https://evil.example"}}
	if _, resp, _ := websocket.DefaultDialer.Dial(wsURL(r.srv, "/relay/dev/"+acpsys.MailboxID(pubOf(host))), h); resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatal("another site's page was let in")
	}
	// Only admitted systems have an origin on an invite-only relay.
	if !r.s.KnownSystem(sysA) || r.s.KnownSystem(newSys()) {
		t.Fatal("KnownSystem")
	}
	if !New(nil).KnownSystem(newSys()) {
		t.Fatal("an open relay knows every id")
	}
	// The app says what a system's origin looks like.
	resp, err := http.Get(r.srv.URL + "/relay/info")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var info map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&info)
	if info["system_origin"] != "http://{label}."+app {
		t.Fatalf("system_origin %v", info["system_origin"])
	}
}
