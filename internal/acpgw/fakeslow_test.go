package acpgw

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// fakeSteerEnv: "quiet" makes the fake take _session/steering without
// saying what becomes of it (no _dun/steering, nothing in its
// capabilities), as an agent other than dun might.
const fakeSteerEnv = "ACPGW_FAKE_STEER"

// fakeSlow is the fake agent's "slow N" turns and its steering, as dun
// does it (internal/acp/steer.go): a steering message waits for the turn's
// next tick (dun: its next tool result), is delivered there, and the
// turn's end says done; one a turn did not take is withdrawn by
// session/cancel or _session/unsteer; one sent while no turn runs starts
// one (delivered with no call).
type fakeSlow struct {
	send   func(map[string]any)
	update func(sid, text string)
	mu     sync.Mutex
	turns  map[string]*slowTurn
}

type steerMsg struct{ id, text string }

type slowTurn struct {
	pending, delivered []steerMsg
	unsaid             []steerMsg // taken with no delivered said: done at the end
	cancel             chan struct{}
	// untilSteered: "slow steered": no timer; the turn ends at the tick
	// after it took a steering message (steered set), so a test's steer
	// always lands in it, however loaded the box.
	untilSteered, steered bool
	// held: "slow held": an untilSteered turn that takes no steering
	// message until one reads "release" (that one it takes), so a test
	// can steer and unsteer with nothing taken between.
	held bool
}

func fakeSteerNotes() bool {
	return os.Getenv(fakeSteerEnv) != "quiet" && os.Getenv(fakeNoSteerEnv) == ""
}

// fakeSteerCaps is the fake's agentCapabilities._meta.
func fakeSteerCaps() map[string]any {
	if !fakeSteerNotes() {
		return map[string]any{}
	}
	return map[string]any{"dun/steering": map[string]any{"notifications": true, "unsteer": true}}
}

func (f *fakeSlow) note(sid string, m steerMsg, state string, extra map[string]any) {
	if !fakeSteerNotes() {
		return
	}
	p := map[string]any{"sessionId": sid, "text": m.text, "state": state}
	if m.id != "" {
		p["id"] = m.id
	}
	for k, v := range extra {
		p[k] = v
	}
	f.send(map[string]any{"method": "_dun/steering", "params": p})
}

// start runs a "slow N" turn; secs -1: "slow steered", -2: "slow held".
func (f *fakeSlow) start(id json.RawMessage, sid string, secs int) {
	t := &slowTurn{cancel: make(chan struct{}, 1), untilSteered: secs < 0, held: secs == -2}
	f.mu.Lock()
	f.turns[sid] = t
	f.mu.Unlock()
	go func() {
		reason := "end_turn"
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		var end <-chan time.Time // "slow steered": none
		if !t.untilSteered {
			end = time.After(time.Duration(secs) * time.Second) // testlint:timer the fake agent's own run length
		}
	run:
		for i := 1; ; i++ {
			select {
			case <-tick.C:
				f.mu.Lock()
				over := t.untilSteered && t.steered // taken before this tick: it ends now
				var took []steerMsg
				if !t.held {
					took, t.pending = t.pending, nil
				}
				t.steered = t.steered || len(took) > 0
				t.delivered = append(t.delivered, took...)
				f.mu.Unlock()
				for _, m := range took {
					f.note(sid, m, "delivered", map[string]any{"callId": fmt.Sprintf("tick-%d", i)})
					f.update(sid, "steered: "+m.text+". ")
				}
				f.update(sid, fmt.Sprintf("tick %d. ", i))
				if over {
					break run
				}
			case <-t.cancel:
				reason = "cancelled"
				break run
			case <-end:
				break run
			}
		}
		f.mu.Lock()
		delete(f.turns, sid)
		left := t.pending
		f.mu.Unlock()
		if reason == "cancelled" {
			for _, m := range left {
				f.note(sid, m, "withdrawn", nil)
			}
		}
		f.send(map[string]any{"id": id, "result": map[string]any{"stopReason": reason}})
		f.mu.Lock()
		said := append(t.delivered, t.unsaid...)
		f.mu.Unlock()
		for _, m := range said {
			f.note(sid, m, "done", map[string]any{"stopReason": reason})
		}
		if reason != "cancelled" && len(left) > 0 {
			// Not taken in the turn: the next turn's input.
			for _, m := range left {
				f.note(sid, m, "delivered", nil)
				f.update(sid, "steered: "+m.text+". ")
				f.note(sid, m, "done", map[string]any{"stopReason": "end_turn"})
			}
		}
	}()
}

func (f *fakeSlow) steer(mid json.RawMessage, params json.RawMessage) {
	if os.Getenv(fakeNoSteerEnv) != "" {
		f.send(map[string]any{"id": mid, "error": map[string]any{"code": -32601, "message": "Method not found"}})
		return
	}
	var p struct {
		SessionID string `json:"sessionId"`
		Prompt    []struct {
			Text string `json:"text"`
		} `json:"prompt"`
		Meta map[string]any `json:"_meta"`
	}
	_ = json.Unmarshal(params, &p)
	m := steerMsg{}
	m.id, _ = p.Meta[steerIDKey].(string)
	if len(p.Prompt) > 0 {
		m.text = p.Prompt[0].Text
	}
	if strings.HasPrefix(m.text, "early ") {
		// dun's events can beat its answer: delivered, then the answer.
		f.note(p.SessionID, m, "delivered", map[string]any{"callId": "early"})
		f.update(p.SessionID, "steered: "+m.text+". ")
		f.send(map[string]any{"id": mid, "result": map[string]any{"status": "queued"}})
		f.tookSteer(p.SessionID)
		return
	}
	if strings.HasPrefix(m.text, "unsaid ") {
		// Delivered without saying so (dun's model had it, but its
		// delivered was never sent): only the turn's done says it.
		f.send(map[string]any{"id": mid, "result": map[string]any{"status": "queued"}})
		f.mu.Lock()
		if t := f.turns[p.SessionID]; t != nil {
			t.unsaid = append(t.unsaid, m)
			t.steered = true
		}
		f.mu.Unlock()
		return
	}
	f.send(map[string]any{"id": mid, "result": map[string]any{"status": "queued"}})
	f.mu.Lock()
	t := f.turns[p.SessionID]
	if t != nil {
		t.pending = append(t.pending, m)
		if m.text == "release" {
			t.held = false // "slow held": its next tick takes it
		}
	}
	f.mu.Unlock()
	if t == nil { // no turn runs: it starts one
		f.note(p.SessionID, m, "delivered", nil)
		f.update(p.SessionID, "steered: "+m.text+". ")
		f.note(p.SessionID, m, "done", map[string]any{"stopReason": "end_turn"})
	}
}

// tookSteer: sid's turn took a steering message.
func (f *fakeSlow) tookSteer(sid string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := f.turns[sid]; t != nil {
		t.steered = true
	}
}

func (f *fakeSlow) unsteer(mid json.RawMessage, sid string) {
	f.mu.Lock()
	var left []steerMsg
	if t := f.turns[sid]; t != nil {
		left, t.pending = t.pending, nil
	}
	f.mu.Unlock()
	f.send(map[string]any{"id": mid, "result": map[string]any{"status": "sent"}})
	for _, m := range left {
		f.note(sid, m, "withdrawn", nil)
	}
}

func (f *fakeSlow) cancelTurn(sid string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if t := f.turns[sid]; t != nil {
		select {
		case t.cancel <- struct{}{}:
		default:
		}
	}
}
