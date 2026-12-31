package acpgw

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/iodesystems/dun/proto"
)

// newSessionAs asks for a session under the device-made id dev and
// returns the answer.
func (d *desk) newSessionAs(cwd, dev string) got {
	d.t.Helper()
	id := d.request("session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}, "_meta": map[string]any{"dun": map[string]any{"id": dev}}})
	g, _ := d.until("session/new answer", isResponse(id))
	return g
}

func errCode(g got) int {
	var e struct {
		Code int `json:"code"`
	}
	_ = json.Unmarshal(g.Error, &e)
	return e.Code
}

// A session/new with an id made on the device: desks know the session by
// it, though the agent names its own (the fake's s1); a prompt under it
// reaches the agent's session and its updates come back under it.
func TestNewSessionUnderTheDevicesID(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, nil)
	d := dial(t, g.hs)
	d.init()
	dev := proto.NewDeviceSessionID(time.Now())
	ans := d.newSessionAs(cwd, dev)
	var r struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(ans.Result, &r)
	if ans.Error != nil || r.SessionID != dev {
		t.Fatalf("session/new: %s %s", ans.Result, ans.Error)
	}
	seen := d.promptAll(dev, "hello")
	n := 0
	for _, x := range seen {
		if x.Method == "session/update" {
			if sidOf(x) != dev {
				t.Fatalf("an update under %q: %s", sidOf(x), x.Params)
			}
			n++
		}
	}
	if n == 0 {
		t.Fatalf("no update for the prompt: %+v", seen)
	}

	// Taken: the gateway holds it, and after a restart it has its log.
	if again := d.newSessionAs(cwd, dev); errCode(again) != codeSessionTaken {
		t.Fatalf("the same id again: %s %s", again.Result, again.Error)
	}
	g.stop()
	g2 := newHomeServer(t, home, nil)
	d2 := dial(t, g2.hs)
	d2.init()
	if again := d2.newSessionAs(cwd, dev); errCode(again) != codeSessionTaken {
		t.Fatalf("a logged id after a restart: %s %s", again.Result, again.Error)
	}
	// Without an id, as ever: the agent's own.
	if sid := d2.newSessionIn(cwd); sid == dev || sid == "" {
		t.Fatalf("a session with no device id: %q", sid)
	}
}

func TestNewSessionRefusesAMalformedDeviceID(t *testing.T) {
	t.Parallel()
	g := newHomeServer(t, t.TempDir(), nil)
	d := dial(t, g.hs)
	d.init()
	for _, dev := range []string{"s1", "20261223-101502-2", "../x", "20261223-101502-ABCDEFGH"} {
		if ans := d.newSessionAs(t.TempDir(), dev); errCode(ans) != codeInvalidParams {
			t.Errorf("%q: %s %s", dev, ans.Result, ans.Error)
		}
	}
}
