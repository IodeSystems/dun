package dund

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/iodesystems/dun/internal/harness"
	"github.com/iodesystems/dun/proto"
)

// A client that follows a restored session from the start sees the
// conversation, then the restored question (i_1m745br2m84apg882ende1). The
// question is in the log before any engine sent the conversation, and the
// next engine's history is a restart, which a client already showing the
// question keeps off the screen: the TUI drew the question's row above
// the history, or with no history at all. So such a client gets a
// snapshot: the transcript's items, then the question in its state.
func TestRestoredSnapshot(t *testing.T) {
	svc2, _, id, _ := restartWithAsk(t)
	ses, _ := svc2.Get(alice, id)
	f := harness.SessionFile(ses.workspace, id)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(`{"Kind":"user","Content":"pick a colour"}`+"\n"+
		`{"Kind":"assistant","Content":"let me ask"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return ses.log.Last() >= 3 })
	snap, replay, sub, err := ses.subscribe(0, "")
	if err != nil {
		t.Fatal(err)
	}
	sub.Close()
	if snap == nil {
		var types []string
		for _, ev := range replay {
			types = append(types, ev.Type)
		}
		t.Fatalf("a client from the start got the log, the question before its conversation: %v", types)
	}
	s := snap.Payload.(*proto.Snapshot)
	if len(s.Items) != 2 || s.Items[0].Content != "pick a colour" {
		t.Fatalf("the snapshot lacks the conversation: %+v", s.Items)
	}
	asked := false
	for _, ev := range s.State {
		if a, ok := ev.Payload.(*proto.Ask); ok && a.Question == "Which one?" {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("the snapshot lacks the restored question: %+v", s.State)
	}
	for _, ev := range replay {
		if _, ok := ev.Payload.(*proto.Ask); ok {
			t.Fatalf("the question is replayed after the snapshot too: %+v", replay)
		}
	}
}
