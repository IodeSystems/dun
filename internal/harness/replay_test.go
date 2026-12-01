package harness

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/iodesystems/agentkit/agent"
	"github.com/iodesystems/agentkit/llm"

	"github.com/iodesystems/dun/internal/fileperm"
	"github.com/iodesystems/dun/internal/mcpserver"
)

// replayRunner makes call on the person's "go now", and answers a tool
// result with text that quotes it. It keeps every request.
type replayRunner struct {
	mu     sync.Mutex
	call   *llm.ToolCall
	called bool
	sent   [][]llm.Message
}

func (r *replayRunner) ChatStream(_ context.Context, msgs []llm.Message, _ []llm.ToolDef, _ *llm.ChatOpts) (<-chan llm.StreamChunk, error) {
	r.mu.Lock()
	r.sent = append(r.sent, msgs)
	r.mu.Unlock()
	out := make(chan llm.StreamChunk, 2)
	defer close(out)
	last := msgs[len(msgs)-1]
	var tool *llm.Message
	for i := range msgs {
		if msgs[i].Role == "tool" {
			tool = &msgs[i]
		}
	}
	switch {
	case tool != nil:
		out <- llm.StreamChunk{Content: "got: " + tool.Content}
	case !r.called && strings.Contains(last.Content, "go now"):
		r.called = true
		out <- llm.StreamChunk{ToolCall: r.call}
	default:
		out <- llm.StreamChunk{Content: "ok"}
	}
	out <- llm.StreamChunk{Done: true, Usage: &llm.Usage{}}
	return out, nil
}

func (r *replayRunner) Capabilities() llm.Capabilities { return llm.Capabilities{} }

// seenAsk is what an Ask saw: the question, its ids from ctx.
type seenAsk struct {
	q, askID, callID string
}

