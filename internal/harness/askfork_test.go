package harness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/iodesystems/dun/proto"
)

// forkLink is a PeerLink that carries a fork's answer (cmd/dun's peerLink).
type forkLink struct {
	fakePeers
	mu  sync.Mutex
	got []proto.PlanAnswer
}

func (l *forkLink) AnswerAsk(_ context.Context, a proto.PlanAnswer) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, a)
	return "step 8: you approved revision 2 of mail.txt", nil
}

func (l *forkLink) answers() []proto.PlanAnswer {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.got)
}

// forkHarness is an ask's discussion whose person answers ans to every
// question.
func forkHarness(t *testing.T, ans string) (*Harness, string, *forkLink, *[]gotAsk) {
	t.Helper()
	link := &forkLink{}
	h, got := askHarness(t, ans, func(c *Config) {
		c.Peers = link
		b, _ := json.Marshal(proto.AskForkState{Ask: "pa3", Owner: "20261216-110000", Step: "8", Work: c.Workspace})
		if err := os.WriteFile(AskForkFile(c.SessionFile), b, 0o600); err != nil {
			t.Fatal(err)
		}
	})
	return h, h.cfg.Workspace, link, got
}

// An ask's discussion is confined in dun's dispatch: bash runs only its
// dunctl verbs, and a write outside its folder (the working copy) is
// refused without asking. Inside, the write goes.
func TestAskFork_Confined(t *testing.T) {
	h, ws, _, asked := forkHarness(t, "yes")
	marker := filepath.Join(t.TempDir(), "escaped")
	for _, cmd := range []string{"touch " + marker, "dunctl plan spawn x.md", "dunctl agent run --step 1", "dunctl ask x | tee " + marker} {
		if out := dispatchCall(t, h, "b1", "bash", map[string]any{"command": cmd}); !strings.Contains(out, "not run") {
			t.Errorf("%s: %q", cmd, out)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a refused command ran")
	}
	outside := filepath.Join(t.TempDir(), "owner.md")
	if out := dispatchCall(t, h, "w1", "write", map[string]any{"path": outside, "content": "x"}); !strings.Contains(out, "outside this conversation's folder") {
		t.Fatalf("outside: %q", out)
	}
	if _, err := os.Stat(outside); err == nil {
		t.Fatal("the write outside went")
	}
	if len(*asked) != 0 {
		t.Fatalf("the person was asked to widen it: %+v", *asked)
	}
	dispatchCall(t, h, "w2", "write", map[string]any{"path": "mail.txt", "content": "revised\n"})
	if b, err := os.ReadFile(filepath.Join(ws, "mail.txt")); err != nil || string(b) != "revised\n" {
		t.Fatalf("inside: %q %v", b, err)
	}
}

// dunctl plan answer: the person sees what would be sent and confirms it;
// only their "Send it" sends it. Elsewhere it is refused.
func TestAskFork_AnswerOnThePersonsWord(t *testing.T) {
	h, _, link, asked := forkHarness(t, "Send it")
	out, msg := ctlCall(t, h, h.control.token, "plan.answer", map[string]any{"approve": true, "note": "ship it"})
	if msg != "" || !strings.HasPrefix(out, "Sent, on the person's word: step 8: you approved revision 2") {
		t.Fatalf("%q %q", out, msg)
	}
	got := link.answers()
	if len(got) != 2 || !got[0].Dry || got[1].Dry || got[1].ID != "pa3" || got[1].Approve == nil || !*got[1].Approve || got[1].Note != "ship it" {
		t.Fatalf("answers: %+v", got)
	}
	if q := (*asked)[0]; !strings.Contains(q.q, "you approved revision 2 of mail.txt") || !q.noCustom || !slices.Equal(q.opts, []string{"Send it", "Don't send"}) {
		t.Fatalf("the confirmation: %+v", q)
	}

	h2, _, link2, _ := forkHarness(t, "Don't send")
	if out, _ := ctlCall(t, h2, h2.control.token, "plan.answer", map[string]any{"pick": "2"}); !strings.HasPrefix(out, "Not sent") {
		t.Fatalf("declined: %q", out)
	}
	if got := link2.answers(); len(got) != 1 || !got[0].Dry || *got[0].Pick != 1 {
		t.Fatalf("declined, sent: %+v", got)
	}

	plain, _ := harness(t)
	if _, msg := ctlCall(t, plain, plain.control.token, "plan.answer", map[string]any{"approve": true}); !strings.Contains(msg, "for an ask's discussion") {
		t.Fatalf("not a fork: %q", msg)
	}
}
