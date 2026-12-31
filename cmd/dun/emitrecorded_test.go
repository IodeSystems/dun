package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
)

// A user entry's delivered names a queued message by ids, as a release's
// engine did, and any other (a turn's own message) by entry alone, so a
// release's bridge says no second delivery for it. A written call goes
// pending (docs/dun-acp.md "The incremental load", R5).
func TestEmitRecorded_DeliveredAndPending(t *testing.T) {
	var buf bytes.Buffer
	em := &emitter{w: &buf}
	em.turn = newTurnTracker(em, func() *harness.Harness { return nil })
	em.emitRecorded(harness.Recorded{RecordSeq: 1, Items: []harness.HistoryItem{{Kind: "user", ID: "own"}}})
	em.emitRecorded(harness.Recorded{RecordSeq: 2, Queued: true, Items: []harness.HistoryItem{{Kind: "user", ID: "q"}}})
	em.emitRecorded(harness.Recorded{RecordSeq: 3, Queued: true, CallID: "c0", Items: []harness.HistoryItem{{Kind: "user", ID: "l"}}})
	em.emitRecorded(harness.Recorded{RecordSeq: 4, Items: []harness.HistoryItem{{Kind: "tool_call", CallID: "c1", Tool: "exec"}}})
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var ev struct {
			Type    string `json:"type"`
			Seq     uint64 `json:"record_seq"`
			IDs     []string
			Entry   string
			CallID  string `json:"call_id"`
			Pending bool
		}
		if err := json.Unmarshal([]byte(l), &ev); err != nil {
			t.Fatalf("%s: %v", l, err)
		}
		if ev.Type == "turn_state" {
			continue // the turn tracker's, after a call
		}
		got = append(got, fmt.Sprintf("%s@%d ids%v entry=%s call=%s pending=%v", ev.Type, ev.Seq, ev.IDs, ev.Entry, ev.CallID, ev.Pending))
	}
	want := "[delivered@1 ids[] entry=own call= pending=false delivered@2 ids[q] entry= call= pending=false delivered@3 ids[l] entry= call=c0 pending=false tool_call@4 ids[] entry= call=c1 pending=true]"
	if fmt.Sprint(got) != want {
		t.Fatalf("events\n%v\nwant\n%s", got, want)
	}
}