func startReplay(t *testing.T, r *replayRunner, ws, sf string, ask AskFunc) *Harness {
	t.Helper()
	cfg := Config{Workspace: ws, Servers: []mcpserver.Server{}, Client: r, Exec: &HostShell{Dir: ws},
		SessionFile: sf, SettleDelay: -1, Ask: ask}
	h, err := Start(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// suspendAsk is the engine's Ask when its stop comes while the question is
// open: it reports what it was asked and returns ErrSuspended.
func suspendAsk(seen *[]seenAsk) AskFunc {
	return func(ctx context.Context, q string, _ []string, _, _ bool, _ []string) (string, error) {
		id := ""
		if tc := CallFrom(ctx); tc != nil {
			id = tc.ID
		}
		*seen = append(*seen, seenAsk{q, AskIDFrom(ctx), id})
		return "", ErrSuspended
	}
}

func answerAsk(seen *[]seenAsk, ans string) AskFunc {
	return func(ctx context.Context, q string, _ []string, _, _ bool, _ []string) (string, error) {
		id := ""
		if tc := CallFrom(ctx); tc != nil {
			id = tc.ID
		}
		*seen = append(*seen, seenAsk{q, AskIDFrom(ctx), id})
		return ans, nil
	}
}

func resultFor(t *testing.T, h *Harness, id string) []agent.Entry {
	t.Helper()
	entries, err := h.store.Context(context.Background(), "dun")
	if err != nil {
		t.Fatal(err)
	}
	var out []agent.Entry
	for _, e := range entries {
		if e.Kind == agent.KindToolResult && e.ToolCallID == id {
			out = append(out, e)
		}
	}
	return out
}

// The file-access question is replayed too: the file call runs again, asks
// again, and with a yes reads the file.
func TestReplay_FileAccess(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws, other := t.TempDir(), t.TempDir()
	outside := filepath.Join(other, "notes.txt")
	if err := os.WriteFile(outside, []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &replayRunner{call: nudgeCall("f1", "file_read", `{"path":"`+outside+`"}`)}
	sf := filepath.Join(t.TempDir(), "s.jsonl")
	var seen []seenAsk
	h := startReplay(t, r, ws, sf, suspendAsk(&seen))
	if _, err := h.Ask(context.Background(), "go now"); !errors.Is(err, ErrSuspended) {
		t.Fatalf("turn ended %v", err)
	}
	h.Close()
	if len(seen) != 1 || !strings.Contains(seen[0].q, outside) || seen[0].callID != "f1" {
		t.Fatalf("asked %+v", seen)
	}

	var again []seenAsk
	h2 := startReplay(t, r, ws, sf, answerAsk(&again, fileperm.AllowSession))
	defer h2.Close()
	if _, ran, err := h2.Replay(context.Background()); !ran || err != nil {
		t.Fatalf("replay ran %v err %v", ran, err)
	}
	// The allow question again, then the expand question after its yes.
	if len(again) != 2 || again[0] != seen[0] || !strings.HasPrefix(again[1].q, "Expand access?") {
		t.Fatalf("asked again %+v, want %+v", again, seen)
	}
	got := resultFor(t, h2, "f1")
	if len(got) != 1 || !strings.Contains(got[0].Content, "alpha") {
		t.Fatalf("result %+v", got)
	}
}

// A call that is not replayable, cut by the stop, gets the failed result
// that tells the model to try again.
func TestReplay_OtherCallsFail(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	r := &replayRunner{}
	sf := filepath.Join(t.TempDir(), "s.jsonl")
	h := startReplay(t, r, ws, sf, answerAsk(new([]seenAsk), "a"))
	defer h.Close()
	ctx := context.Background()
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "1", Kind: agent.KindUser, Content: "build"})
	_ = h.store.Append(ctx, "dun", agent.Entry{ID: "2", Kind: agent.KindToolCall, Content: `{"command":"go build"}`,
		ToolCallID: "x1", ToolName: "exec", CreatedAt: time.Now().UnixNano()})
	if h.PendingReplay() != nil {
		t.Fatal("exec replayed")
	}
	h.prepareTurn(ctx)
	got := resultFor(t, h, "x1")
	if len(got) != 1 || !strings.HasPrefix(got[0].Content, "ERROR: this exec call was cut off by a restart") ||
		!strings.Contains(got[0].Content, "Try it again") || !ToolFailed("exec", got[0].Content) {
		t.Fatalf("result %+v", got)
	}
}

// /until: a run paused on a question stays paused across the restart, and
// the answer to the question asked again goes on with it.
func TestReplay_UntilPausedResumes(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	ws := t.TempDir()
	r := &replayRunner{call: nudgeCall("q1", "bash", leanAskCmd)}
	sf := filepath.Join(t.TempDir(), "s.jsonl")
	var seen []seenAsk
	h := startLeanReplay(t, r, ws, sf, suspendAsk(&seen))
	untilSet(t, h, "turns 5")
	if _, err := h.Ask(context.Background(), "go now"); !errors.Is(err, ErrSuspended) {
		t.Fatalf("turn ended %v", err)
	}
	if s := h.Until(); !s.Paused || !s.Running {
		t.Fatalf("after the stop: %+v", s)
	}
	h.Close()

	var h2 *Harness
	var during UntilSnapshot
	h2 = startLeanReplay(t, r, ws, sf, func(context.Context, string, []string, bool, bool, []string) (string, error) {
		during = h2.Until()
		return "b", nil
	})
	defer h2.Close()
	if s := h2.Until(); !s.Paused || !s.Running || s.Turn != 1 {
		t.Fatalf("resumed %+v", s)
	}
	if st := h2.UntilNext(context.Background()); st.Continue || st.Stopped != "" {
		t.Errorf("owed a turn while paused: %+v", st)
	}
	if _, ran, err := h2.Replay(context.Background()); !ran || err != nil {
		t.Fatalf("replay ran %v err %v", ran, err)
	}
	if !during.Paused || !during.Running {
		t.Errorf("while asked again: %+v", during)
	}
	if s := h2.Until(); s.Paused || !s.Running {
		t.Errorf("after the answer: %+v", s)
	}
	if st := h2.UntilNext(context.Background()); !st.Continue {
		t.Errorf("the run does not go on: %+v", st)
	}
}

// A stale sidecar (its call answered, or gone with a /clear) replays nothing
// and is removed.
func TestReplay_StaleRecordDropped(t *testing.T) {
	t.Setenv("DUN_HOME", t.TempDir())
	ws := t.TempDir()
	sf := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(PendingFile(sf), []byte(`{"ask_id":"a","call_id":"gone","tool":"ask_user","args":"{}"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if QuestionPending(sf) {
		t.Error("QuestionPending for a call not in the transcript")
	}
	h := startReplay(t, &replayRunner{}, ws, sf, answerAsk(new([]seenAsk), "a"))
	defer h.Close()
	if h.PendingReplay() != nil {
		t.Fatal("stale record replayed")
	}
	if _, err := os.Stat(PendingFile(sf)); !os.IsNotExist(err) {
		t.Errorf("stale sidecar kept: %v", err)
	}
}
