package acp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	sdk "github.com/coder/acp-go-sdk"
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
