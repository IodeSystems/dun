package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/iodesystems/dun/proto"
	"github.com/iodesystems/std/testwait"
)

// recordSeqs are the record seqs the editor was sent so far, in order
// (session_info_update's _meta["dun/recordSeq"]); the other updates are
// kept.
func recordSeqs(e *fakeEditor) []uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []uint64
	for _, u := range e.updates {
		if u.SessionInfoUpdate == nil {
			continue
		}
		m, set := u.SessionInfoUpdate.Meta.Value()
		raw, ok := m[recordSeqKey]
		if !set || !ok {
			continue
		}
		var n uint64
		if json.Unmarshal(raw, &n) == nil {
			out = append(out, n)
		}
	}
	return out
}

// An engine's committed event goes through a real dund with its record
// seq as it came, and the bridge sends it to the editor as
// _meta["dun/recordSeq"] (docs/acp.md "Updates").
func TestRecordSeq_ThroughDund(t *testing.T) {
	t.Setenv("DUN_HOME", shortDir(t))
	base := shortDir(t)
	startRealDund(t, filepath.Join(base, "dund"), filepath.Join(base, "d.sock"), "v1", &stubSpawner{})
	r := realRig(t, filepath.Join(base, "d.sock"))
	res, err := r.cc.NewSession(context.Background(), sdk.NewSessionRequest{Cwd: r.cwd, McpServers: []sdk.McpServer{}})
	if err != nil {
		t.Fatal(err)
	}
	if res := waitPrompt(t, r.prompt(res.SessionId, "commit")); res.err != nil {
		t.Fatalf("prompt: %+v", res)
	}
	var got []uint64
	if !testwait.Eventually(t, func() bool { got = recordSeqs(r.ed); return len(got) > 0 }) {
		t.Fatal("no record seq reached the editor")
	}
	if len(got) != 1 || got[0] != 42 {
		t.Fatalf("record seqs %v, want [42]", got)
	}
}

// A replay sends each entry's record seq after the entry's last item,
// as the live path sends it after the entry: one for the reasoning and
// the reply it rode on, one for a notification the replay leaves out,
// none for an item with no seq.
func TestRecordSeq_Replay(t *testing.T) {
	items := []proto.HistoryItem{
		{Kind: "user", ID: "u1", Content: "hi", RecordSeq: 3},
		{Kind: "reasoning", Content: "think", RecordSeq: 4},
		{Kind: "assistant", ID: "a1", Content: "ok", RecordSeq: 4},
		{Kind: "notification", Content: "aside", RecordSeq: 5},
		{Kind: "user", ID: "u2", Content: "older engine's"},
	}
	var got []string
	for _, u := range replayItems(items, "") {
		switch {
		case u.UserMessageChunk != nil:
			got = append(got, "user")
		case u.AgentThoughtChunk != nil:
			got = append(got, "thought")
		case u.AgentMessageChunk != nil:
			got = append(got, "reply")
		case u.SessionInfoUpdate != nil:
			m, _ := u.SessionInfoUpdate.Meta.Value()
			got = append(got, "seq "+string(m[recordSeqKey]))
		default:
			got = append(got, "other")
		}
	}
	want := "[user seq 3 thought reply seq 4 seq 5 user]"
	if fmt.Sprint(got) != want {
		t.Fatalf("replay %v, want %s", got, want)
	}
}

// A committed entry's seq waits for the entry's own update, in record
// order: a reply's commit comes before its message event at the turn's
// end, and the tool call after it waits behind it; the turn's end sends
// what is left. An entry with no update of its own waits only for the
// ones before it.
func TestRecordSeq_CommitWaitsForItsUpdate(t *testing.T) {
	var c commits
	var sent []uint64
	take := func(s []uint64) { sent = append(sent, s...) }
	take(c.passed("user", "u1"))                                     // the echo first
	take(c.commit(&proto.Committed{Kind: "user", ID: "u1"}, 1))      // then its commit: at once
	take(c.commit(&proto.Committed{Kind: "assistant", ID: "a1"}, 2)) // the message event comes at the turn's end
	take(c.commit(&proto.Committed{Kind: "notification"}, 3))        // no update of its own: behind 2
	take(c.commit(&proto.Committed{Kind: "tool_call", CallID: "k1"}, 4))
	take(c.passed("tool_call", "k1"))
	if fmt.Sprint(sent) != "[1]" {
		t.Fatalf("sent %v before the reply's message event, want [1]", sent)
	}
	take(c.passed("assistant", "a1"))
	if fmt.Sprint(sent) != "[1 2 3 4]" {
		t.Fatalf("sent %v after it, want [1 2 3 4]", sent)
	}
	take(c.commit(&proto.Committed{Kind: "tool_result", CallID: "k2"}, 5)) // its event never comes
	take(c.flush())
	if fmt.Sprint(sent) != "[1 2 3 4 5]" || len(c.held) != 0 || len(c.sent) != 0 {
		t.Fatalf("after the turn's end: sent %v, held %v, %v", sent, c.held, c.sent)
	}
}
