package acpgw

import (
	"testing"
	"time"

	"github.com/iodesystems/std/testwait"
)

// The desk's Stop on a session whose agent process sleeps (an idle stop,
// a task owner's yield) while dund's engine still runs its turn (Carl
// 2026-12-17: a dunctl ask ran on under Stop): the cancel was dropped
// ("nothing runs to cancel"). One with _meta["dun/stopTurn"] wakes the
// session and is sent to its new process; a plain one is still dropped.
func TestCancel_StopTurnWakesASleepingSession(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	g := newHomeServer(t, home, map[string]string{fakeLoadEnv: "1"})
	d := dial(t, g.hs)
	d.init()
	sid := d.newSessionIn(cwd)
	a := g.s.agent("fake")
	asleep := func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.sessions[sid].asleep()
	}
	a.mu.Lock()
	a.stopProc(a.sessions[sid].proc) // as the idle stop does
	a.mu.Unlock()
	if !asleep() {
		t.Fatal("the session did not sleep")
	}
	cancel := func(meta map[string]any) {
		p := map[string]any{"sessionId": sid}
		if meta != nil {
			p["_meta"] = meta
		}
		if err := d.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": p}); err != nil {
			t.Fatal(err)
		}
	}
	cancel(nil)
	testwait.Never(t, "a plain cancel waking the session", 300*time.Millisecond, func() bool { return !asleep() })
	cancel(map[string]any{"dun/stopTurn": true})
	testwait.Until(t, "the Stop to wake the session", 0, func() bool { return !asleep() })
}
